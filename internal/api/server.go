// Package api exposes BookWeave over HTTP with SSE progress.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bookweave/internal/chunker"
	"bookweave/internal/llm"
	"bookweave/internal/model"
	"bookweave/internal/naming"
	"bookweave/internal/pipeline"
	"bookweave/internal/scheduler"
	"bookweave/internal/store"
)

// Server serves the REST API and the built Vue frontend.
type Server struct {
	Store  *store.Store
	Sched  *scheduler.Scheduler
	WebDir string
	pickMu sync.Mutex
}

func New(st *store.Store, sched *scheduler.Scheduler, webDir string) *Server {
	return &Server{Store: st, Sched: sched, WebDir: webDir}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/books", s.listBooks)
	mux.HandleFunc("POST /api/books/import", s.importBooks)
	mux.HandleFunc("POST /api/books/preview", s.previewImport)
	mux.HandleFunc("POST /api/pick", s.pickPaths)
	mux.HandleFunc("POST /api/pick/upload", s.uploadPick)
	mux.HandleFunc("GET /api/books/{id}", s.getBook)
	mux.HandleFunc("GET /api/books/{id}/chunks", s.listChunks)
	mux.HandleFunc("POST /api/books/{id}/reset-chunks", s.resetChunks)
	mux.HandleFunc("GET /api/books/{id}/facts", s.listFacts)
	mux.HandleFunc("GET /api/books/{id}/artifacts", s.listArtifacts)
	mux.HandleFunc("GET /api/books/{id}/artifacts/{type}", s.getArtifact)
	mux.HandleFunc("PUT /api/books/{id}/artifacts/{type}", s.putArtifact)
	mux.HandleFunc("GET /api/books/{id}/digest", s.getDigest)
	mux.HandleFunc("GET /api/books/{id}/package", s.getPackage)
	mux.HandleFunc("GET /api/books/{id}/packages", s.listPackages)
	mux.HandleFunc("POST /api/books/{id}/package/rebuild", s.rebuildPackage)
	mux.HandleFunc("POST /api/books/{id}/package/reveal", s.revealPackage)
	mux.HandleFunc("POST /api/books/{id}/regenerate-products", s.regenerateProducts)
	mux.HandleFunc("GET /api/jobs", s.listJobs)
	mux.HandleFunc("POST /api/jobs", s.submitJob)
	mux.HandleFunc("POST /api/jobs/clean", s.cleanJobs)
	mux.HandleFunc("GET /api/jobs/{id}", s.getJob)
	mux.HandleFunc("GET /api/jobs/{id}/events", s.jobEvents)
	mux.HandleFunc("POST /api/jobs/{id}/pause", s.pauseJob)
	mux.HandleFunc("POST /api/jobs/{id}/resume", s.resumeJob)
	mux.HandleFunc("POST /api/jobs/{id}/cancel", s.cancelJob)
	mux.HandleFunc("POST /api/jobs/{id}/retry", s.retryJob)
	mux.HandleFunc("GET /api/events", s.sse)
	mux.HandleFunc("GET /api/profiles", s.listProfiles)
	mux.HandleFunc("POST /api/profiles", s.addProfile)
	mux.HandleFunc("PUT /api/profiles/{id}", s.updateProfile)
	mux.HandleFunc("DELETE /api/profiles/{id}", s.deleteProfile)
	mux.HandleFunc("POST /api/profiles/models", s.fetchProfileModels)
	mux.HandleFunc("POST /api/profiles/test", s.testProfile)
	mux.HandleFunc("GET /api/settings", s.getSettings)
	mux.HandleFunc("PUT /api/settings", s.putSettings)
	mux.HandleFunc("POST /api/llm/test", s.testLLM)

	mux.HandleFunc("/", s.static)
	return withCORS(mux)
}

