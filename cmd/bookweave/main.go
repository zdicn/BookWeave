// BookWeave CLI: novel -> facts -> Fengyue game package.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"bookweave/internal/analyzer"
	"bookweave/internal/api"
	"bookweave/internal/chunker"
	"bookweave/internal/llm"
	"bookweave/internal/model"
	"bookweave/internal/naming"
	"bookweave/internal/pipeline"
	"bookweave/internal/renderer"
	"bookweave/internal/scheduler"
	"bookweave/internal/store"
)

const defaultConfig = "config.local.json"
const defaultDB = "data/bookweave.db"

func logf(format string, args ...any) {
	fmt.Printf("[%s] %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

func openStore() *store.Store {
	st, err := openStoreAt(defaultDB)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open store:", err)
		os.Exit(1)
	}
	return st
}

func openStoreAt(path string) (*store.Store, error) {
	return store.Open(path)
}

// appBaseDir returns the directory that holds config.local.json / web/dist / data.
// When the EXE is double-clicked from Explorer, resolve everything next to the EXE.
// Under `go run` the binary lives in a temp build dir, so keep the current workdir.
func appBaseDir() string {
	wd, _ := os.Getwd()
	exe, err := os.Executable()
	if err != nil || wd == "" {
		return wd
	}
	dir := filepath.Dir(exe)
	if dir == wd {
		return wd
	}
	for _, name := range []string{"web/dist", "config.local.json", "data/bookweave.db"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return dir
		}
	}
	return wd
}

func loadLLM() *llm.Client {
	profiles, err := llm.LoadProfilesFromFile(defaultConfig)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load profiles:", err)
		os.Exit(1)
	}
	c := llm.New(profiles, true, func(s string) { fmt.Println(s) })
	return c
}

func requireLLM() *llm.Client {
	c := loadLLM()
	if !c.HasProfiles() {
		fmt.Fprintln(os.Stderr, "no enabled LLM profiles in", defaultConfig)
		os.Exit(1)
	}
	return c
}

func findBook(st *store.Store, query string) *model.Book {
	if query == "" {
		books, err := st.ListBooks()
		if err != nil || len(books) == 0 {
			fmt.Fprintln(os.Stderr, "no books imported; run 'import' first")
			os.Exit(1)
		}
		return &books[0]
	}
	books, _ := st.ListBooks()
	for _, b := range books {
		if b.Title == query || fmt.Sprint(b.ID) == query {
			cp := b
			return &cp
		}
	}
	fmt.Fprintln(os.Stderr, "book not found:", query)
	os.Exit(1)
	return nil
}

func main() {
	// Double-clicked EXE: make relative paths resolve beside the executable.
	if err := os.Chdir(appBaseDir()); err != nil {
		fmt.Fprintln(os.Stderr, "chdir:", err)
		os.Exit(1)
	}
	if len(os.Args) < 2 {
		cmdServe(nil) // 双击 EXE 默认启动网页界面
		return
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	switch cmd {
	case "import":
		cmdImport(args)
	case "plan":
		cmdPlan(args)
	case "analyze":
		cmdAnalyze(args)
	case "digest":
		cmdDigest(args)
	case "brief":
		cmdBrief(args)
	case "prompt":
		cmdPrompt(args)
	case "worldbook":
		cmdWorldBook(args)
	case "landing":
		cmdLanding(args)
	case "package":
		cmdPackage(args)
	case "render":
		cmdRender(args)
	case "run":
		cmdRun(args)
	case "status":
		cmdStatus(args)
	case "test-llm":
		cmdTestLLM(args)
	case "serve":
		cmdServe(args)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintln(os.Stderr, "unknown command:", cmd)
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`BookWeave — 小说 → 风月 AI 对话游戏包

用法:
  bookweave import <文件或目录...> [--recursive]     导入书籍并规划分块
  bookweave plan <书ID或书名> [--tokens N] [--overlap N]  重新规划分块
  bookweave analyze <书ID或书名> [--limit N] [--reanalyze]  逐块提取事实（断点续跑，增量更新摘要）
  bookweave digest <书ID或书名> [--rebuild]           查看/重建滚动剧情摘要
  bookweave brief <书ID或书名>                       从增量摘要生成故事设定卡
  bookweave prompt <书ID或书名>                      生成核心提示词 ppt
  bookweave worldbook <书ID或书名>                   生成世界书词条
  bookweave landing <书ID或书名>                     生成引导页 HTML
  bookweave package <书ID或书名> [--out DIR]         组装风月游戏包 JSON
  bookweave render <书ID或书名> [--out DIR]          渲染 Markdown 档案
  bookweave run <书ID或书名> [--limit N]             一键全流程
  bookweave status [书ID或书名]                      查看进度
  bookweave test-llm                                 测试 BYOK 连接
  bookweave serve [--addr :8080] [--web web/dist] [--no-browser]
                                                   启动 API + SSE 服务（含 Vue 前端）
  bookweave                                        同上，并自动打开浏览器（双击 EXE 用）

默认配置: config.local.json    默认数据库: data/bookweave.db
双击 EXE 时，配置 / 数据库 / 前端产物都从 EXE 所在目录读取。`)
}

// ---------- import ----------

// splitArgs separates -flags from positional args, allowing flags in any position.
func splitArgs(args []string) (flags, positional []string) {
	valueFlags := map[string]bool{"--tokens": true, "--overlap": true, "--factor": true, "--limit": true, "--out": true}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			if valueFlags[a] && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				flags = append(flags, args[i])
			}
		} else {
			positional = append(positional, a)
		}
	}
	return
}

