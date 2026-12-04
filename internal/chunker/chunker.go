// Package chunker imports book files and cuts them into analysis chunks.
package chunker

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"bookweave/internal/model"
)

var (
	chapterRE = regexp.MustCompile(`(?m)^[ \t]*(?:#{1,6}[ \t]*)?(?:第[0-9一二三四五六七八九十百千零〇两]+[回章节卷篇部集]|卷[0-9一二三四五六七八九十百千零〇两]+|[Cc]hapter[ \t]+\d+|楔子|引子|序章|序言|尾声|终章|番外|后记)[ 　\t：:·—\-]*(.*)$`)
	bomRE     = regexp.MustCompile(`^\xEF\xBB\xBF`)
	blankRun  = regexp.MustCompile(`\n{3,}`)
)

// ImportResult describes one imported file.
type ImportResult struct {
	Path      string
	Title     string
	Hash      string
	Text      string
	CharCount int
}

// ReadFile reads a UTF-8 (or GB18030 fallback) text file and normalizes it.
func ReadFile(path string) (*ImportResult, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := string(raw)
	if !utf8.ValidString(text) {
		// GB18030 fallback via iconv-less decoding is not available in stdlib;
		// try utf16 BOM then report clearly.
		if len(raw) >= 2 && ((raw[0] == 0xFF && raw[1] == 0xFE) || (raw[0] == 0xFE && raw[1] == 0xFF)) {
			text = decodeUTF16(raw)
		} else {
			return nil, fmt.Errorf("文件 %s 不是有效的 UTF-8 编码，请先转换为 UTF-8", path)
		}
	}
	text = bomRE.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "\u3000\u3000", "")
	text = blankRun.ReplaceAllString(text, "\n\n")
	text = strings.TrimSpace(text)

	h := sha256.Sum256([]byte(text))
	title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return &ImportResult{
		Path: path, Title: title, Hash: hex.EncodeToString(h[:]),
		Text: text, CharCount: utf8.RuneCountInString(text),
	}, nil
}

func decodeUTF16(b []byte) string {
	be := b[0] == 0xFE && b[1] == 0xFF
	var u16 []uint16
	for i := 2; i+1 < len(b); i += 2 {
		if be {
			u16 = append(u16, uint16(b[i])<<8|uint16(b[i+1]))
		} else {
			u16 = append(u16, uint16(b[i+1])<<8|uint16(b[i]))
		}
	}
	return string(utf16ToRunes(u16))
}

func utf16ToRunes(u []uint16) []rune {
	out := make([]rune, 0, len(u))
	for i := 0; i < len(u); i++ {
		r := u[i]
		if r >= 0xD800 && r <= 0xDBFF && i+1 < len(u) {
			lo := u[i+1]
			if lo >= 0xDC00 && lo <= 0xDFFF {
				out = append(out, rune(0x10000+(uint32(r-0xD800)<<10)+uint32(lo-0xDC00)))
				i++
				continue
			}
		}
		out = append(out, rune(r))
	}
	return out
}

// DiscoverFiles resolves import targets from paths (files or directories).
func DiscoverFiles(paths []string, recursive bool, exts []string) ([]string, error) {
	if len(exts) == 0 {
		exts = []string{".txt", ".md"}
	}
	allowed := map[string]bool{}
	for _, e := range exts {
		e = strings.ToLower(e)
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		allowed[e] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if !seen[p] {
				out = append(out, p)
				seen[p] = true
			}
			continue
		}
		walk := func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if path != p && !recursive {
					return filepath.SkipDir
				}
				return nil
			}
			if allowed[strings.ToLower(filepath.Ext(path))] && !seen[path] {
				out = append(out, path)
				seen[path] = true
			}
			return nil
		}
		if err := filepath.WalkDir(p, walk); err != nil {
			return nil, err
		}
	}
	sort.Strings(out)
	return out, nil
}

// Section is a chapter-like region of the book.
type Section struct {
	Title string
	Start int // byte offset
	End   int // byte offset (exclusive)
}

// splitSections finds chapter boundaries; if none found, returns one section.
func splitSections(text string) []Section {
	matches := chapterRE.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return []Section{{Title: "全文", Start: 0, End: len(text)}}
	}
	var secs []Section
	// Keep any front matter before the first chapter heading as its own
	// section; otherwise the prologue is silently dropped.
	if matches[0][0] > 0 && strings.TrimSpace(text[:matches[0][0]]) != "" {
		secs = append(secs, Section{Title: "序幕", Start: 0, End: matches[0][0]})
	}
	for i, m := range matches {
		lineEnd := strings.IndexByte(text[m[0]:], '\n')
		title := strings.TrimSpace(text[m[0]:m[1]])
		if lineEnd > 0 {
			title = strings.TrimSpace(text[m[0] : m[0]+lineEnd])
		}
		if title == "" {
			title = fmt.Sprintf("第%d节", i+1)
		}
		// A section spans from its own heading to the next heading. Using the
		// previous heading as start made adjacent sections overlap and re-send
		// whole chapters to the LLM.
		start := m[0]
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		secs = append(secs, Section{Title: title, Start: start, End: end})
	}
	return secs
}

// EstimateTokens returns a rough token estimate for Chinese text.
func EstimateTokens(s string, factor float64) int {
	if factor <= 0 {
		factor = 1.5
	}
	return int(float64(utf8.RuneCountInString(s)) * factor)
}

// PlanChunks cuts a book into one chunk per chapter. Chapter boundaries are
// the natural unit for a novel: they keep a complete scene together, avoid
// duplicated work from overlap, and DeepSeek can read a whole chapter in one
// request. Books without chapter markers become a single chunk.
func PlanChunks(bookID int64, text string) ([]model.Chunk, error) {
	secs := splitSections(text)
	out := make([]model.Chunk, 0, len(secs))
	for _, sec := range secs {
		body := text[sec.Start:sec.End]
		if strings.TrimSpace(body) == "" {
			continue
		}
		out = append(out, model.Chunk{
			BookID: bookID, Seq: len(out) + 1,
			CharStart: sec.Start, CharEnd: sec.End,
			TokenEst: EstimateTokens(body, 1.5), Chapter: sec.Title,
			Text: body, Status: model.StatusPending,
		})
	}
	return out, nil
}

// DescribeSections prints a short summary for CLI.
func DescribeSections(text string) string {
	secs := splitSections(text)
	if len(secs) == 1 && secs[0].Title == "全文" {
		return "no chapter markers found; whole text as one section"
	}
	return fmt.Sprintf("%d sections, first=%q last=%q", len(secs), secs[0].Title, secs[len(secs)-1].Title)
}