func withCORS(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,DELETE,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func pathID(r *http.Request, name string) (int64, error) {
	s := r.PathValue(name)
	if s == "" {
		return 0, fmt.Errorf("缺少参数 %s", name)
	}
	return strconv.ParseInt(s, 10, 64)
}

func decodeJSON(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	return json.Unmarshal(body, dst)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "time": time.Now().Format(time.RFC3339)})
}

// ---------- books ----------

type bookView struct {
	model.Book
	Chunks    map[string]int `json:"chunks"`
	Facts     map[string]int `json:"facts"`
	Artifacts []string       `json:"artifacts"`
}

func (s *Server) bookView(b model.Book) bookView {
	counts, _ := s.Store.StatusCounts(b.ID)
	facts, _ := s.Store.CountFacts(b.ID)
	var arts []string
	for _, t := range []string{"digest", "brief", "prompt", "worldbook", "landing", "package"} {
		if _, err := s.Store.GetArtifact(b.ID, t); err == nil {
			arts = append(arts, t)
		}
	}
	return bookView{Book: b, Chunks: counts, Facts: facts, Artifacts: arts}
}

func (s *Server) listBooks(w http.ResponseWriter, r *http.Request) {
	books, err := s.Store.ListBooks()
	if err != nil {
		fail(w, 500, err)
		return
	}
	out := make([]bookView, 0, len(books))
	for _, b := range books {
		out = append(out, s.bookView(b))
	}
	writeJSON(w, 200, out)
}

type importRequest struct {
	Paths     []string `json:"paths"`
	Recursive bool     `json:"recursive"`
	Tokens    int      `json:"tokens"`
	Overlap   int      `json:"overlap"`
	Factor    float64  `json:"factor"`
}

func (s *Server) importBooks(w http.ResponseWriter, r *http.Request) {
	var req importRequest
	if err := decodeJSON(r, &req); err != nil {
		fail(w, 400, err)
		return
	}
	if len(req.Paths) == 0 {
		fail(w, 400, fmt.Errorf("请提供文件路径"))
		return
	}
	if req.Tokens <= 0 {
		req.Tokens = 6000
	}
	if req.Overlap <= 0 {
		req.Overlap = 300
	}
	if req.Factor <= 0 {
		req.Factor = 1.5
	}
	files, err := chunker.DiscoverFiles(req.Paths, req.Recursive, nil)
	if err != nil {
		fail(w, 400, err)
		return
	}
	type imported struct {
		BookID int64  `json:"book_id"`
		Title  string `json:"title"`
		Chunks int    `json:"chunks"`
		Chars  int    `json:"chars"`
	}
	out := []imported{}
	skipped := []map[string]string{}
	for _, p := range files {
		res, err := chunker.ReadFile(p)
		if err != nil {
			skipped = append(skipped, map[string]string{"path": p, "error": err.Error()})
			continue
		}
		book, err := s.Store.GetOrCreateBook(res.Title, res.Path, res.Hash, res.CharCount)
		if err != nil {
			skipped = append(skipped, map[string]string{"path": p, "error": err.Error()})
			continue
		}
		chunks, err := chunker.PlanChunks(book.ID, res.Text, req.Tokens, req.Overlap, req.Factor)
		if err != nil {
			skipped = append(skipped, map[string]string{"path": p, "error": err.Error()})
			continue
		}
		if err := s.Store.InsertChunks(chunks); err != nil {
			skipped = append(skipped, map[string]string{"path": p, "error": err.Error()})
			continue
		}
		_ = s.Store.UpdateBookChunkCount(book.ID, len(chunks))
		out = append(out, imported{BookID: book.ID, Title: book.Title, Chunks: len(chunks), Chars: res.CharCount})
	}
	writeJSON(w, 200, map[string]any{"imported": out, "skipped": skipped})
}