func cmdImport(args []string) {
	flags, paths := splitArgs(args)
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	recursive := fs.Bool("recursive", false, "递归扫描目录")
	tokens := fs.Int("tokens", 6000, "目标 token/块")
	overlap := fs.Int("overlap", 300, "重叠 token")
	factor := fs.Float64("factor", 1.5, "中文 token 系数")
	_ = fs.Parse(flags)
	if len(paths) == 0 {
		fmt.Fprintln(os.Stderr, "import: need at least one file or directory")
		os.Exit(1)
	}
	files, err := chunker.DiscoverFiles(paths, *recursive, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "discover:", err)
		os.Exit(1)
	}
	st := openStore()
	defer st.Close()
	for _, p := range files {
		res, err := chunker.ReadFile(p)
		if err != nil {
			logf("SKIP %s: %v", p, err)
			continue
		}
		book, err := st.GetOrCreateBook(res.Title, res.Path, res.Hash, res.CharCount)
		if err != nil {
			logf("SKIP db %s: %v", p, err)
			continue
		}
		chunks, err := chunker.PlanChunks(book.ID, res.Text, *tokens, *overlap, *factor)
		if err != nil {
			logf("SKIP chunk %s: %v", p, err)
			continue
		}
		if err := st.InsertChunks(chunks); err != nil {
			logf("SKIP insert %s: %v", p, err)
			continue
		}
		_ = st.UpdateBookChunkCount(book.ID, len(chunks))
		logf("IMPORT #%d %s chars=%d chunks=%d (%s)", book.ID, book.Title, res.CharCount, len(chunks), chunker.DescribeSections(res.Text))
	}
}

// ---------- plan ----------

