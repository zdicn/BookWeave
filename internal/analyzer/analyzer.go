// Package analyzer extracts structured facts and generates downstream products.
package analyzer

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"bookweave/internal/chunker"
	"bookweave/internal/llm"
	"bookweave/internal/model"
	"bookweave/internal/store"
)

// Analyzer drives fact extraction and product generation.
type Analyzer struct {
	LLM   *llm.Client
	Store *store.Store
	Log   func(string)
}

func (a *Analyzer) log(s string) {
	if a.Log != nil {
		a.Log(s)
	}
}

func mergeStrings(a, b []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range append(append([]string{}, a...), b...) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func stripFences(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```JSON")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	return strings.TrimSpace(s)
}

type extracted struct {
	Kind          string         `json:"kind"`
	Key           string         `json:"key"`
	Aliases       []string       `json:"aliases"`
	Payload       map[string]any `json:"payload"`
	EvidenceQuote string         `json:"evidence_quote"`
	Confidence    float64        `json:"confidence"`
}

type genreSignal struct {
	Kind     string `json:"kind"`
	Signal   string `json:"signal"`
	Evidence string `json:"evidence"`
}

type extractionResponse struct {
	Facts        []extracted   `json:"facts"`
	GenreSignals []genreSignal `json:"genre_signals"`
}

const genreSignalsType = "genre_signals"

// AnalyzeChunk extracts facts from one chunk and persists them.
func (a *Analyzer) AnalyzeChunk(ctx context.Context, book *model.Book, chunk model.Chunk) (summary string, err error) {
	if chunk.Text == "" {
		return "", fmt.Errorf("分块内容为空")
	}
	// Each chunk is analyzed independently: send only the current chunk text.
	// Cross-chunk context (rolling digest / prior facts) is NOT included, to keep
	// per-call cost flat regardless of book length.
	msgs := []llm.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: buildUserPrompt(book.Title, chunk.Chapter, chunk.Seq, book.ChunkCount, chunk.Text)},
	}
	var resp *llm.Result
	for attempt := 0; attempt < 2; attempt++ {
		resp, err = a.LLM.Chat(ctx, msgs, map[string]any{"json": true})
		if err != nil {
			return "", err
		}
		clean := stripFences(resp.Content)
		var parsed extractionResponse
		if e := json.Unmarshal([]byte(clean), &parsed); e == nil {
			summary, err := a.persistFacts(book, chunk, parsed, resp)
			if err != nil {
				return summary, err
			}
			// Persist this chunk's genre evidence for downstream type判定.
			if err := a.persistGenreSignals(book.ID, chunk, parsed.GenreSignals); err != nil {
				a.log(fmt.Sprintf("[genre] chunk %d persist failed (non-fatal): %v", chunk.Seq, err))
			}
			return summary, nil
		}
		if attempt == 0 {
			msgs = append(msgs,
				llm.Message{Role: "assistant", Content: resp.Content},
				llm.Message{Role: "user", Content: "上一条回复不是合法 JSON。请只输出 {\"facts\":[...]} 形式的严格 JSON，不要任何解释或代码块。"})
			continue
		}
		return "", fmt.Errorf("重试后仍无法解析 JSON：%.200s", clean)
	}
	return "", err
}

func (a *Analyzer) persistFacts(book *model.Book, chunk model.Chunk, parsed extractionResponse, resp *llm.Result) (string, error) {
	saved := 0
	parts := []string{}
	validKinds := map[string]bool{}
	for _, k := range model.AllKinds {
		validKinds[k] = true
	}
	for _, f := range parsed.Facts {
		if !validKinds[f.Kind] {
			continue
		}
		key := strings.TrimSpace(f.Key)
		if key == "" {
			continue
		}
		// Cross-kind dedup: a named character/entity should not also be a
		// special-mechanism entry. Special is for rules/concepts, not people.
		if f.Kind == model.KindSpecial {
			if a.entityExists(book.ID, key) {
				a.log(fmt.Sprintf("[分析] 跳过实体特殊重复项：%s", key))
				continue
			}
		}
		aliases := f.Aliases
		if aliases == nil {
			aliases = []string{}
		}
		payload := f.Payload
		if payload == nil {
			payload = map[string]any{}
		}
		ev := []model.Evidence{}
		if f.EvidenceQuote != "" {
			ev = append(ev, model.Evidence{ChunkID: chunk.ID, Chapter: chunk.Chapter, Quote: f.EvidenceQuote})
		}
		fact := model.Fact{
			BookID: book.ID, Kind: f.Kind, CanonicalKey: key, Aliases: aliases,
			Payload: payload, Evidence: ev, Status: model.StatusActive,
			Confidence: f.Confidence, FirstChunkID: chunk.ID, UpdatedChunkID: chunk.ID,
		}
		if fact.Confidence <= 0 {
			fact.Confidence = 0.9
		}
		// Alias merge: reuse the canonical key of an existing fact when this
		// entity is already known — by its key being someone's alias, or by any
		// of its aliases matching an existing fact. Prevents duplicate entries
		// like "葫芦庙" vs "姑苏阊门十里街仁清巷葫芦庙".
		var existing *model.Fact
		if fid, err := a.Store.ResolveAlias(book.ID, key); err == nil && fid > 0 {
			existing, _ = a.Store.GetFact(fid)
		}
		if existing == nil {
			for _, al := range aliases {
				if fid, err := a.Store.ResolveAlias(book.ID, al); err == nil && fid > 0 {
					existing, _ = a.Store.GetFact(fid)
					if existing != nil {
						break
					}
				}
			}
		}
		if existing != nil && existing.ID > 0 {
			// Fold into existing entity: keep its canonical key, merge aliases,
			// keep richer payload, and carry this chunk's evidence forward.
			fact.CanonicalKey = existing.CanonicalKey
			fact.Aliases = mergeStrings(existing.Aliases, append(aliases, key))
			fact.FirstChunkID = existing.FirstChunkID
			for _, old := range existing.Evidence {
				fact.Evidence = append(fact.Evidence, old)
			}
			for k, v := range existing.Payload {
				if empty, ok := fact.Payload[k].(string); ok && empty == "" {
					fact.Payload[k] = v
				} else if _, exists := fact.Payload[k]; !exists {
					fact.Payload[k] = v
				}
			}
		}
		if _, err := a.Store.UpsertFact(fact); err != nil {
			a.log(fmt.Sprintf("[分析] 写入 %s/%s 失败：%v", f.Kind, key, err))
			continue
		}
		saved++
		parts = append(parts, fmt.Sprintf("%s:%s", f.Kind, key))
	}
	summary := fmt.Sprintf("提取 %d 条事实：%s", saved, strings.Join(parts, "、"))
	if len(summary) > 400 {
		summary = summary[:400] + "..."
	}
	a.log(fmt.Sprintf("[分析] 第 %d 块%s（输入 %d / 输出 %d tokens）", chunk.Seq, summary, resp.Usage.PromptTokens, resp.Usage.CompletionTokens))
	return summary, nil
}

// persistGenreSignals accumulates the type evidence extracted from each chunk
// into a single artifact. It is the audit trail that proves the classification
// came from actually reading the book, not a late guess.
func (a *Analyzer) persistGenreSignals(bookID int64, chunk model.Chunk, incoming []genreSignal) error {
	if len(incoming) == 0 {
		return nil
	}
	type stored struct {
		Kind     string `json:"kind"`
		Signal   string `json:"signal"`
		Evidence string `json:"evidence"`
		Chunk    int    `json:"chunk"`
		Chapter  string `json:"chapter"`
	}
	var all []stored
	if art, err := a.Store.GetArtifact(bookID, genreSignalsType); err == nil && art != nil {
		if raw, ok := art.Payload["signals"]; ok {
			b, _ := json.Marshal(raw)
			_ = json.Unmarshal(b, &all)
		}
	}
	seen := map[string]bool{}
	for _, s := range all {
		seen[s.Kind+"|"+s.Signal] = true
	}
	for _, g := range incoming {
		g.Kind = strings.TrimSpace(g.Kind)
		g.Signal = strings.TrimSpace(g.Signal)
		g.Evidence = strings.TrimSpace(g.Evidence)
		if g.Signal == "" {
			continue
		}
		key := g.Kind + "|" + g.Signal
		if seen[key] {
			continue
		}
		seen[key] = true
		all = append(all, stored{Kind: g.Kind, Signal: g.Signal, Evidence: g.Evidence, Chunk: chunk.Seq, Chapter: chunk.Chapter})
	}
	if len(all) > 300 {
		all = all[len(all)-300:]
	}
	_, err := a.Store.UpsertArtifact(model.Artifact{
		BookID: bookID, Type: genreSignalsType, Title: "类型证据",
		Payload: map[string]any{"signals": all, "count": len(all)}, Status: model.StatusDone,
	})
	return err
}

// GenreSignals returns the accumulated type evidence for a book.
func (a *Analyzer) GenreSignals(bookID int64) []genreSignal {
	art, err := a.Store.GetArtifact(bookID, genreSignalsType)
	if err != nil || art == nil {
		return nil
	}
	raw, ok := art.Payload["signals"]
	if !ok {
		return nil
	}
	b, _ := json.Marshal(raw)
	var out []genreSignal
	_ = json.Unmarshal(b, &out)
	return out
}

// entityExists reports whether a canonical entity (character/setting) already
// exists under this key or any registered alias. Used to avoid cross-kind dupes.
func (a *Analyzer) entityExists(bookID int64, key string) bool {
	facts, err := a.Store.ListFacts(bookID, "")
	if err != nil {
		return false
	}
	for _, f := range facts {
		if f.Kind == model.KindSpecial {
			continue
		}
		if f.CanonicalKey == key {
			return true
		}
		for _, al := range f.Aliases {
			if al == key {
				return true
			}
		}
	}
	return false
}

// factsForChunk returns facts first introduced by a given chunk.
func (a *Analyzer) factsForChunk(bookID, chunkID int64) []model.Fact {
	all, err := a.Store.ListFacts(bookID, "")
	if err != nil {
		return nil
	}
	var out []model.Fact
	for _, f := range all {
		if f.FirstChunkID == chunkID {
			out = append(out, f)
		}
	}
	return out
}

func (a *Analyzer) recentFactsSummary(bookID int64) string {
	// Prefer the rolling digest as cross-chunk context; fall back to recent facts.
	if d := a.Digest(bookID); d != "" {
		return "【跨块剧情摘要】\n" + d + "\n"
	}
	facts, err := a.Store.ListFacts(bookID, "")
	if err != nil || len(facts) == 0 {
		return ""
	}
	// Keep a generous window of recent facts for dedup context.
	if len(facts) > 200 {
		facts = facts[len(facts)-200:]
	}
	var b strings.Builder
	b.WriteString("【已提取事实摘要（供去重参考）】\n")
	for _, f := range facts {
		name, _ := f.Payload["name"].(string)
		if name == "" {
			name = f.CanonicalKey
		}
		b.WriteString(fmt.Sprintf("- %s: %s\n", f.Kind, name))
	}
	return b.String()
}

// GenerateBrief builds the story brief from the rolling digest.
// The digest is an incrementally maintained, bounded summary of all analyzed
// chunks — this avoids feeding a whole novel to the model at once.
func (a *Analyzer) GenerateBrief(ctx context.Context, book *model.Book) (map[string]any, error) {
	facts, err := a.Store.ListFacts(book.ID, "")
	if err != nil || len(facts) == 0 {
		return nil, fmt.Errorf("尚无事实档案，请先分析")
	}
	var fb strings.Builder
	for _, f := range facts {
		payload, _ := json.Marshal(f.Payload)
		fmt.Fprintf(&fb, "- [%s] %s（别名：%s）：%s\n", f.Kind, f.CanonicalKey, strings.Join(f.Aliases, "、"), string(payload))
	}
	user := fmt.Sprintf("书籍：《%s》\n\n【全书结构化事实档案（共 %d 条，由逐块分析提取）】\n%s", book.Title, len(facts), fb.String())
	if signals := a.GenreSignals(book.ID); len(signals) > 0 {
		var gb strings.Builder
		for _, g := range signals {
			fmt.Fprintf(&gb, "- [%s] %s ｜ 原文证据：%s\n", g.Kind, g.Signal, g.Evidence)
		}
		user += "\n\n【拆书阶段逐块记录的类型证据（category 判定必须以此为准）】\n" + gb.String()
	}
	msgs := []llm.Message{
		{Role: "system", Content: briefSystemPrompt},
		{Role: "user", Content: user},
	}
	var brief map[string]any
	for attempt := 0; attempt < 2; attempt++ {
		resp, err := a.LLM.Chat(ctx, msgs, map[string]any{"json": true})
		if err != nil {
			return nil, err
		}
		clean := stripFences(resp.Content)
		if e := json.Unmarshal([]byte(clean), &brief); e == nil {
			// Optional module switches must always exist; the LLM may omit them.
			for _, key := range []string{"memory_module", "encyclopedia_module"} {
				if _, ok := brief[key]; !ok {
					brief[key] = false
				}
			}
			if _, err := a.Store.UpsertArtifact(model.Artifact{
				BookID: book.ID, Type: "brief", Title: "故事设定卡", Payload: brief, Status: model.StatusDone,
			}); err != nil {
				return nil, err
			}
			a.log(fmt.Sprintf("[设定卡] 已生成（%d tokens）", resp.Usage.TotalTokens))
			return brief, nil
		}
		msgs = append(msgs,
			llm.Message{Role: "assistant", Content: resp.Content},
			llm.Message{Role: "user", Content: "请只输出严格 JSON，不要解释。"})
	}
	return nil, fmt.Errorf("设定卡生成失败：JSON 格式无效")
}

// GeneratePrompt builds the core prompt (ppt) from the brief.
func (a *Analyzer) GeneratePrompt(ctx context.Context, book *model.Book, brief map[string]any) (string, error) {
	b, _ := json.Marshal(brief)
	msgs := []llm.Message{
		{Role: "system", Content: promptGenerationSystem},
		{Role: "user", Content: "故事设定卡：\n" + string(b)},
	}
	var text string
	var problems []string
	for attempt := 0; attempt < 3; attempt++ {
		resp, err := a.LLM.Chat(ctx, msgs, map[string]any{})
		if err != nil {
			return "", err
		}
		text = strings.TrimSpace(resp.Content)
		text = strings.TrimPrefix(text, "```markdown")
		text = strings.TrimPrefix(text, "```")
		text = strings.TrimSuffix(text, "```")
		text = strings.TrimSpace(text)
		problems = validatePrompt(text, brief)
		if len(problems) == 0 {
			break
		}
		a.log(fmt.Sprintf("[提示词] 第 %d 次校验未通过（%d 项）：%s", attempt+1, len(problems), formatProblems(problems)))
		msgs = append(msgs,
			llm.Message{Role: "assistant", Content: resp.Content},
			llm.Message{Role: "user", Content: "请修正以下问题后重新输出完整提示词，不要解释：\n" + formatProblems(problems)},
		)
	}
	if len(problems) > 0 {
		return "", fmt.Errorf("提示词校验未通过：%s", formatProblems(problems))
	}
	text = stripPromptMeta(text)
	optionalNo := 11
	if encyclopediaModuleEnabled(brief) {
		text = strings.TrimRight(text, "\n") + "\n" +
			strings.Replace(encyclopediaModulePrompt, "__N__", fmt.Sprintf("%d", optionalNo), 1)
		optionalNo++
	}
	if memoryModuleEnabled(brief) {
		text = strings.TrimRight(text, "\n") + "\n" +
			strings.Replace(memoryModulePrompt, "__N__", fmt.Sprintf("%d", optionalNo), 1)
	}
	if _, err := a.Store.UpsertArtifact(model.Artifact{
		BookID: book.ID, Type: "prompt", Title: "核心提示词", PayloadText: text, Status: model.StatusDone,
	}); err != nil {
		return "", err
	}
	a.log(fmt.Sprintf("[提示词] 已生成，长度 %d", len(text)))
	return text, nil
}

