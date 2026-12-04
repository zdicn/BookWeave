package analyzer

import (
	"strconv"
	"strings"
	"testing"
)

func baseBrief() map[string]any {
	return map[string]any{
		"category":      map[string]any{"genre": "古典世情", "subgenres": []any{}},
		"selected_role": "贾宝玉",
		"protagonist":   map[string]any{"name": "贾宝玉"},
	}
}

func TestValidatePromptRejectsFixedRole(t *testing.T) {
	b := baseBrief()
	text := "玩家扮演贾宝玉，你绝不替玩家决定其言行。开场"
	problems := validatePrompt(text, b)
	found := false
	for _, p := range problems {
		if strings.Contains(p, "写死了玩家扮演角色") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected fixed-role problem, got: %v", problems)
	}
}

func TestValidatePromptAcceptsRuntimeRole(t *testing.T) {
	b := baseBrief()
	// Build a minimal text satisfying all structural checks.
	var sb strings.Builder
	for i := 1; i <= 10; i++ {
		sb.WriteString("\n##### ")
		sb.WriteString(strconv.Itoa(i))
		sb.WriteString(". 模块\n")
	}
	sb.WriteString("\n玩家扮演角色以玩家开场声明的姓名/身份为准。\n")
	sb.WriteString("<details><summary>♦️ 玩家面板</summary>\n")
	sb.WriteString("🔧 自动拓展组 阶段进度 50% 好感度 信任度 相遇状态 攻略状态 内心 性格标签\n</details>\n")
	sb.WriteString("<summary>🎭 互动角色</summary>\n")
	sb.WriteString("<thinking>思考</thinking> 🏙️ 场景 🕒 时间 行动选项\n")
	sb.WriteString("禁止 OOC 全知 状态栏 强行归类 凭空产生 讨好 不存在\n")
	problems := validatePrompt(sb.String(), b)
	if len(problems) > 0 {
		t.Fatalf("unexpected problems: %v", problems)
	}
}

// Regression: a single "禁止" in one entry must not neutralize genre checks
// for every other entry (the old code concatenated all entries into one line).
func TestValidateWorldBookGenrePerEntry(t *testing.T) {
	b := map[string]any{
		"category": map[string]any{"genre": "古典世情", "subgenres": []any{}},
	}
	// Each entry has enough distinct genre markers to trigger independently.
	// Entry2 puts "禁止" on its own line so only that line is exempted; the
	// genre markers on other lines must still be checked.
	entries := []WorldBookEntry{
		{Name: " Entry1", Content: strings.Repeat("侦探 推理 凶手 破案 刑侦 线索 ", 30)},
		{Name: "Entry2", Content: "禁止出现无关设定。\n" + strings.Repeat("机甲 机器人 星际 宇宙飞船 人工智能 基因 ", 30)},
	}
	problems := validateWorldBook(entries, b)
	// Expect 3 findings: detective for entry1, sci-fi for entry2, and commentary.
	n := 0
	for _, p := range problems {
		if strings.Contains(p, "类型不一致") {
			n++
		}
	}
	if n < 2 {
		t.Fatalf("expected per-entry genre problems (>=2), got %d: %v", n, problems)
	}
}

func TestValidatePromptRejectsMetaCommentary(t *testing.T) {
	b := baseBrief()
	text := "##### 3. 角色索引\n本节只列常驻索引，完整档案由世界书词条承载，不在本节展开。\n开场"
	problems := validatePrompt(text, b)
	found := false
	for _, p := range problems {
		if strings.Contains(p, "实现说明") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected meta-commentary problem, got: %v", problems)
	}
}