func cmdPlan(args []string) {
	fs := flag.NewFlagSet("plan", flag.ExitOnError)
	tokens := fs.Int("tokens", 6000, "目标 token/块")
	overlap := fs.Int("overlap", 300, "重叠 token")
	factor := fs.Float64("factor", 1.5, "中文 token 系数")
	flags, positional := splitArgs(args)
	_ = fs.Parse(flags)
	query := strings.Join(positional, " ")
	st := openStore()
	defer st.Close()
	book := findBook(st, query)
	res, err := chunker.ReadFile(book.FilePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	chunks, err := chunker.PlanChunks(book.ID, res.Text, *tokens, *overlap, *factor)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := st.InsertChunks(chunks); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = st.UpdateBookChunkCount(book.ID, len(chunks))
	logf("PLAN #%d %s chunks=%d", book.ID, book.Title, len(chunks))
}

// ---------- analyze ----------

func cmdAnalyze(args []string) {
	fs := flag.NewFlagSet("analyze", flag.ExitOnError)
	limit := fs.Int("limit", 0, "最多处理块数（0=全部）")
	reanalyze := fs.Bool("reanalyze", false, "重新分析已完成的块（字段升级后重跑）")
	flags, positional := splitArgs(args)
	_ = fs.Parse(flags)
	query := strings.Join(positional, " ")
	st := openStore()
	defer st.Close()
	book := findBook(st, query)
	c := requireLLM()
	a := &analyzer.Analyzer{LLM: c, Store: st, Log: func(s string) { logf("%s", s) }}
	_ = st.UpdateBookStatus(book.ID, "analyzing")
	book.ChunkCount, _ = countChunks(st, book.ID)
	ctx := context.Background()
	if *reanalyze {
		// Reset done chunks to pending and clear the digest; facts are upserted (idempotent).
		n := 0
		for _, ch := range allChunks(st, book.ID) {
			if ch.Status == model.StatusDone {
				_ = st.MarkChunk(ch.ID, model.StatusPending, "", "")
				n++
				if *limit > 0 && n >= *limit {
					break
				}
			}
		}
		_, _ = st.DB.Exec(`DELETE FROM artifacts WHERE book_id=? AND type='digest'`, book.ID)
		logf("REANALYZE reset %d chunks", n)
	}
	processed := 0
	for {
		if *limit > 0 && processed >= *limit {
			break
		}
		chunks, err := st.GetPendingChunks(book.ID, 1)
		if err != nil || len(chunks) == 0 {
			break
		}
		ch := chunks[0]
		summary, err := a.AnalyzeChunk(ctx, book, ch)
		if err != nil {
			_ = st.BumpChunkRetry(ch.ID)
			_ = st.MarkChunk(ch.ID, model.StatusFailed, "", err.Error())
			logf("CHUNK %d/%d FAILED: %v", ch.Seq, book.ChunkCount, err)
		} else {
			_ = st.MarkChunk(ch.ID, model.StatusDone, summary, "")
			logf("CHUNK %d/%d OK: %s", ch.Seq, book.ChunkCount, summary)
		}
		processed++
	}
	_ = st.UpdateBookStatus(book.ID, "analyzed")
	logf("ANALYZE DONE processed=%d", processed)
}

func countChunks(st *store.Store, bookID int64) (int, error) {
	chunks, err := st.ListChunks(bookID)
	return len(chunks), err
}

func allChunks(st *store.Store, bookID int64) []model.Chunk {
	chunks, _ := st.ListChunks(bookID)
	return chunks
}

// ---------- digest ----------

func cmdDigest(args []string) {
	flags, positional := splitArgs(args)
	fs := flag.NewFlagSet("digest", flag.ExitOnError)
	rebuild := fs.Bool("rebuild", false, "从所有已分析块重建摘要")
	_ = fs.Parse(flags)
	st := openStore()
	defer st.Close()
	book := findBook(st, strings.Join(positional, " "))
	c := requireLLM()
	a := &analyzer.Analyzer{LLM: c, Store: st, Log: func(s string) { logf("%s", s) }}
	if *rebuild {
		if err := a.RebuildDigest(context.Background(), book); err != nil {
			fmt.Fprintln(os.Stderr, "digest rebuild:", err)
			os.Exit(1)
		}
	}
	d := a.Digest(book.ID)
	if d == "" {
		fmt.Fprintln(os.Stderr, "no digest yet; run 'analyze' or 'digest --rebuild'")
		os.Exit(1)
	}
	outdir := filepath.Join("output", naming.SafeDir(book.Title))
	os.MkdirAll(outdir, 0o755)
	path := filepath.Join(outdir, "digest.md")
	os.WriteFile(path, []byte(d), 0o644)
	logf("DIGEST saved %s (%d chars)", path, len([]rune(d)))
	fmt.Println(d)
}

// ---------- brief / prompt / worldbook / landing / package ----------

func cmdBrief(args []string) {
	st := openStore()
	defer st.Close()
	book := findBook(st, strings.Join(args, " "))
	c := requireLLM()
	a := &analyzer.Analyzer{LLM: c, Store: st, Log: func(s string) { logf("%s", s) }}
	if a.Digest(book.ID) == "" {
		logf("no digest found; backfilling from analyzed chunks...")
		if err := a.RebuildDigest(context.Background(), book); err != nil {
			fmt.Fprintln(os.Stderr, "digest backfill:", err)
			os.Exit(1)
		}
	}
	brief, err := a.GenerateBrief(context.Background(), book)
	if err != nil {
		fmt.Fprintln(os.Stderr, "brief:", err)
		os.Exit(1)
	}
	b, _ := json.MarshalIndent(brief, "", "  ")
	fmt.Println(string(b))
}

func cmdPrompt(args []string) {
	st := openStore()
	defer st.Close()
	book := findBook(st, strings.Join(args, " "))
	c := requireLLM()
	a := &analyzer.Analyzer{LLM: c, Store: st, Log: func(s string) { logf("%s", s) }}
	briefArt, err := st.GetArtifact(book.ID, "brief")
	if err != nil {
		fmt.Fprintln(os.Stderr, "run 'brief' first:", err)
		os.Exit(1)
	}
	text, err := a.GeneratePrompt(context.Background(), book, briefArt.Payload)
	if err != nil {
		fmt.Fprintln(os.Stderr, "prompt:", err)
		os.Exit(1)
	}
	outdir := filepath.Join("output", naming.SafeDir(book.Title))
	os.MkdirAll(outdir, 0o755)
	path := filepath.Join(outdir, "prompt.md")
	os.WriteFile(path, []byte(text), 0o644)
	logf("PROMPT saved %s (%d chars)", path, len(text))
}

func cmdWorldBook(args []string) {
	st := openStore()
	defer st.Close()
	book := findBook(st, strings.Join(args, " "))
	c := requireLLM()
	a := &analyzer.Analyzer{LLM: c, Store: st, Log: func(s string) { logf("%s", s) }}
	briefArt, err := st.GetArtifact(book.ID, "brief")
	if err != nil {
		fmt.Fprintln(os.Stderr, "run 'brief' first:", err)
		os.Exit(1)
	}
	entries, err := a.GenerateWorldBook(context.Background(), book, briefArt.Payload)
	if err != nil {
		fmt.Fprintln(os.Stderr, "worldbook:", err)
		os.Exit(1)
	}
	analyzer.SortEntries(entries)
	outdir := filepath.Join("output", naming.SafeDir(book.Title))
	os.MkdirAll(outdir, 0o755)
	path := filepath.Join(outdir, "worldbook.md")
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "词条：%s（类型：%s）\n触发关键词：%s\n世界书内容：%s\n阶段：%s\n关联词条：%s\n\n---\n\n",
			e.Name, e.Type, strings.Join(e.Keywords, "、"), e.Content, e.Phase, e.Related)
	}
	os.WriteFile(path, []byte(b.String()), 0o644)
	logf("WORLDBOOK saved %s (%d entries)", path, len(entries))
}