// WorldBookEntry is a generated world-book entry.
type WorldBookEntry struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Keywords []string `json:"keywords"`
	Content  string   `json:"content"`
	Phase    string   `json:"phase"`
	Related  string   `json:"related"`
}

// GenerateWorldBook builds world-book entries from the brief.
func (a *Analyzer) GenerateWorldBook(ctx context.Context, book *model.Book, brief map[string]any) ([]WorldBookEntry, error) {
	b, _ := json.Marshal(brief)
	msgs := []llm.Message{
		{Role: "system", Content: worldbookSystem},
		{Role: "user", Content: "故事设定卡：\n" + string(b)},
	}
	var wrapper struct {
		Entries []WorldBookEntry `json:"entries"`
	}
	var problems []string
	for attempt := 0; attempt < 3; attempt++ {
		resp, err := a.LLM.Chat(ctx, msgs, map[string]any{"json": true})
		if err != nil {
			return nil, err
		}
		clean := stripFences(resp.Content)
		if e := json.Unmarshal([]byte(clean), &wrapper); e == nil && len(wrapper.Entries) > 0 {
			problems = validateWorldBook(wrapper.Entries, brief)
			if len(problems) == 0 {
				if _, err := a.Store.UpsertArtifact(model.Artifact{
					BookID: book.ID, Type: "worldbook", Title: "世界书词条", Payload: map[string]any{"entries": wrapper.Entries}, Status: model.StatusDone,
				}); err != nil {
					return nil, err
				}
				a.log(fmt.Sprintf("[世界书] 已生成 %d 条词条", len(wrapper.Entries)))
				return wrapper.Entries, nil
			}
			a.log(fmt.Sprintf("[世界书] 第 %d 次校验未通过（%d 项）：%s", attempt+1, len(problems), formatProblems(problems)))
			msgs = append(msgs,
				llm.Message{Role: "assistant", Content: resp.Content},
				llm.Message{Role: "user", Content: "请修正以下问题后重新输出 {\"entries\":[...]} 严格 JSON：\n" + formatProblems(problems)},
			)
			continue
		}
		msgs = append(msgs,
			llm.Message{Role: "assistant", Content: resp.Content},
			llm.Message{Role: "user", Content: "请只输出 {\"entries\":[...]} 严格 JSON。"})
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("世界书校验未通过：%s", formatProblems(problems))
	}
	return nil, fmt.Errorf("世界书生成失败：JSON 格式无效")
}

