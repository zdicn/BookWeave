// Package pipeline orchestrates import, analysis and product generation.
package pipeline

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"bookweave/internal/model"
	"bookweave/internal/naming"
	"bookweave/internal/store"
)

// AssemblePackage builds a Fengyue-platform game package JSON from artifacts.
func AssemblePackage(st *store.Store, book *model.Book, outdir string) (string, error) {
	var brief map[string]any
	if a, err := st.GetArtifact(book.ID, "brief"); err == nil {
		brief = a.Payload
	}
	if brief == nil {
		return "", fmt.Errorf("story brief not found; run generate-brief first")
	}
	promptArt, err := st.GetArtifact(book.ID, "prompt")
	if err != nil {
		return "", fmt.Errorf("core prompt not found: %w", err)
	}
	wbArt, err := st.GetArtifact(book.ID, "worldbook")
	if err != nil {
		return "", fmt.Errorf("world book not found: %w", err)
	}
	landingArt, err := st.GetArtifact(book.ID, "landing")
	if err != nil {
		return "", fmt.Errorf("landing page not found: %w", err)
	}

	title := strOf(brief["title"])
	if title == "" {
		title = book.Title
	}

	// Build world_book entries in Fengyue format.
	entries, _ := wbArt.Payload["entries"].([]any)
	var wbEntries []map[string]any
	for _, raw := range entries {
		e, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name := strOf(e["name"])
		keywords := strSlice(e["keywords"])
		if len(keywords) == 0 {
			keywords = []string{name}
		}
		key := "_or_" + strings.Join(keywords, "@wb@")
		typeName := strOf(e["type"])
		value := fmt.Sprintf("词条：\"%s\"（类型：%s）\n触发关键词：%s\n世界书内容：%s",
			name, typeName, strings.Join(keywords, "、"), strOf(e["content"]))
		wbEntries = append(wbEntries, map[string]any{
			"group": "", "match_type": 2, "key": key, "key_region": 2,
			"value_type": 0, "value": value, "value_configs": []any{},
			"value_region": 1, "sort": 0, "depth": 0, "probability": 100, "enable": true,
		})
	}
	if wbEntries == nil {
		wbEntries = []map[string]any{}
	}

	// Build sum_info from brief.
	sumInfo := buildSumInfo(brief, book.Title)

	// Build labels from world tone + gameplay.
	labels := buildLabels(brief)

	// post_tx: from artifact if stored, else derived from brief.
	postTx := ""
	if pt, err := st.GetArtifact(book.ID, "posttx"); err == nil {
		postTx = pt.PayloadText
	}
	if postTx == "" {
		postTx = derivePostTx(brief)
	}

	// Assemble 40-field package (matching sample structure).
	pkg := map[string]any{
		"bgimg":                   "",
		"builtCss":                "",
		"sum_info":                sumInfo,
		"is_available_not_public": true,
		"preset_chats":            []any{},
		"ban_wd":                  []any{},
		"sug_q_aa":                map[string]any{"enabled": true},
		"cat":                     0,
		"ai_variable_tmpl":        "",
		"ref_id2":                 1,
		"pst_type":                1,
		"kind":                    1,
		"img_book":                []any{},
		"greet_st":                "选择一段开场白",
		"pre_text":                "",
		"ai_v_json":               "",
		"ext_cfg":                 map[string]any{"enabled": true},
		"sugg_ques":               []any{},
		"re_replaces":             []any{},
		"def_msg_cnt":             6,
		"lc":                      "zh-Hans",
		"world_book":              wbEntries,
		"ai_summary_config":       map[string]any{},
		"bg_mobile":               "",
		"post_tx":                 postTx,
		"cover_img":               "",
		"bg_music":                map[string]any{},
		"shortcut_commands":       []any{},
		"tmp_val":                 "default",
		"app_name":                title,
		"dcm":                     false,
		"anon":                    false,
		"mod_permission":          4,
		"cover_sm":                "",
		"ai_variable_prompt":      "",
		"ext":                     map[string]any{},
		"show_scope":              0,
		"ppt":                     promptArt.PayloadText,
		"descr":                   sanitizeHTML(landingArt.PayloadText),
		"lbls":                    labels,
	}

	// Persist package artifact.
	id, err := st.UpsertArtifact(model.Artifact{
		BookID: book.ID, Type: "package", Title: title, Payload: pkg, Status: model.StatusDone,
	})
	if err != nil {
		return "", err
	}
	_ = id

	if err := os.MkdirAll(outdir, 0o755); err != nil {
		return "", err
	}
	filename := naming.SafeFilename(book.Title) + ".json"
	path := filepath.Join(outdir, filename)
	raw, _ := json.MarshalIndent(pkg, "", "  ")
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func strOf(v any) string {
	if v == nil {
		return ""
	}
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func strSlice(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := []string{}
		for _, e := range x {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func nestedMap(v any, key string) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return nil
	}
	n, _ := m[key].(map[string]any)
	return n
}

func buildSumInfo(brief map[string]any, fallback string) string {
	p := nestedMap(brief, "protagonist")
	npcList, _ := brief["key_npcs"].([]any)
	conflict := nestedMap(brief, "core_conflict")
	var b strings.Builder
	name := strOf(p["name"])
	if name == "" {
		name = "你"
	}
	goal := strOf(p["goal"])
	b.WriteString(fmt.Sprintf("%s —— %s。%s\n\n", name, strOf(p["identity"]), goal))
	if len(npcList) > 0 {
		first, _ := npcList[0].(map[string]any)
		b.WriteString(fmt.Sprintf("%s —— %s。%s\n\n", strOf(first["name"]), strOf(first["identity"]), strOf(first["relation_to_protagonist"])))
	}
	b.WriteString(fmt.Sprintf("核心冲突 —— %s。%s", strOf(conflict["type"]), strOf(conflict["description"])))
	if strings.TrimSpace(b.String()) == "" {
		return fallback
	}
	return strings.TrimSpace(b.String())
}

func buildLabels(brief map[string]any) []map[string]any {
	wt := nestedMap(brief, "world_tone")
	gp := nestedMap(brief, "gameplay")
	names := []string{}
	for _, v := range []string{strOf(wt["era"]), strOf(wt["style"]), strOf(gp["type"])} {
		if v != "" && len(v) <= 8 && !contains(names, v) {
			names = append(names, v)
		}
	}
	if len(names) == 0 {
		names = []string{"剧情"}
	}
	out := make([]map[string]any, 0, len(names))
	for _, n := range names {
		out = append(out, map[string]any{"name": n, "id": newUUID(), "type": "app"})
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}

func derivePostTx(brief map[string]any) string {
	wt := nestedMap(brief, "world_tone")
	style := strOf(wt["style"])
	if style == "" {
		style = "沉浸式叙事"
	}
	return fmt.Sprintf("%s · 文风铁律\n\n- 叙事节奏贴合题材，保持氛围统一。\n- 每回合描述聚焦场景感官与人物反应。\n- 严格响应玩家输入，不替玩家行动或决策。\n- 视角统一，人称稳定。\n- 面板数据按表情+字段格式更新。", style)
}

func regexpMustCompile(expr string) *regexp.Regexp {
	return regexp.MustCompile(expr)
}


// sanitizeHTML removes only external/dangerous script loads, keeping inline
// clipboard logic required by the landing page copy button.
func sanitizeHTML(html string) string {
	// Remove script tags that load remote sources.
	re := regexpMustCompile(`(?is)<script[^>]*\bsrc\s*=\s*["'][^"']+["'][^>]*>[\s\S]*?</script>`)
	html = re.ReplaceAllString(html, "")
	// Remove inline event handlers except on buttons (needed for copy action).
	re = regexpMustCompile(`(?i)\son(load|error|mouseover|click)\s*=\s*"[^"]*"`)
	html = re.ReplaceAllString(html, "")
	return html
}