// previewImport lists the files that would be imported, without changing the DB.
func (s *Server) previewImport(w http.ResponseWriter, r *http.Request) {
	var req importRequest
	if err := decodeJSON(r, &req); err != nil {
		fail(w, 400, err)
		return
	}
	if len(req.Paths) == 0 {
		fail(w, 400, fmt.Errorf("请提供文件路径"))
		return
	}
	files, err := chunker.DiscoverFiles(req.Paths, req.Recursive, nil)
	if err != nil {
		fail(w, 400, err)
		return
	}
	if files == nil {
		files = []string{}
	}
	writeJSON(w, 200, map[string]any{"files": files, "count": len(files)})
}

const pickFilesScript = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$d = New-Object System.Windows.Forms.OpenFileDialog
$d.Title = '选择小说文件（可多选）'
$d.Multiselect = $true
$d.Filter = '小说文本 (*.txt;*.md)|*.txt;*.md|所有文件 (*.*)|*.*'
$result = $d.ShowDialog()
if ($result -ne [System.Windows.Forms.DialogResult]::OK) { exit 0 }
foreach ($f in $d.FileNames) { [Console]::Out.WriteLine($f) }
`

const pickFolderScript = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$d = New-Object System.Windows.Forms.FolderBrowserDialog
$d.Description = '选择小说目录（只选这一层，勾选递归可包含子目录）'
$d.RootFolder = [System.Environment+SpecialFolder]::MyComputer
$d.ShowNewFolderButton = $true
$result = $d.ShowDialog()
if ($result -ne [System.Windows.Forms.DialogResult]::OK) { exit 0 }
[Console]::Out.WriteLine($d.SelectedPath)
`

func runNativePicker(ctx context.Context, script string) ([]string, error) {
	if runtime.GOOS != "windows" {
		return nil, fmt.Errorf("原生文件选择器仅支持 Windows")
	}
	exe, err := exec.LookPath("powershell.exe")
	if err != nil {
		return nil, fmt.Errorf("找不到 powershell.exe：%v", err)
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, exe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-STA", "-Command", "-")
	cmd.Stdin = strings.NewReader(script)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if cctx.Err() != nil {
			return nil, fmt.Errorf("选择窗口超时，请重试")
		}
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return nil, fmt.Errorf("无法打开文件选择窗口：%s", detail)
	}
	out := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(stdout.String(), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out, nil
}

// uploadPick receives files chosen by the browser's native file/folder picker
// and saves them under data/uploads, returning absolute paths for the normal
// import pipeline. This avoids server-side dialogs, which cannot display when
// the server runs as a background service without an interactive desktop.
func (s *Server) uploadPick(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		fail(w, 400, fmt.Errorf("文件数据解析失败：%v", err))
		return
	}
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		fail(w, 400, fmt.Errorf("没有收到文件"))
		return
	}
	dir := filepath.Join("data", "uploads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(w, 500, err)
		return
	}
	paths := []string{}
	seen := map[string]bool{}
	for _, fh := range files {
		name := filepath.Base(fh.Filename)
		if name == "." || name == "/" || name == "" {
			continue
		}
		dst := filepath.Join(dir, name)
		for i := 2; seen[dst]; i++ {
			dst = filepath.Join(dir, fmt.Sprintf("%d_%s", i, name))
		}
		seen[dst] = true
		src, err := fh.Open()
		if err != nil {
			fail(w, 500, err)
			return
		}
		out, err := os.Create(dst)
		if err != nil {
			src.Close()
			fail(w, 500, err)
			return
		}
		_, copyErr := io.Copy(out, src)
		src.Close()
		out.Close()
		if copyErr != nil {
			fail(w, 500, copyErr)
			return
		}
		abs, err := filepath.Abs(dst)
		if err != nil {
			abs = dst
		}
		paths = append(paths, abs)
	}
	writeJSON(w, 200, map[string]any{"paths": paths, "canceled": false})
}

