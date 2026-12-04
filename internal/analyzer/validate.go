package analyzer

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// validatePrompt checks the generated core prompt against the generator spec.
func validatePrompt(text string, brief map[string]any) []string {
	problems := []string{}
	for i := 1; i <= 10; i++ {
		heading := fmt.Sprintf("##### %d.", i)
		if !strings.Contains(text, heading) {
			problems = append(problems, "缺少模块标题 "+heading)
		}
	}
	// 面板模板本身依赖【姓名】【数值】等运行时占位符，不能把【】一律
	// 判为未替换占位符。仅检测极少数明确的元标记残留（整块等于槽位说明）。
	for _, marker := range []string{"【书名】", "【作品名】", "【世界观名】"} {
		if strings.Contains(text, marker) {
			problems = append(problems, "仍有未替换的元占位符："+marker)
		}
	}
	if !strings.Contains(text, "<details>") || !strings.Contains(text, "</details>") {
		problems = append(problems, "面板未使用 <details> 折叠块")
	}
	if !strings.Contains(text, "🔧 自动拓展组") {
		problems = append(problems, "缺少 🔧 自动拓展组")
	}
	if !strings.Contains(text, "阶段进度") && !strings.Contains(text, "当前阶段") {
		problems = append(problems, "缺少阶段进度字段")
	}
	if !strings.Contains(text, "%") {
		problems = append(problems, "阶段进度缺少百分比")
	}
	for _, kw := range []string{"场景面板", "道具面板", "事件面板", "设定面板", "人物卡面板"} {
		if strings.Contains(text, kw) {
			problems = append(problems, "生成了非法的独立面板类型："+kw)
		}
	}
	if strings.Count(text, "<summary>🎭") > 2 {
		problems = append(problems, "互动角色面板枚举了过多 NPC，应只给可复用模板")
	}
	if hasKeyNPC(brief) {
		for _, field := range []string{"好感度", "信任度", "相遇状态", "攻略状态", "内心", "性格标签"} {
			if !strings.Contains(text, field) {
				problems = append(problems, "互动角色面板缺少 "+field)
			}
		}
	}
	if !strings.Contains(text, "<thinking>") || !strings.Contains(text, "</thinking>") {
		problems = append(problems, "思维链缺少 <thinking> 标签")
	}
	if !strings.Contains(text, "🏙️") || !strings.Contains(text, "🕒") {
		problems = append(problems, "输出格式缺少状态栏场景/时间")
	}
	if !strings.Contains(text, "行动选项") && !strings.Contains(text, "可选行动") {
		problems = append(problems, "缺少行动选项")
	}
	for _, kw := range []string{"OOC", "全知", "状态栏", "强行归类", "凭空产生", "讨好", "不存在"} {
		if !strings.Contains(text, kw) {
			problems = append(problems, "禁止行为缺少关键项："+kw)
		}
	}
	problems = append(problems, validateGenreConsistency(text, brief)...)
	problems = append(problems, validateNoCommentary(text, "核心提示词")...)
	return problems
}

// commentaryMarkers are high-risk phrases DeepSeek tends to inject: literary
// criticism, moral judgment, author-intention speculation and filler praise.
var commentaryMarkers = []string{
	"可见", "由此可见", "不难看出", "这说明", "这反映", "这体现", "体现了", "凸显了", "揭示",
	"由此可见", "可以说", "总的来说", "总而言之", "综上所述", "值得一提的是",
	"作者想表达", "作者借此", "作者意在", "本剧深刻", "这部作品", "极具", "令人回味",
	"入木三分", "淋漓尽致", "文笔优美", "符合原著", "值得一玩", "匠心独运",
}

// validateNoCommentary flags essay-style commentary that slipped into a
// deliverable. Lines that explicitly forbid these (negations) are exempt.
func validateNoCommentary(text, label string) []string {
	negatives := []string{"禁止", "不得", "严禁", "不要", "不写", "不许", "避免", "不可", "不能"}
	hits := []string{}
	for _, line := range strings.Split(text, "\n") {
		neg := false
		for _, n := range negatives {
			if strings.Contains(line, n) {
				neg = true
				break
			}
		}
		if neg {
			continue
		}
		for _, m := range commentaryMarkers {
			if strings.Contains(line, m) {
				hits = append(hits, m)
			}
		}
		if len(hits) >= 3 {
			break
		}
	}
	if len(hits) >= 3 {
		return []string{fmt.Sprintf("%s出现评论/赏析腔（%s），应只写可执行的成品规则", label, strings.Join(hits, "、"))}
	}
	return nil
}

