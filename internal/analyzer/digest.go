// Incremental rolling digest: each analyzed chunk is folded into a bounded,
// continuously updated summary. Downstream analysis and product generation read
// the digest instead of being fed the full book at once.
package analyzer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"bookweave/internal/llm"
	"bookweave/internal/model"
)

const digestType = "digest"

const digestSystem = `你是长篇小说档案管理员。任务是把「当前剧情摘要」与「本块新增事实」合并成一份更新后的摘要，供后续分析与创作使用。

输出要求：
0. 【只归档，不评论·最高优先级】你是档案管理员，不是评论家。只记录原文发生了什么、人物是什么样，绝不写你的理解、赏析、评价、道德判断、动机揣测、创作意图，以及"这说明/可见/反映/体现/由此可见/不难看出"等推论句式。禁止给人贴"善良/卑劣/可怜"一类标签，除非那是原文明确写出的定性。禁止写说明文式的背景介绍、段落总结、升华点评。字段里只放事实和原文表述，放不下就精简，不要用议论凑数。
1. 只输出摘要正文（Markdown），不要解释、不要代码块标记。
2. 固定六个小节，标题严格如下，即使某类暂无内容也保留标题并写"（暂无）"：
   ## 人物
   ## 关系
   ## 事件线
   ## 世界观设定
   ## 特殊设定
   ## 类型证据
3. 【归档原则】摘要是"浓缩档案"，不是原文摘录。每条信息必须归入它所属的字段/小节，用你自己的话提炼成准确简洁的表述；关键处配一句原文引用作为佐证即可。禁止整段照搬原文——把原文全搬进来等于抄书，会淹没有用信息，也浪费后续读取的上下文。摘录原文不得成为摘要主体：引用只作点睛，概括才是正文。
4. 每类信息的字段与写法：
   - 人物：按字段归档，姓名/别名、年龄、性别、身份、性格、背景身世、外貌、身体数据（身高体态/面色/健康/伤痕胎记/举止气度等原文提到的）、初始状态、核心诉求、阵营、结局线索，各归各位，不要揉成一团。玩家要扮演真实的人而非纸片人，身体数据尤其不能丢。某字段无内容就写"原文未提"，不要臆造。人物的后续发展（如升迁、患病、出家、新别名）归入该人物对应字段下的"状态变化"，而不是另起一条或散落到别处。
   - 关系：标明双方与性质（君臣/父子/师徒/盟友/敌对/恋慕/主仆等），有发展就补注，同一对关系合并为一条。
   - 事件线：按大致先后排列，标明出处块号；每条写清起因、经过、结果与涉及人物，用概括语，不照抄情节原文。
   - 世界观设定：按"地理/势力/制度/组织/风俗/物品"归类归档，社会结构、权力格局、身份阶层、礼法制度、时代氛围、价值观、习俗信仰都写进对应类别；每条写清作用与规则（禁忌/惯例/约束），规则有就记，不要只罗列名词。
   - 特殊设定：超常能力/因果法则/独特机制，记录规则细则、限制与代价、来源、典型表现；与世界观设定不要重复记同一件事。
   - 类型证据：这是判定小说类型的直接依据，必须逐条保留【输入的类型证据】里的 kind/signal/evidence，按 kind 分组（时代/语体/社会形态/超自然/题材/频道语气/叙事视角）。这是全书的"类型档案"，后续设定卡会据此判定 genre/channel/narrative_mode；原文引用是本节的证据本体，必须保留，也不要臆造原文没有的线索。同类线索来自不同块可并列记录并标块号。
5. 【引用尺度】除"类型证据"节外，各节原文引用一律控制在 60 字以内、只在关键处使用；一条信息最多一处引用。人物档案以字段化描述为主，不要大段引原文对话或描写。
6. 【增量合并】保留当前摘要中仍然有效的信息，只补充或修正本块新事实带来的变化。人物后续有发展就更新其原条目对应字段，而不是另起一条；新出现的人物才新增条目。类型证据只增不减。
7. 【不限制总字数】本摘要不设字数上限——内容该多长就多长，完整性优先。控制篇幅靠第 3、5 条的"提炼+限量引用"，不靠删字段、删人物或压缩类型证据。
8. 不要臆造原文没有的信息；不确定的标注"（待确认）"。原文没提的字段不要补写。`

// Digest returns the rolling digest text for a book (empty if none yet).
func (a *Analyzer) Digest(bookID int64) string {
	art, err := a.Store.GetArtifact(bookID, digestType)
	if err != nil || art == nil {
		return ""
	}
	return strings.TrimSpace(art.PayloadText)
}