// pickPaths opens a native Windows file/folder dialog on the machine running
// the server and returns the chosen absolute paths.
func (s *Server) pickPaths(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind string `json:"kind"`
	}
	if err := decodeJSON(r, &req); err != nil {
		fail(w, 400, err)
		return
	}
	script := pickFilesScript
	if req.Kind == "folder" {
		script = pickFolderScript
	} else if req.Kind != "files" {
		fail(w, 400, fmt.Errorf("kind 只能是 files 或 folder"))
		return
	}
	// One dialog at a time; otherwise multiple clicks stack up on the desktop.
	s.pickMu.Lock()
	defer s.pickMu.Unlock()
	paths, err := runNativePicker(r.Context(), script)
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"paths": paths, "canceled": len(paths) == 0})
}

func (s *Server) getBook(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	b, err := s.Store.GetBook(id)
	if err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, s.bookView(*b))
}

func (s *Server) listChunks(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	chunks, err := s.Store.ListChunks(id)
	if err != nil {
		fail(w, 500, err)
		return
	}
	// Do not ship full chunk text to the UI by default.
	type chunkView struct {
		ID       int64  `json:"id"`
		Seq      int    `json:"seq"`
		Chapter  string `json:"chapter"`
		Status   string `json:"status"`
		TokenEst int    `json:"token_est"`
		Retries  int    `json:"retries"`
		Summary  string `json:"summary"`
		Error    string `json:"error"`
	}
	out := make([]chunkView, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, chunkView{c.ID, c.Seq, c.Chapter, c.Status, c.TokenEst, c.Retries, c.Summary, c.Error})
	}
	writeJSON(w, 200, out)
}

func (s *Server) resetChunks(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	n, err := s.Store.ResetChunks(id)
	if err != nil {
		fail(w, 500, err)
		return
	}
	_ = s.Store.UpdateBookStatus(id, "pending")
	writeJSON(w, 200, map[string]any{"reset": n})
}

func (s *Server) listFacts(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	kind := r.URL.Query().Get("kind")
	facts, err := s.Store.ListFacts(id, kind)
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, facts)
}

func (s *Server) listArtifacts(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	types := []string{"digest", "brief", "prompt", "worldbook", "landing", "package"}
	out := map[string]any{}
	for _, t := range types {
		if a, err := s.Store.GetArtifact(id, t); err == nil {
			out[t] = map[string]any{"title": a.Title, "updated_at": a.UpdatedAt, "status": a.Status}
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) getArtifact(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	typ := r.PathValue("type")
	a, err := s.Store.GetArtifact(id, typ)
	if err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, a)
}

func (s *Server) putArtifact(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	typ := r.PathValue("type")
	a, err := s.Store.GetArtifact(id, typ)
	if err != nil {
		fail(w, 404, err)
		return
	}
	var patch struct {
		PayloadText *string        `json:"payload_text"`
		Payload     map[string]any `json:"payload"`
	}
	if err := decodeJSON(r, &patch); err != nil {
		fail(w, 400, err)
		return
	}
	if patch.PayloadText != nil {
		a.PayloadText = *patch.PayloadText
	}
	if patch.Payload != nil {
		a.Payload = patch.Payload
	}
	if _, err := s.Store.UpsertArtifact(*a); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) getDigest(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	a, err := s.Store.GetArtifact(id, "digest")
	if err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]string{"text": a.PayloadText})
}

func (s *Server) packageDir(b *model.Book) string {
	return filepath.Join(s.Sched.OutDir, naming.SafeDir(b.Title), "package")
}

func (s *Server) getPackage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	b, err := s.Store.GetBook(id)
	if err != nil {
		fail(w, 404, err)
		return
	}
	dir := s.packageDir(b)
	// Download a specific version when ?name= is given.
	if name := strings.TrimSpace(r.URL.Query().Get("name")); name != "" {
		if strings.ContainsAny(name, "/\\") || filepath.Base(name) != name {
			fail(w, 400, fmt.Errorf("游戏包名无效"))
			return
		}
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err != nil || info.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".json") {
			fail(w, 404, fmt.Errorf("未找到游戏包文件"))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", urlPath(name)))
		http.ServeFile(w, r, path)
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		fail(w, 404, fmt.Errorf("游戏包尚未生成"))
		return
	}
	// Newest JSON file.
	var newest os.FileInfo
	var path string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		info, _ := e.Info()
		if newest == nil || info.ModTime().After(newest.ModTime()) {
			newest, path = info, filepath.Join(dir, e.Name())
		}
	}
	if path == "" {
		fail(w, 404, fmt.Errorf("游戏包尚未生成"))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", urlPath(filepath.Base(path))))
	http.ServeFile(w, r, path)
}