// genreSignatures lists strong vocabulary markers for each story genre. A
// romance novel that suddenly reads like a detective story is a hard failure.
var genreSignatures = map[string][]string{
	"古典世情":  {"才子佳人", "大观园", "府邸", "小姐", "丫鬟", "姻缘", "相思", "闺阁", "诗社", "礼教"},
	"悬疑推理":  {"侦探", "推理", "破案", "凶手", "案件", "线索", "审讯", "刑侦", "密室", "尸体", "侦查", "探长"},
	"玄幻异世界": {"修炼", "灵力", "境界", "斗气", "魔法", "异世界", "魔兽", "剑圣", "魂环"},
	"仙侠修真":  {"筑基", "元婴", "金丹", "修真", "飞升", "道友", "宗门", "灵石"},
	"穿越重生":  {"穿越", "重生", "系统", "回到过去", "现代记忆", "穿越者"},
	"现代都市":  {"写字楼", "手机", "汽车", "咖啡", "公司", "白领", "地铁", "电脑", "酒吧"},
	"科幻未来":  {"宇宙飞船", "机甲", "机器人", "星际", "人工智能", "基因", "太空舱", "未来世界"},
	"历史权谋":  {"朝堂", "权谋", "太子", "皇帝", "奏折", "宦官", "夺嫡", "朝政"},
	"军事历史":  {"部队", "军营", "战场", "将军", "战役", "士兵", "指挥官"},
	"网文男频":  {"升级", "打脸", "逆袭", "爽点", "境界突破", "扮猪吃虎"},
	"网文女频":  {"甜宠", "虐恋", "宫斗", "宅斗", "嫡女", "王妃", "总裁"},
}

// validateGenreConsistency rejects output that drifts into a different genre
// than the brief declares (e.g. a romance written as a detective story).
func validateGenreConsistency(text string, brief map[string]any) []string {
	cat, ok := brief["category"].(map[string]any)
	if !ok {
		return nil
	}
	genre, _ := cat["genre"].(string)
	genre = strings.TrimSpace(genre)
	if genre == "" {
		return nil
	}
	allowed := map[string]bool{genre: true}
	if subs, ok := cat["subgenres"].([]any); ok {
		for _, s := range subs {
			if name, ok := s.(string); ok {
				allowed[strings.TrimSpace(name)] = true
			}
		}
	}
	negatives := []string{"禁止", "不得", "严禁", "不允许", "避免", "不写", "不生成", "不可", "不要", "不许"}
	lines := strings.Split(text, "\n")
	for g, words := range genreSignatures {
		if allowed[g] {
			continue
		}
		hits := []string{}
		for _, w := range words {
			for _, line := range lines {
				if !strings.Contains(line, w) {
					continue
				}
				negated := false
				for _, neg := range negatives {
					if strings.Contains(line, neg) {
						negated = true
						break
					}
				}
				if !negated {
					hits = append(hits, w)
					break
				}
			}
		}
		if len(hits) >= 2 {
			return []string{fmt.Sprintf("类型不一致：设定卡分类为「%s」，但文本出现「%s」特征词（%s），疑似写成了该类型", genre, g, strings.Join(hits, "、"))}
		}
	}
	return nil
}

// validateWorldBook checks entry count, length, keywords and hard caps.
func validateWorldBook(entries []WorldBookEntry, brief map[string]any) []string {
	problems := []string{}
	if len(entries) == 0 {
		problems = append(problems, "世界书没有任何词条")
	}
	if len(entries) > 1000 {
		problems = append(problems, fmt.Sprintf("世界书 %d 条，超过 1000 条上限", len(entries)))
	}
	if ets, ok := brief["entry_types"].([]any); ok && len(ets) > 0 && len(entries) != len(ets) {
		problems = append(problems, fmt.Sprintf("词条数 %d 与 entry_types 数量 %d 不一致", len(entries), len(ets)))
	}
	generic := map[string]bool{
		"的": true, "了": true, "一个": true, "是": true, "在": true,
		"和": true, "与": true, "及": true, "这": true, "那": true,
	}
	var allContent strings.Builder
	for i, e := range entries {
		label := fmt.Sprintf("词条%d(%s)", i+1, e.Name)
		if strings.TrimSpace(e.Name) == "" {
			problems = append(problems, label+" 缺少名称")
		}
		n := utf8.RuneCountInString(e.Content)
		if n > 20000 {
			problems = append(problems, label+fmt.Sprintf(" 内容 %d 字，超过 20000 字硬上限", n))
		} else if n < 150 || n > 2000 {
			problems = append(problems, label+fmt.Sprintf(" 内容 %d 字，要求 150-2000 字", n))
		}
		for _, kw := range e.Keywords {
			if generic[strings.TrimSpace(kw)] {
				problems = append(problems, label+" 使用了通用虚词关键词："+kw)
			}
		}
		allContent.WriteString(e.Name)
		allContent.WriteString(e.Content)
	}
	problems = append(problems, validateGenreConsistency(allContent.String(), brief)...)
	problems = append(problems, validateNoCommentary(allContent.String(), "世界书")...)
	return problems
}

func hasKeyNPC(brief map[string]any) bool {
	v, ok := brief["key_npcs"].([]any)
	return ok && len(v) > 0
}

func formatProblems(problems []string) string {
	parts := make([]string, 0, len(problems))
	for _, p := range problems {
		parts = append(parts, "- "+p)
	}
	return strings.Join(parts, "\n")
}