// UpdateDigest folds newly extracted facts from one chunk into the rolling digest.
// It is intentionally incremental: only the current digest plus this chunk's facts
// are sent to the model, never the whole book.
func (a *Analyzer) UpdateDigest(ctx context.Context, book *model.Book, chunk model.Chunk, facts []model.Fact) error {
	if len(facts) == 0 {
		return nil
	}
	current := a.Digest(book.ID)
	if current == "" {
		current = "（尚无摘要，这是第一块）"
	}
	// Serialize only this chunk's new facts.
	var fb strings.Builder
	for _, f := range facts {
		payload, _ := json.Marshal(f.Payload)
		fmt.Fprintf(&fb, "- [%s] %s（别名：%s）：%s\n", f.Kind, f.CanonicalKey, strings.Join(f.Aliases, "、"), string(payload))
	}
	var gb strings.Builder
	for _, g := range a.GenreSignals(book.ID) {
		fmt.Fprintf(&gb, "- [%s] %s ｜ 原文：%s\n", g.Kind, g.Signal, g.Evidence)
	}
	user := fmt.Sprintf("【当前摘要】\n%s\n\n【第 %d 块（%s）新增事实】\n%s", current, chunk.Seq, chunk.Chapter, fb.String())
	if gb.Len() > 0 {
		user += "\n\n【累计类型证据（必须原样保留到「类型证据」节，不得删减）】\n" + gb.String()
	}
	user += "\n\n请输出更新后的完整摘要。"
	msgs := []llm.Message{
		{Role: "system", Content: digestSystem},
		{Role: "user", Content: user},
	}
	var text string
	for attempt := 0; attempt < 2; attempt++ {
		resp, err := a.LLM.Chat(ctx, msgs, map[string]any{})
		if err != nil {
			return err
		}
		text = strings.TrimSpace(stripFences(resp.Content))
		if hasDigestSections(text) {
			break
		}
		a.log(fmt.Sprintf("[digest] malformed output at chunk %d, retrying", chunk.Seq))
		msgs = append(msgs,
			llm.Message{Role: "assistant", Content: resp.Content},
			llm.Message{Role: "user", Content: "请严格按六个小节标题（## 人物 / ## 关系 / ## 事件线 / ## 世界观设定 / ## 特殊设定 / ## 类型证据）重新输出完整摘要。"})
		text = ""
	}
	if text == "" {
		return fmt.Errorf("digest update failed at chunk %d", chunk.Seq)
	}
	if _, err := a.Store.UpsertArtifact(model.Artifact{
		BookID: book.ID, Type: digestType, Title: "滚动剧情摘要", PayloadText: text, Status: model.StatusDone,
	}); err != nil {
		return err
	}
	a.log(fmt.Sprintf("[digest] chunk %d folded, len=%d", chunk.Seq, len([]rune(text))))
	return nil
}

func hasDigestSections(s string) bool {
	for _, h := range []string{"## 人物", "## 关系", "## 事件线", "## 世界观设定", "## 特殊设定", "## 类型证据"} {
		if !strings.Contains(s, h) {
			return false
		}
	}
	return true
}

// RebuildDigest generates the rolling digest from all extracted facts in a
// single LLM call, instead of folding one chunk at a time. Per-chunk analysis
// no longer maintains the digest; it is built once after analysis completes.
func (a *Analyzer) RebuildDigest(ctx context.Context, book *model.Book) error {
	facts, err := a.Store.ListFacts(book.ID, "")
	if err != nil {
		return err
	}
	if len(facts) == 0 {
		return fmt.Errorf("尚无事实，无法生成摘要")
	}
	var fb strings.Builder
	for _, f := range facts {
		payload, _ := json.Marshal(f.Payload)
		fmt.Fprintf(&fb, "- [%s] %s（别名：%s）：%s\n", f.Kind, f.CanonicalKey, strings.Join(f.Aliases, "、"), string(payload))
	}
	var gb strings.Builder
	for _, g := range a.GenreSignals(book.ID) {
		fmt.Fprintf(&gb, "- [%s] %s ｜ 原文：%s\n", g.Kind, g.Signal, g.Evidence)
	}
	user := fmt.Sprintf("书籍：《%s》\n\n【全书提取的事实（共 %d 条）】\n%s", book.Title, len(facts), fb.String())
	if gb.Len() > 0 {
		user += "\n\n【类型证据（必须完整保留到「类型证据」节）】\n" + gb.String()
	}
	user += "\n\n请按六个小节输出完整摘要。"

	msgs := []llm.Message{
		{Role: "system", Content: digestSystem},
		{Role: "user", Content: user},
	}
	var text string
	for attempt := 0; attempt < 2; attempt++ {
		resp, err := a.LLM.Chat(ctx, msgs, map[string]any{})
		if err != nil {
			return err
		}
		text = strings.TrimSpace(stripFences(resp.Content))
		if hasDigestSections(text) {
			break
		}
		a.log(fmt.Sprintf("[digest] 第 %d 次输出格式不符，重试", attempt+1))
		msgs = append(msgs,
			llm.Message{Role: "assistant", Content: resp.Content},
			llm.Message{Role: "user", Content: "请严格按六个小节标题重新输出完整摘要。"})
		text = ""
	}
	if text == "" {
		return fmt.Errorf("摘要生成失败：输出格式不符")
	}
	if _, err := a.Store.UpsertArtifact(model.Artifact{
		BookID: book.ID, Type: digestType, Title: "滚动剧情摘要", PayloadText: text, Status: model.StatusDone,
	}); err != nil {
		return err
	}
	a.log(fmt.Sprintf("[digest] 由 %d 条事实一次性生成，长度 %d 字符", len(facts), len([]rune(text))))
	return nil
}