// listPackages shows where JSON files live and which versions exist.
func (s *Server) listPackages(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	b, err := s.Store.GetBook(id)
	if err != nil {
		fail(w, 404, err)
		return
	}
	dir := s.packageDir(b)
	type item struct {
		Name     string `json:"name"`
		Size     int64  `json:"size"`
		Modified string `json:"modified"`
		Latest   bool   `json:"is_latest"`
	}
	items := []item{}
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			items = append(items, item{Name: e.Name(), Size: info.Size(), Modified: info.ModTime().Format(time.RFC3339)})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Modified > items[j].Modified })
	if len(items) > 0 {
		items[0].Latest = true
	}
	writeJSON(w, 200, map[string]any{"dir": dir, "packages": items})
}

// rebuildPackage re-assembles JSON from current artifacts without calling the LLM.
func (s *Server) rebuildPackage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	b, err := s.Store.GetBook(id)
	if err != nil {
		fail(w, 404, err)
		return
	}
	path, err := pipeline.AssemblePackage(s.Store, b, s.packageDir(b))
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": path})
}

// revealPackage opens the package folder in the OS file manager.
func (s *Server) revealPackage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	b, err := s.Store.GetBook(id)
	if err != nil {
		fail(w, 404, err)
		return
	}
	dir := s.packageDir(b)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		fail(w, 404, fmt.Errorf("未找到游戏包目录"))
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	if err := cmd.Start(); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "dir": dir})
}

// regenerateProducts rebuilds prompt/worldbook/landing/post_tx/package from the
// current (possibly edited) brief, without re-analyzing the novel.
func (s *Server) regenerateProducts(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	if _, err := s.Store.GetBook(id); err != nil {
		fail(w, 404, err)
		return
	}
	briefArt, err := s.Store.GetArtifact(id, "brief")
	if err != nil || briefArt.Payload == nil {
		fail(w, 400, fmt.Errorf("设定卡不存在，请先生成设定卡"))
		return
	}
	// Regeneration goes through the normal job queue: progress is visible,
	// failures are recorded, and the same stage logic is used everywhere.
	settings := map[string]any{
		"stages": []string{"prompt", "worldbook", "landing", "posttx", "package"},
		"force":  true,
	}
	if v, ok := briefArt.Payload["selected_direction"].(string); ok {
		settings["selected_direction"] = strings.TrimSpace(v)
	}
	if v, ok := briefArt.Payload["selected_role"].(string); ok {
		settings["selected_role"] = strings.TrimSpace(v)
	}
	for _, key := range []string{"memory_module", "encyclopedia_module"} {
		if v, ok := briefArt.Payload[key]; ok {
			settings[key] = v
		}
	}
	job, err := s.Sched.Submit(scheduler.SubmitRequest{
		Type:     "products",
		Mode:     "guided",
		BookIDs:  []int64{id},
		Settings: settings,
	})
	if err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 201, job)
}

// ---------- jobs ----------

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	jobs, err := s.Sched.ListJobs(limit)
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, jobs)
}

func (s *Server) cleanJobs(w http.ResponseWriter, r *http.Request) {
	n, err := s.Sched.CleanFinishedJobs()
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"removed": n})
}