// GenerateLandingPage builds the landing-page HTML from the brief.
func (a *Analyzer) GenerateLandingPage(ctx context.Context, book *model.Book, brief map[string]any) (string, error) {
	b, _ := json.Marshal(brief)
	msgs := []llm.Message{
		{Role: "system", Content: landingPageSystem},
		{Role: "user", Content: "故事设定卡：\n" + string(b)},
	}
	var html string
	for attempt := 0; attempt < 2; attempt++ {
		resp, err := a.LLM.Chat(ctx, msgs, map[string]any{})
		if err != nil {
			return "", err
		}
		html = strings.TrimSpace(resp.Content)
		html = strings.TrimPrefix(html, "```html")
		html = strings.TrimPrefix(html, "```")
		html = strings.TrimSuffix(html, "```")
		html = strings.TrimSpace(html)
		missing := landingMissing(html)
		if strings.Contains(strings.ToLower(html), "</html>") && len(missing) == 0 {
			break
		}
		a.log(fmt.Sprintf("[引导页] 内容不完整（长度 %d，缺失 %v），重试中", len(html), missing))
		msgs = append(msgs,
			llm.Message{Role: "assistant", Content: resp.Content},
			llm.Message{Role: "user", Content: "上次输出未写完 </html>。请重新输出完整单文件 HTML：保留 TAB 页、SVG 氛围动画、自定义表单（姓名/性别/年龄/身份/背景/样貌）、复制按钮与剪贴板脚本，并以 </html> 结尾。不要因篇幅删减内容。"})
		html = ""
	}
	if html == "" {
		return "", fmt.Errorf("引导页生成失败：重试后 HTML 仍不完整")
	}
	if _, err := a.Store.UpsertArtifact(model.Artifact{
		BookID: book.ID, Type: "landing", Title: "引导页", PayloadText: html, Status: model.StatusDone,
	}); err != nil {
		return "", err
	}
	a.log(fmt.Sprintf("[引导页] 已生成，长度 %d", len(html)))
	return html, nil
}