func cmdLanding(args []string) {
	st := openStore()
	defer st.Close()
	book := findBook(st, strings.Join(args, " "))
	c := requireLLM()
	a := &analyzer.Analyzer{LLM: c, Store: st, Log: func(s string) { logf("%s", s) }}
	briefArt, err := st.GetArtifact(book.ID, "brief")
	if err != nil {
		fmt.Fprintln(os.Stderr, "run 'brief' first:", err)
		os.Exit(1)
	}
	html, err := a.GenerateLandingPage(context.Background(), book, briefArt.Payload)
	if err != nil {
		fmt.Fprintln(os.Stderr, "landing:", err)
		os.Exit(1)
	}
	outdir := filepath.Join("output", naming.SafeDir(book.Title))
	os.MkdirAll(outdir, 0o755)
	path := filepath.Join(outdir, "landing.html")
	os.WriteFile(path, []byte(html), 0o644)
	logf("LANDING saved %s (%d chars)", path, len(html))
}

func cmdPackage(args []string) {
	fs := flag.NewFlagSet("package", flag.ExitOnError)
	out := fs.String("out", "", "输出目录（默认 output/<书名>/package）")
	flags, positional := splitArgs(args)
	_ = fs.Parse(flags)
	st := openStore()
	defer st.Close()
	book := findBook(st, strings.Join(positional, " "))
	outdir := *out
	if outdir == "" {
		outdir = filepath.Join("output", naming.SafeDir(book.Title), "package")
	}
	path, err := pipeline.AssemblePackage(st, book, outdir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "package:", err)
		os.Exit(1)
	}
	logf("PACKAGE saved %s", path)
}

func cmdRender(args []string) {
	fs := flag.NewFlagSet("render", flag.ExitOnError)
	out := fs.String("out", "", "输出目录（默认 output/<书名>）")
	flags, positional := splitArgs(args)
	_ = fs.Parse(flags)
	st := openStore()
	defer st.Close()
	book := findBook(st, strings.Join(positional, " "))
	outdir := *out
	if outdir == "" {
		outdir = filepath.Join("output", naming.SafeDir(book.Title))
	}
	files, err := renderer.Render(st, book, outdir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "render:", err)
		os.Exit(1)
	}
	logf("RENDER saved %d files in %s", len(files), outdir)
}