func (s *Server) submitJob(w http.ResponseWriter, r *http.Request) {
	var req scheduler.SubmitRequest
	if err := decodeJSON(r, &req); err != nil {
		fail(w, 400, err)
		return
	}
	job, err := s.Sched.Submit(req)
	if err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 201, job)
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	job, err := s.Sched.GetJob(id)
	if err != nil {
		fail(w, 404, err)
		return
	}
	events, _ := s.Store.ListEvents(id, 0, 200)
	books, _ := s.Sched.BookProgresses(id)
	writeJSON(w, 200, map[string]any{"job": job, "books": books, "events": events})
}

func (s *Server) retryJob(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	var req scheduler.RetryRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			fail(w, 400, err)
			return
		}
	}
	next, err := s.Sched.Retry(id, req)
	if err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 201, next)
}

func (s *Server) jobEvents(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 200
	}
	events, err := s.Store.ListEvents(id, after, limit)
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, events)
}

func (s *Server) control(w http.ResponseWriter, r *http.Request, fn func(int64) error) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	if err := fn(id); err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) pauseJob(w http.ResponseWriter, r *http.Request)  { s.control(w, r, s.Sched.Pause) }
func (s *Server) resumeJob(w http.ResponseWriter, r *http.Request) { s.control(w, r, s.Sched.Resume) }
func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) { s.control(w, r, s.Sched.Cancel) }

func (s *Server) sse(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, 500, fmt.Errorf("当前环境不支持流式输出"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ch, unsub := s.Sched.Subscribe()
	defer unsub()
	keep := time.NewTicker(20 * time.Second)
	defer keep.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keep.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "event: progress\ndata: %s\n\n", b)
			flusher.Flush()
		}
	}
}

// ---------- profiles / settings ----------

func maskedKey(k string) string {
	if len(k) <= 8 {
		return "****"
	}
	return k[:4] + "****" + k[len(k)-4:]
}

func profileView(p model.LLMProfile) model.LLMProfile {
	p.APIKey = maskedKey(p.APIKey)
	return p
}

