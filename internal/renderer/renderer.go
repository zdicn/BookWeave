// Package renderer renders the fact store into human-readable Markdown.
package renderer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"bookweave/internal/model"
	"bookweave/internal/naming"
	"bookweave/internal/store"
)

// Render writes all Markdown files for a book.
func Render(st *store.Store, book *model.Book, outdir string) ([]string, error) {
	if err := os.MkdirAll(outdir, 0o755); err != nil {
		return nil, err
	}
	facts, err := st.ListFacts(book.ID, "")
	if err != nil {
		return nil, err
	}
	byKind := map[string][]model.Fact{}
	for _, f := range facts {
		if f.Status == model.StatusSuperseded {
			continue
		}
		byKind[f.Kind] = append(byKind[f.Kind], f)
	}
	var written []string
	specs := []struct {
		file  string
		kind  string
		title string
	}{
		{"01-人物.md", model.KindCharacter, "人物档案"},
		{"02-关系.md", model.KindRelation, "关系清单"},
		{"03-事件.md", model.KindEvent, "事件时间线"},
		{"04-设定.md", model.KindSetting, "世界观设定"},
		{"05-特殊设定.md", model.KindSpecial, "特殊设定"},
	}
	for _, sp := range specs {
		list := byKind[sp.kind]
		sort.SliceStable(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		var b strings.Builder
		fmt.Fprintf(&b, "# %s · %s\n\n", naming.WorkTitle(book.Title), sp.title)
		fmt.Fprintf(&b, "> 条目数：%d\n\n", len(list))
		if len(list) == 0 {
			b.WriteString("（暂无）\n")
		}
		for _, f := range list {
			fmt.Fprintf(&b, "## %s\n\n", f.CanonicalKey)
			if len(f.Aliases) > 0 {
				fmt.Fprintf(&b, "**别名**：%s\n\n", strings.Join(f.Aliases, "、"))
			}
			keys := make([]string, 0, len(f.Payload))
			for k := range f.Payload {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(&b, "- **%s**：%s\n", k, inlineValue(f.Payload[k]))
			}
			if len(f.Evidence) > 0 {
				b.WriteString("\n**出处**：\n")
				for _, e := range f.Evidence {
					fmt.Fprintf(&b, "- 第 %d 块（%s）：%s\n", e.ChunkID, e.Chapter, e.Quote)
				}
			}
			if f.Status == model.StatusConflict {
				b.WriteString("\n> ⚠️ 存在冲突，待确认\n")
			}
			b.WriteString("\n")
		}
		path := filepath.Join(outdir, sp.file)
		if err := atomicWrite(path, b.String()); err != nil {
			return nil, err
		}
		written = append(written, path)
	}
	// Overview.
	counts, _ := st.CountFacts(book.ID)
	var ov strings.Builder
	fmt.Fprintf(&ov, "# %s · 总览\n\n", naming.WorkTitle(book.Title))
	fmt.Fprintf(&ov, "- 事实总数：%d\n", len(facts))
	for _, k := range model.AllKinds {
		fmt.Fprintf(&ov, "- %s：%d\n", k, counts[k])
	}
	p := filepath.Join(outdir, "00-总览.md")
	if err := atomicWrite(p, ov.String()); err != nil {
		return nil, err
	}
	written = append(written, p)
	return written, nil
}

func inlineValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		parts := make([]string, 0, len(x))
		for _, e := range x {
			parts = append(parts, fmt.Sprint(e))
		}
		return strings.Join(parts, "、")
	case map[string]any:
		parts := make([]string, 0, len(x))
		for k, e := range x {
			parts = append(parts, fmt.Sprintf("%s=%v", k, e))
		}
		sort.Strings(parts)
		return strings.Join(parts, "；")
	default:
		return fmt.Sprint(v)
	}
}

func atomicWrite(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