// ---------- run ----------

func cmdRun(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	limit := fs.Int("limit", 0, "分析阶段最多处理块数（0=全部）")
	out := fs.String("out", "", "输出根目录（默认 output）")
	flags, positional := splitArgs(args)
	_ = fs.Parse(flags)
	st := openStore()
	defer st.Close()
	book := findBook(st, strings.Join(positional, " "))
	c := requireLLM()
	a := &analyzer.Analyzer{LLM: c, Store: st, Log: func(s string) { logf("%s", s) }}
	root := *out
	if root == "" {
		root = "output"
	}
	outdir := filepath.Join(root, naming.SafeDir(book.Title))
	ctx := context.Background()

	// Stage: analyze.
	book.ChunkCount, _ = countChunks(st, book.ID)
	_ = st.UpdateBookStatus(book.ID, "analyzing")
	processed := 0
	for {
		if *limit > 0 && processed >= *limit {
			logf("RUN limit reached (%d); skipping product stages", processed)
			return
		}
		chunks, err := st.GetPendingChunks(book.ID, 1)
		if err != nil || len(chunks) == 0 {
			break
		}
		ch := chunks[0]
		summary, err := a.AnalyzeChunk(ctx, book, ch)
		if err != nil {
			_ = st.BumpChunkRetry(ch.ID)
			_ = st.MarkChunk(ch.ID, model.StatusFailed, "", err.Error())
			logf("CHUNK %d/%d FAILED: %v", ch.Seq, book.ChunkCount, err)
		} else {
			_ = st.MarkChunk(ch.ID, model.StatusDone, summary, "")
			logf("CHUNK %d/%d OK", ch.Seq, book.ChunkCount)
		}
		processed++
	}
	_ = st.UpdateBookStatus(book.ID, "analyzed")

	// Ensure rolling digest exists (backfill for chunks analyzed before digest was introduced).
	if a.Digest(book.ID) == "" {
		if err := a.RebuildDigest(ctx, book); err != nil {
			logf("DIGEST backfill FAILED: %v", err)
		}
	}

	// Stage: render MD.
	files, err := renderer.Render(st, book, outdir)
	if err != nil {
		logf("RENDER FAILED: %v", err)
	} else {
		logf("RENDER %d files", len(files))
	}

	// Stage: brief.
	briefArt, err := st.GetArtifact(book.ID, "brief")
	var brief map[string]any
	if err == nil {
		brief = briefArt.Payload
		logf("BRIEF reuse existing")
	} else {
		brief, err = a.GenerateBrief(ctx, book)
		if err != nil {
			logf("BRIEF FAILED: %v", err)
			return
		}
		logf("BRIEF generated")
	}

	// Stage: prompt.
	if _, err := st.GetArtifact(book.ID, "prompt"); err != nil {
		text, err := a.GeneratePrompt(ctx, book, brief)
		if err != nil {
			logf("PROMPT FAILED: %v", err)
		} else {
			os.MkdirAll(outdir, 0o755)
			os.WriteFile(filepath.Join(outdir, "prompt.md"), []byte(text), 0o644)
			logf("PROMPT saved")
		}
	}
	// Stage: worldbook.
	if _, err := st.GetArtifact(book.ID, "worldbook"); err != nil {
		entries, err := a.GenerateWorldBook(ctx, book, brief)
		if err != nil {
			logf("WORLDBOOK FAILED: %v", err)
		} else {
			analyzer.SortEntries(entries)
			var b strings.Builder
			for _, e := range entries {
				fmt.Fprintf(&b, "词条：%s（类型：%s）\n触发关键词：%s\n世界书内容：%s\n阶段：%s\n关联词条：%s\n\n---\n\n",
					e.Name, e.Type, strings.Join(e.Keywords, "、"), e.Content, e.Phase, e.Related)
			}
			os.MkdirAll(outdir, 0o755)
			os.WriteFile(filepath.Join(outdir, "worldbook.md"), []byte(b.String()), 0o644)
			logf("WORLDBOOK saved %d entries", len(entries))
		}
	}
	// Stage: landing.
	if _, err := st.GetArtifact(book.ID, "landing"); err != nil {
		html, err := a.GenerateLandingPage(ctx, book, brief)
		if err != nil {
			logf("LANDING FAILED: %v", err)
		} else {
			os.MkdirAll(outdir, 0o755)
			os.WriteFile(filepath.Join(outdir, "landing.html"), []byte(html), 0o644)
			logf("LANDING saved")
		}
	}
	// Stage: package.
	path, err := pipeline.AssemblePackage(st, book, filepath.Join(outdir, "package"))
	if err != nil {
		logf("PACKAGE FAILED: %v", err)
	} else {
		logf("PACKAGE saved %s", path)
	}
	_ = st.UpdateBookStatus(book.ID, "done")
	logf("RUN COMPLETE")
}