func (s *Server) listProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.Store.ListProfiles()
	if err != nil {
		fail(w, 500, err)
		return
	}
	out := make([]model.LLMProfile, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, profileView(p))
	}
	// Include local config profiles when DB has none, so the UI is not empty.
	if len(out) == 0 {
		if local, err := llm.LoadProfilesFromFile("config.local.json"); err == nil {
			for i, p := range local {
				p.ID = int64(-i - 1)
				out = append(out, profileView(p))
			}
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) addProfile(w http.ResponseWriter, r *http.Request) {
	var p model.LLMProfile
	if err := decodeJSON(r, &p); err != nil {
		fail(w, 400, err)
		return
	}
	if p.APIKey == "" || p.BaseURL == "" {
		fail(w, 400, fmt.Errorf("请填写接口地址和密钥"))
		return
	}
	if p.Model == "" {
		p.Model = "deepseek-chat"
	}
	if p.RetryCount <= 0 {
		p.RetryCount = 3
	}
	if p.Params == nil {
		p.Params = map[string]any{"temperature": 0.3, "max_tokens": 131072}
	}
	id, err := s.Store.AddProfile(p)
	if err != nil {
		fail(w, 500, err)
		return
	}
	p.ID = id
	writeJSON(w, 201, profileView(p))
}

func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	all, err := s.Store.ListProfiles()
	if err != nil {
		fail(w, 500, err)
		return
	}
	var found *model.LLMProfile
	for i := range all {
		if all[i].ID == id {
			found = &all[i]
			break
		}
	}
	if found == nil {
		fail(w, 404, fmt.Errorf("配置不存在"))
		return
	}
	var patch model.LLMProfile
	if err := decodeJSON(r, &patch); err != nil {
		fail(w, 400, err)
		return
	}
	if patch.Name != "" {
		found.Name = patch.Name
	}
	if patch.BaseURL != "" {
		found.BaseURL = patch.BaseURL
	}
	if patch.APIKey != "" && !strings.Contains(patch.APIKey, "****") {
		found.APIKey = patch.APIKey
	}
	if patch.Model != "" {
		found.Model = patch.Model
	}
	if patch.Params != nil {
		found.Params = patch.Params
	}
	found.Priority = patch.Priority
	found.Enabled = patch.Enabled
	if patch.RetryCount > 0 {
		found.RetryCount = patch.RetryCount
	}
	if err := s.Store.UpdateProfile(*found); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, profileView(*found))
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.Store.DeleteProfile(id); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// fetchProfileModels auto-discovers chat models for the BYOK form.
// When api_key is omitted (e.g. while editing), the stored key for id is used.
func (s *Server) fetchProfileModels(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID      int64  `json:"id"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	if err := decodeJSON(r, &req); err != nil {
		fail(w, 400, err)
		return
	}
	base := strings.TrimSpace(req.BaseURL)
	key := strings.TrimSpace(req.APIKey)
	if req.ID > 0 {
		all, err := s.Store.ListProfiles()
		if err != nil {
			fail(w, 500, err)
			return
		}
		for _, p := range all {
			if p.ID != req.ID {
				continue
			}
			if base == "" {
				base = p.BaseURL
			}
			if key == "" || strings.Contains(key, "****") {
				key = p.APIKey
			}
			break
		}
	}
	if base == "" || key == "" {
		fail(w, 400, fmt.Errorf("请填写接口地址和密钥"))
		return
	}
	models, err := llm.FetchModels(r.Context(), base, key)
	if err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"models": models, "default": models[0]})
}

func (s *Server) testProfile(w http.ResponseWriter, r *http.Request) {
	var p model.LLMProfile
	if err := decodeJSON(r, &p); err != nil {
		fail(w, 400, err)
		return
	}
	// Editing a saved profile usually leaves the masked key blank; reuse the
	// stored key so "测试连接" works without retyping it.
	if p.ID > 0 {
		all, err := s.Store.ListProfiles()
		if err != nil {
			fail(w, 500, err)
			return
		}
		for _, saved := range all {
			if saved.ID != p.ID {
				continue
			}
			if p.BaseURL == "" {
				p.BaseURL = saved.BaseURL
			}
			if p.APIKey == "" || strings.Contains(p.APIKey, "****") {
				p.APIKey = saved.APIKey
			}
			if p.Model == "" {
				p.Model = saved.Model
			}
			break
		}
	}
	if p.APIKey == "" || p.BaseURL == "" {
		fail(w, 400, fmt.Errorf("请填写接口地址和密钥"))
		return
	}
	c := llm.New([]model.LLMProfile{p}, false, nil)
	res, err := c.Test(r.Context())
	if err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "model": res.Model, "content": res.Content, "tokens": res.Usage.TotalTokens})
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	keys := []string{"chunk_tokens", "chunk_overlap", "token_factor", "out_dir"}
	out := map[string]any{}
	for _, k := range keys {
		out[k] = s.Store.GetSetting(k, nil)
	}
	writeJSON(w, 200, out)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if err := decodeJSON(r, &patch); err != nil {
		fail(w, 400, err)
		return
	}
	for k, v := range patch {
		if err := s.Store.SetSetting(k, v); err != nil {
			fail(w, 500, err)
			return
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) testLLM(w http.ResponseWriter, r *http.Request) {
	c := llm.New(s.Sched.ProfilesFor(nil), false, nil)
	res, err := c.Test(r.Context())
	if err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "model": res.Model, "content": res.Content, "tokens": res.Usage.TotalTokens})
}

// ---------- static frontend ----------

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}
	dir := s.WebDir
	if dir == "" {
		dir = "web/dist"
	}
	path := filepath.Join(dir, filepath.Clean(strings.TrimPrefix(r.URL.Path, "/")))
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		http.ServeFile(w, r, path)
		return
	}
	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err != nil {
		writeJSON(w, 200, map[string]string{"message": "BookWeave API is running. Vue frontend not built yet."})
		return
	}
	http.ServeFile(w, r, index)
}


func urlPath(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, " ", "%20"), "#", "%23")
}