// GeneratePostTx builds the style rule text.
func (a *Analyzer) GeneratePostTx(ctx context.Context, book *model.Book, brief map[string]any) (string, error) {
	b, _ := json.Marshal(brief)
	user := "故事设定卡：\n" + string(b)
	narration, dialogue := a.styleSample(book)
	if narration != "" || dialogue != "" {
		user += "\n\n【原文样本（从《" + book.Title + "》抽取，两类样本必须分别归纳）】"
		user += "\n\n【A. 行文样本（引号外的叙述文字）】\n" + narration
		user += "\n\n【B. 人物台词样本（引号内对白，前面是说话人线索）】\n" + dialogue
	}
	msgs := []llm.Message{
		{Role: "system", Content: postTxSystem},
		{Role: "user", Content: user},
	}
	resp, err := a.LLM.Chat(ctx, msgs, map[string]any{})
	if err != nil {
		return "", err
	}
	return truncatePostTx(strings.TrimSpace(stripFences(resp.Content))), nil
}

// stripPromptMeta removes explanatory lines that describe how the prompt was
// built or where details live. The shipped prompt is runtime rules only;
// such meta text is useful in the generator instruction but useless to the AI
// that actually runs the game.
func stripPromptMeta(text string) string {
	metaPhrases := []string{
		"由世界书词条", "世界书词条承载", "不在本节展开", "不在此展开",
		"本节只列", "只列常驻索引", "只写骨架", "详细设定由世界书",
		"由程序按开关追加", "本节模板禁止自行生成", "主题校验规则",
	}
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		skip := false
		for _, p := range metaPhrases {
			if strings.Contains(line, p) {
				skip = true
				break
			}
		}
		if !skip {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// truncatePostTx caps the style card at 800 runes on paragraph boundaries so
// a verbose model cannot bloat the final game package.
func truncatePostTx(text string) string {
	r := []rune(text)
	if len(r) <= 800 {
		return text
	}
	cut := 800
	// Prefer the last paragraph/sentence boundary within the limit.
	for i := cut - 1; i > cut/2; i-- {
		if r[i] == '\n' && i+1 < len(r) && r[i+1] == '\n' {
			cut = i
			break
		}
	}
	return strings.TrimSpace(string(r[:cut]))
}

// styleSample pulls narration and dialogue samples separately from the source
// novel. Narration voice and character speech are two different styles and must
// be summarized independently, otherwise the game prose slips out of character.
func (a *Analyzer) styleSample(book *model.Book) (narration, dialogue string) {
	if book == nil || book.FilePath == "" {
		return "", ""
	}
	res, err := chunker.ReadFile(book.FilePath)
	if err != nil || res == nil || len(res.Text) == 0 {
		return "", ""
	}
	runes := []rune(res.Text)
	const window = 5000
	starts := []int{0}
	if len(runes) > window*2 {
		starts = append(starts, len(runes)/3, len(runes)*2/3)
	}
	var narrParts, dialParts []string
	for _, st := range starts {
		if st < 0 {
			st = 0
		}
		end := st + window
		if end > len(runes) {
			end = len(runes)
		}
		if end <= st {
			continue
		}
		n, d := splitStyleWindow(string(runes[st:end]))
		if n != "" {
			narrParts = append(narrParts, n)
		}
		if d != "" {
			dialParts = append(dialParts, d)
		}
	}
	return clipRunes(strings.Join(narrParts, "\n\n……\n\n"), 4500),
		clipRunes(strings.Join(dialParts, "\n"), 4500)
}

// splitStyleWindow separates quoted speech (with its speaker cue) from the
// surrounding narration. Chinese quotation marks are handled in rune space.
func splitStyleWindow(text string) (narration, dialogue string) {
	rs := []rune(text)
	var narr, dial strings.Builder
	i := 0
	for i < len(rs) {
		ch := rs[i]
		if ch == '“' || ch == '「' || ch == '『' {
			closing := '”'
			if ch == '「' {
				closing = '」'
			} else if ch == '『' {
				closing = '』'
			}
			j := i + 1
			for j < len(rs) && rs[j] != closing {
				j++
			}
			if j < len(rs) && j-i > 1 {
				// Keep a short speaker cue so dialogue style can be attributed.
				from := i - 24
				if from < 0 {
					from = 0
				}
				prefix := string(rs[from:i])
				if k := strings.LastIndexAny(prefix, "\n。！？；："); k >= 0 {
					prefix = prefix[k+1:]
				}
				pr := []rune(strings.TrimSpace(prefix))
				if len(pr) > 24 {
					pr = pr[len(pr)-24:]
				}
				dial.WriteString(string(pr))
				dial.WriteRune(ch)
				dial.WriteString(string(rs[i+1 : j]))
				dial.WriteRune(closing)
				dial.WriteString("\n")
				i = j + 1
				continue
			}
		}
		narr.WriteRune(ch)
		i++
	}
	return strings.TrimSpace(narr.String()), strings.TrimSpace(dial.String())
}

func clipRunes(s string, limit int) string {
	rs := []rune(s)
	if len(rs) <= limit {
		return s
	}
	return string(rs[:limit])
}

// sanitizeHTML performs a basic safety pass on generated landing pages.
func sanitizeHTML(html string) string {
	re := regexp.MustCompile(`(?i)<script[^>]*>[\s\S]*?</script>`)
	html = re.ReplaceAllString(html, "")
	re = regexp.MustCompile(`(?i)\son\w+\s*=\s*"[^"]*"`)
	html = re.ReplaceAllString(html, "")
	re = regexp.MustCompile(`(?i)\son\w+\s*=\s*'[^']*'`)
	html = re.ReplaceAllString(html, "")
	return html
}

// SortEntries ensures deterministic entry order.
func SortEntries(entries []WorldBookEntry) {
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
}

// landingMissing checks the generated HTML for mandatory elements.
func landingMissing(html string) []string {
	lower := strings.ToLower(html)
	required := []string{
		"姓名", "性别", "年龄", "身份", "背景", "样貌",
		"开始第一幕剧情", "clipboard", "<html", "</html>",
	}
	var missing []string
	for _, kw := range required {
		if !strings.Contains(lower, strings.ToLower(kw)) {
			missing = append(missing, kw)
		}
	}
	if !strings.Contains(lower, "tab") {
		missing = append(missing, "TAB")
	}
	if !strings.Contains(lower, "<svg") {
		missing = append(missing, "SVG")
	}
	return missing
}
