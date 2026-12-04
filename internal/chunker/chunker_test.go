package chunker

import (
	"strings"
	"testing"
)

// splitSections must tile the whole text exactly once: no gaps (dropped
// content) and no overlaps (duplicate LLM work / duplicated facts).
func checkTiling(t *testing.T, text string) []Section {
	t.Helper()
	secs := splitSections(text)
	if len(secs) == 0 {
		t.Fatal("splitSections returned no sections")
	}
	var rebuilt strings.Builder
	prevEnd := 0
	for i, s := range secs {
		if len(text) > 0 && (s.Start < 0 || s.End > len(text) || s.Start >= s.End) {
			t.Fatalf("section %d has invalid range [%d,%d) for text len %d", i, s.Start, s.End, len(text))
		}
		if s.Start != prevEnd {
			t.Fatalf("section %d starts at %d but previous ended at %d: gap or overlap", i, s.Start, prevEnd)
		}
		rebuilt.WriteString(text[s.Start:s.End])
		prevEnd = s.End
	}
	if prevEnd != len(text) {
		t.Fatalf("sections end at %d but text length is %d: trailing content dropped", prevEnd, len(text))
	}
	if rebuilt.String() != text {
		t.Fatal("reassembled sections differ from original text")
	}
	return secs
}

func TestSplitSectionsTiling(t *testing.T) {
	cases := []struct {
		name string
		text string
		want int // expected section count
	}{
		{"no headings", "一段没有章节标题的正文。", 1},
		{"three chapters", "序幕\n第一章 甲\nAAAA\n第二章 乙\nBBBB\n第三章 丙\nCCCC\n尾声", 5},
		{"front matter kept", "版权信息\n\n第一章 起\nAAAA\n第二章 承\nBBBB", 3},
		{"single chapter", "前置\n第一章 唯一\n正文内容", 2},
		{"chinese numerals", "第一回 甲\nAAAA\n第一百二十回 乙\nBBBB", 2},
		{"chapter word", "Chapter 1 A\naaaa\nChapter 2 B\nbbbb", 2},
		{"markdown heading", "# 第一章 甲\nAAAA\n## 第二章 乙\nBBBB", 2},
		{"special headings", "楔子\nAAAA\n尾声\nBBBB\n番外\nCCCC", 3},
		{"empty", "", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			secs := checkTiling(t, c.text)
			if len(secs) != c.want {
				t.Fatalf("got %d sections, want %d", len(secs), c.want)
			}
		})
	}
}

func TestSplitSectionsNoDuplicateChapter(t *testing.T) {
	// Regression: the old off-by-one made section i start at matches[i-1],
	// so chapter N appeared in both section N and N+1.
	text := "第一章 甲\nAAAA\n第二章 乙\nBBBB\n第三章 丙\nCCCC"
	secs := splitSections(text)
	seen := map[string]int{}
	for _, s := range secs {
		body := text[s.Start:s.End]
		if strings.Contains(body, "AAAA") && strings.Contains(body, "BBBB") {
			t.Fatalf("section %q contains two chapters' bodies (overlap regression)", s.Title)
		}
		seen[s.Title]++
	}
	for title, n := range seen {
		if n > 1 {
			t.Fatalf("chapter %q appears in %d sections", title, n)
		}
	}
}

func TestPlanChunksOnePerChapter(t *testing.T) {
	text := "版权信息\n\n第一章 甲\nAAAA\n第二章 乙\nBBBB\n第三章 丙\nCCCC"
	chunks, err := PlanChunks(1, text)
	if err != nil {
		t.Fatal(err)
	}
	// Front matter is kept as its own chunk; no chapter is split twice.
	if len(chunks) != 4 {
		t.Fatalf("got %d chunks, want 4 (front matter + 3 chapters)", len(chunks))
	}
	var rebuilt strings.Builder
	for i, c := range chunks {
		if c.Seq != i+1 {
			t.Fatalf("chunk %d has seq %d", i, c.Seq)
		}
		if c.Text == "" || c.TokenEst <= 0 {
			t.Fatalf("chunk %d has empty text or token estimate", i)
		}
		if c.OverlapPrev != 0 {
			t.Fatalf("chunk %d has overlap %d, chapter chunks must not overlap", i, c.OverlapPrev)
		}
		if text[c.CharStart:c.CharEnd] != c.Text {
			t.Fatalf("chunk %d text does not match its byte range", i)
		}
		rebuilt.WriteString(c.Text)
	}
	if rebuilt.String() != text {
		t.Fatal("chunks do not tile the original text exactly once")
	}
}

func TestPlanChunksNoHeadingsIsOneChunk(t *testing.T) {
	text := strings.Repeat("这是一段没有章节标题的正文。", 1000)
	chunks, err := PlanChunks(1, text)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want 1 for text without headings", len(chunks))
	}
	if chunks[0].Text != text {
		t.Fatal("single chunk must contain the whole text")
	}
}

func TestPlanChunksDoesNotSplitLongChapter(t *testing.T) {
	// A chapter longer than the old 6000-token budget must still be one chunk:
	// chapter boundaries win, DeepSeek reads the whole chapter.
	text := "第一章 很长\n" + strings.Repeat("长章节正文。", 20000)
	chunks, err := PlanChunks(1, text)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 {
		t.Fatalf("long chapter was split into %d chunks, want 1", len(chunks))
	}
	if chunks[0].Chapter != "第一章 很长" {
		t.Fatalf("chapter title = %q", chunks[0].Chapter)
	}
}

func TestEstimateTokens(t *testing.T) {
	if got := EstimateTokens("中文测试", 1.5); got != 6 {
		t.Fatalf("EstimateTokens = %d, want 6", got)
	}
	// factor<=0 falls back to 1.5: 2 runes * 1.5 = 3
	if got := EstimateTokens("中文", 0); got != 3 {
		t.Fatalf("default factor: got %d, want 3", got)
	}
}