// ---------- status / test ----------

func cmdStatus(args []string) {
	st := openStore()
	defer st.Close()
	books, err := st.ListBooks()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(args) > 0 {
		book := findBook(st, strings.Join(args, " "))
		counts, _ := st.StatusCounts(book.ID)
		facts, _ := st.CountFacts(book.ID)
		keys := make([]string, 0, len(counts))
		for k := range counts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Printf("Book #%d %s: status=%s chunks=%d\n", book.ID, book.Title, book.Status, book.ChunkCount)
		for _, k := range keys {
			fmt.Printf("  chunks.%s = %d\n", k, counts[k])
		}
		for _, k := range model.AllKinds {
			fmt.Printf("  facts.%s = %d\n", k, facts[k])
		}
		types := []string{"brief", "prompt", "worldbook", "landing", "package"}
		for _, t := range types {
			if _, err := st.GetArtifact(book.ID, t); err == nil {
				fmt.Printf("  artifact.%s = ready\n", t)
			}
		}
		return
	}
	for _, b := range books {
		counts, _ := st.StatusCounts(b.ID)
		facts, _ := st.CountFacts(b.ID)
		total := 0
		for _, n := range counts {
			total += n
		}
		done := counts[model.StatusDone]
		pct := 0.0
		if total > 0 {
			pct = float64(done) / float64(total) * 100
		}
		fmt.Printf("#%d  %-30s status=%-10s chunks=%d done=%d (%.1f%%) facts=%d\n",
			b.ID, b.Title, b.Status, total, done, pct, sumMap(facts))
	}
}

func sumMap(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

func cmdTestLLM(args []string) {
	c := loadLLM()
	fmt.Println("profiles:", strings.Join(c.ProfileNames(), ", "))
	r, err := c.Test(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAILED:", err)
		os.Exit(1)
	}
	fmt.Printf("OK profile=%s model=%s content=%q tokens=%d\n", r.ProfileName, r.Model, r.Content, r.Usage.TotalTokens)
}


// ---------- serve ----------

// browserURL turns a listen address into something a browser can open.
func browserURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return strings.TrimPrefix(addr, ":")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + port
}

// openBrowser launches the system browser without blocking the server.
func openBrowser(rawurl string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawurl)
	case "darwin":
		cmd = exec.Command("open", rawurl)
	default:
		cmd = exec.Command("xdg-open", rawurl)
	}
	return cmd.Start()
}

func cmdServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", ":8080", "监听地址")
	db := fs.String("db", defaultDB, "数据库路径")
	web := fs.String("web", "web/dist", "Vue 构建产物目录")
	out := fs.String("out", "output", "产物输出根目录")
	noBrowser := fs.Bool("no-browser", false, "不自动打开浏览器")
	_ = fs.Parse(args)

	st, err := openStoreAt(*db)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open store:", err)
		os.Exit(1)
	}
	defer st.Close()
	sched := scheduler.New(st, *out)
	sched.Start()
	srv := api.New(st, sched, *web)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "serve listen:", err)
		os.Exit(1)
	}
	url := "http://" + browserURL(*addr)
	logf("SERVE listening on %s (web=%s, out=%s)", url, *web, *out)
	if !*noBrowser {
		go func() {
			// Give Serve a moment to accept connections before launching the browser.
			time.Sleep(200 * time.Millisecond)
			if err := openBrowser(url); err != nil {
				logf("BROWSER open failed: %v — 请手动打开 %s", err, url)
			}
		}()
	}
	server := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	if err := server.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "serve:", err)
		os.Exit(1)
	}
}
