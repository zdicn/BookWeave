// Package llm implements a BYOK OpenAI-compatible chat client with failover.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"bookweave/internal/model"
)

// Message is one chat message.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Request is the chat/completions request body.
type Request struct {
	Model          string          `json:"model"`
	Messages       []Message       `json:"messages"`
	Temperature    float64         `json:"temperature,omitempty"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	ResponseFormat *ResponseFormat `json:"response_format,omitempty"`
	Stream         bool            `json:"stream"`
}

type ResponseFormat struct {
	Type string `json:"type"`
}

type response struct {
	ID      string `json:"id"`
	Choices []struct {
		Index   int `json:"index"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// Usage records token consumption.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// Result is a successful completion.
type Result struct {
	Content     string
	Usage       Usage
	ProfileID   int64
	ProfileName string
	Model       string
	Attempts    int
}

// Client holds BYOK profiles and handles failover.
type Client struct {
	profiles []model.LLMProfile
	client   *http.Client
	mu       sync.Mutex
	rpm      map[int64]time.Time
	verbose  bool
	onLog    func(string)
}

// New creates a client from profiles.
func New(profiles []model.LLMProfile, verbose bool, onLog func(string)) *Client {
	enabled := make([]model.LLMProfile, 0, len(profiles))
	for _, p := range profiles {
		if p.Enabled && p.BaseURL != "" && p.APIKey != "" {
			enabled = append(enabled, p)
		}
	}
	return &Client{
		profiles: enabled,
		client:   &http.Client{Timeout: 180 * time.Second},
		rpm:      map[int64]time.Time{},
		verbose:  verbose,
		onLog:    onLog,
	}
}

func (c *Client) log(s string) {
	if c.verbose && c.onLog != nil {
		c.onLog(s)
	}
}

// HasProfiles reports whether any usable profile is configured.
func (c *Client) HasProfiles() bool { return len(c.profiles) > 0 }

// ProfileNames lists configured profiles.
func (c *Client) ProfileNames() []string {
	out := make([]string, 0, len(c.profiles))
	for _, p := range c.profiles {
		out = append(out, p.Name)
	}
	return out
}

func (c *Client) waitRateLimit(ctx context.Context, p model.LLMProfile) error {
	rpm := 0
	if v, ok := p.Params["rpm"]; ok {
		switch n := v.(type) {
		case float64:
			rpm = int(n)
		case int:
			rpm = n
		}
	}
	if rpm <= 0 {
		return nil
	}
	interval := time.Minute / time.Duration(rpm)
	c.mu.Lock()
	last := c.rpm[p.ID]
	wait := time.Until(last.Add(interval))
	if wait > 0 {
		c.mu.Unlock()
		c.log(fmt.Sprintf("[llm] rate limit %s wait %s", p.Name, wait.Round(time.Millisecond)))
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
		c.mu.Lock()
	}
	c.rpm[p.ID] = time.Now()
	c.mu.Unlock()
	return nil
}

// Chat calls /chat/completions with failover across profiles.
func (c *Client) Chat(ctx context.Context, messages []Message, opts map[string]any) (*Result, error) {
	if len(c.profiles) == 0 {
		return nil, fmt.Errorf("没有启用的模型配置，请先在设置中添加")
	}
	var lastErr error
	attempts := 0
	for _, p := range c.profiles {
		retries := p.RetryCount
		if retries <= 0 {
			retries = 2
		}
		for attempt := 0; attempt <= retries; attempt++ {
			attempts++
			if err := c.waitRateLimit(ctx, p); err != nil {
				return nil, err
			}
			base := strings.TrimRight(p.BaseURL, "/")
			endpoint := base + "/chat/completions"
			if strings.HasSuffix(base, "/chat/completions") {
				endpoint = base
			}
			modelName := p.Model
			temperature := 0.3
			maxTokens := 131072
			if v, ok := p.Params["temperature"]; ok {
				if f, ok := v.(float64); ok {
					temperature = f
				}
			}
			if v, ok := p.Params["max_tokens"]; ok {
				switch n := v.(type) {
				case float64:
					maxTokens = int(n)
				case int:
					maxTokens = n
				}
			}
			if v, ok := opts["max_tokens"]; ok {
				switch n := v.(type) {
				case float64:
					maxTokens = int(n)
				case int:
					maxTokens = n
				}
			}
			jsonMode := false
			if v, ok := opts["json"]; ok {
				jsonMode, _ = v.(bool)
			}
			if v, ok := p.Params["json_mode"]; ok {
				jsonMode, _ = v.(bool)
			}
			reqBody := Request{
				Model: modelName, Messages: messages,
				Temperature: temperature, MaxTokens: maxTokens, Stream: false,
			}
			if jsonMode {
				reqBody.ResponseFormat = &ResponseFormat{Type: "json_object"}
			}
			body, _ := json.Marshal(reqBody)
			httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
			if err != nil {
				lastErr = err
				continue
			}
			httpReq.Header.Set("Content-Type", "application/json")
			httpReq.Header.Set("Authorization", "Bearer "+p.APIKey)
			resp, err := c.client.Do(httpReq)
			if err != nil {
				lastErr = err
				c.log(fmt.Sprintf("[llm] %s attempt %d network error: %v", p.Name, attempt+1, err))
				if c.sleep(ctx, backoff(attempt)) != nil {
					return nil, ctx.Err()
				}
				continue
			}
			raw, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil {
				lastErr = readErr
				continue
			}
			if resp.StatusCode != http.StatusOK {
				lastErr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
				c.log(fmt.Sprintf("[llm] %s attempt %d HTTP %d", p.Name, attempt+1, resp.StatusCode))
				if resp.StatusCode == 401 || resp.StatusCode == 403 {
					break // key invalid, no point retrying this profile
				}
				if c.sleep(ctx, backoff(attempt)) != nil {
					return nil, ctx.Err()
				}
				continue
			}
			var r response
			if err := json.Unmarshal(raw, &r); err != nil {
				lastErr = fmt.Errorf("invalid JSON response: %w", err)
				continue
			}
			if r.Error != nil {
				lastErr = fmt.Errorf("api error: %s", r.Error.Message)
				if c.sleep(ctx, backoff(attempt)) != nil {
					return nil, ctx.Err()
				}
				continue
			}
			if len(r.Choices) == 0 {
				lastErr = fmt.Errorf("接口未返回结果")
				continue
			}
			content := r.Choices[0].Message.Content
			if content == "" {
				lastErr = fmt.Errorf("接口返回内容为空")
				continue
			}
			return &Result{
				Content: content,
				Usage: Usage{
					PromptTokens: r.Usage.PromptTokens, CompletionTokens: r.Usage.CompletionTokens,
					TotalTokens: r.Usage.TotalTokens,
				},
				ProfileID: p.ID, ProfileName: p.Name, Model: modelName, Attempts: attempts,
			}, nil
		}
		c.log(fmt.Sprintf("[llm] profile %s exhausted, switching", p.Name))
	}
	return nil, fmt.Errorf("所有模型配置均失败：%w", lastErr)
}

// Test sends a minimal probe request.
func (c *Client) Test(ctx context.Context) (*Result, error) {
	return c.Chat(ctx, []Message{
		{Role: "system", Content: "You are a helpful assistant."},
		{Role: "user", Content: "Reply with exactly: OK"},
	}, map[string]any{})
}

// FetchModels lists available chat models from an OpenAI-compatible /models endpoint.
func FetchModels(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("请填写接口地址")
	}
	if strings.HasSuffix(base, "/chat/completions") {
		base = strings.TrimSuffix(base, "/chat/completions")
	}
	endpoint := base + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求模型列表失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("解析模型列表失败: %w", err)
	}
	if payload.Error != nil && payload.Error.Message != "" {
		return nil, fmt.Errorf("api error: %s", payload.Error.Message)
	}
	seen := map[string]bool{}
	chat := make([]string, 0, len(payload.Data))
	other := make([]string, 0, len(payload.Data))
	for _, m := range payload.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if isChatModel(id) {
			chat = append(chat, id)
		} else {
			other = append(other, id)
		}
	}
	if len(chat) == 0 {
		chat = other
	}
	if len(chat) == 0 {
		return nil, fmt.Errorf("接口未返回可用模型")
	}
	return chat, nil
}

// isChatModel filters out embedding / audio / image models when possible.
func isChatModel(id string) bool {
	lower := strings.ToLower(id)
	for _, bad := range []string{"embedding", "tts", "whisper", "speech", "audio", "image", "rerank", "moderation"} {
		if strings.Contains(lower, bad) {
			return false
		}
	}
	return true
}

// sleep waits for d but aborts promptly when the job is canceled/paused.
func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func backoff(attempt int) time.Duration {
	if attempt > 5 {
		attempt = 5 // cap at 16s; avoid 1<<attempt overflow on long retries
	}
	return time.Duration(500*(1<<attempt)) * time.Millisecond
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// LoadProfilesFromFile reads a local JSON config with a "profiles" array.
func LoadProfilesFromFile(path string) ([]model.LLMProfile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Profiles []model.LLMProfile `json:"profiles"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return cfg.Profiles, nil
}
