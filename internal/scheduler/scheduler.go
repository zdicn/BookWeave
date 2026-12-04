// Package scheduler queues and runs generation jobs with progress events.
package scheduler

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bookweave/internal/analyzer"
	"bookweave/internal/llm"
	"bookweave/internal/model"
	"bookweave/internal/naming"
	"bookweave/internal/pipeline"
	"bookweave/internal/renderer"
	"bookweave/internal/store"
)

// SubmitRequest describes a new job.
// Mode is "auto" (unattended batch) or "guided" (human-in-the-loop steps).
// Settings.stages optionally limits product stages: render, brief, prompt,
// worldbook, landing, posttx, package.
type SubmitRequest struct {
	Type       string         `json:"type"` // run | analyze | products
	Mode       string         `json:"mode"`
	BookIDs    []int64        `json:"book_ids"`
	ProfileIDs []int64        `json:"profile_ids"`
	Settings   map[string]any `json:"settings"`
}

// Event is a progress event delivered to SSE subscribers.
type Event struct {
	Seq     int64          `json:"seq"`
	JobID   int64          `json:"job_id"`
	TS      time.Time      `json:"ts"`
	Level   string         `json:"level"`
	Stage   string         `json:"stage"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data,omitempty"`
}

// JobView is the API view of a job, including its progress.
type JobView struct {
	model.Job
	Events []model.JobEvent `json:"events,omitempty"`
}

type liveJob struct {
	cancel context.CancelFunc
	mu     sync.Mutex
	paused bool
	wake   chan struct{}
}

// Scheduler owns a single worker (sequential execution) and event subscribers.
type Scheduler struct {
	Store   *store.Store
	OutDir  string
	mu      sync.Mutex
	queue   []int64
	live    map[int64]*liveJob
	subs    map[chan Event]struct{}
	notify  chan struct{}
	started bool
}

func New(st *store.Store, outDir string) *Scheduler {
	if outDir == "" {
		outDir = "output"
	}
	return &Scheduler{
		Store:  st,
		OutDir: outDir,
		live:   map[int64]*liveJob{},
		subs:   map[chan Event]struct{}{},
		notify: make(chan struct{}, 1),
	}
}

func (s *Scheduler) Start() {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()
	s.recoverInterrupted()
	go s.worker()
}

// recoverInterrupted marks jobs whose execution context was lost (usually a
// service restart) so the UI can offer a resumable retry instead of showing a
// job that can never finish.
func (s *Scheduler) recoverInterrupted() {
	jobs, err := s.Store.ListJobs(200)
	if err != nil {
		return
	}
	for _, j := range jobs {
		if j.Status == "running" || j.Status == "paused" || j.Status == "queued" || j.Status == model.StatusPending {
			_ = s.Store.UpdateJob(j.ID, model.StatusInterrupted, j.CurrentBookID, j.CurrentChunkSeq, j.ProcessedChunks, j.TotalChunks)
			s.emit(j.ID, "warn", "job", "服务重启，任务从断点标记中断；可点「续跑」继续", map[string]any{"resumable": true})
		}
	}
}

// RetryRequest optionally narrows a retry to specific books or stages.
type RetryRequest struct {
	BookIDs   []int64 `json:"book_ids"`
	FromStage string  `json:"from_stage"`
	Force     bool    `json:"force"`
}

// Retry enqueues a new job continuing an interrupted or failed one. Completed
// chunks and existing artifacts are reused; only unfinished work is redone.
func (s *Scheduler) Retry(id int64, req RetryRequest) (*model.Job, error) {
	job, err := s.Store.GetJob(id)
	if err != nil {
		return nil, err
	}
	if job.Status == "running" || job.Status == "paused" || job.Status == "queued" {
		return nil, fmt.Errorf("任务 #%d 仍在运行", id)
	}
	bookIDs := req.BookIDs
	if len(bookIDs) == 0 {
		bookIDs = job.BookIDs
	}
	settings := map[string]any{}
	for k, v := range job.Settings {
		settings[k] = v
	}
	if req.Force {
		settings["force"] = true
	}
	if req.FromStage != "" {
		order := []string{"render", "brief", "prompt", "worldbook", "landing", "posttx", "package"}
		idx := -1
		for i, name := range order {
			if name == req.FromStage {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil, fmt.Errorf("未知阶段 %q", req.FromStage)
		}
		settings["stages"] = order[idx:]
	}
	settings["retry_of"] = id
	next, err := s.Submit(SubmitRequest{
		Type:       job.Type,
		Mode:       settingString(job.Settings, "mode"),
		BookIDs:    bookIDs,
		ProfileIDs: job.ProfileIDs,
		Settings:   settings,
	})
	if err != nil {
		return nil, err
	}
	s.emit(id, "info", "job", fmt.Sprintf("已提交续跑任务 #%d", next.ID), map[string]any{"new_job_id": next.ID, "book_ids": bookIDs})
	return next, nil
}

// BookProgresses reports per-book chunk and product status inside a job.
func (s *Scheduler) BookProgresses(jobID int64) ([]model.BookProgress, error) {
	job, err := s.Store.GetJob(jobID)
	if err != nil {
		return nil, err
	}
	productTypes := []string{"brief", "prompt", "worldbook", "landing", "posttx", "package"}
	out := []model.BookProgress{}
	for _, bookID := range job.BookIDs {
		b, err := s.Store.GetBook(bookID)
		if err != nil {
			continue
		}
		p := model.BookProgress{BookID: bookID, Title: b.Title, Status: b.Status, Products: map[string]bool{}}
		chunks, _ := s.Store.ListChunks(bookID)
		p.TotalChunks = len(chunks)
		for _, ch := range chunks {
			switch ch.Status {
			case model.StatusDone:
				p.DoneChunks++
			case model.StatusFailed:
				p.FailedChunks++
			}
		}
		if p.TotalChunks > 0 {
			p.ChunkPct = (p.DoneChunks*100 + p.TotalChunks/2) / p.TotalChunks
		}
		for _, typ := range productTypes {
			if _, err := s.Store.GetArtifact(bookID, typ); err == nil {
				p.Products[typ] = true
			}
		}
		dir := filepath.Join(s.OutDir, naming.SafeDir(b.Title), "package")
		entries, _ := os.ReadDir(dir)
		var newest os.FileInfo
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			if newest == nil || info.ModTime().After(newest.ModTime()) {
				newest = info
				p.PackagePath = filepath.Join(dir, e.Name())
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// Subscribe returns a channel of events; call Unsubscribe when done.
func (s *Scheduler) Subscribe() (chan Event, func()) {
	ch := make(chan Event, 256)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		if _, ok := s.subs[ch]; ok {
			delete(s.subs, ch)
			close(ch)
		}
		s.mu.Unlock()
	}
}

func (s *Scheduler) emit(jobID int64, level, stage, message string, data map[string]any) {
	ev := Event{JobID: jobID, TS: time.Now(), Level: level, Stage: stage, Message: message, Data: data}
	s.Store.AddEvent(jobID, level, stage, message, data)
	s.mu.Lock()
	for ch := range s.subs {
		select {
		case ch <- ev:
		default: // slow subscriber: drop rather than block the worker
		}
	}
	s.mu.Unlock()
}

// Submit validates, creates and enqueues a job.
func (s *Scheduler) Submit(req SubmitRequest) (*model.Job, error) {
	if len(req.BookIDs) == 0 {
		return nil, fmt.Errorf("未选择书籍")
	}
	total := 0
	for _, id := range req.BookIDs {
		if _, err := s.Store.GetBook(id); err != nil {
			return nil, fmt.Errorf("书籍 #%d：%w", id, err)
		}
		chunks, err := s.Store.ListChunks(id)
		if err != nil {
			return nil, err
		}
		total += len(chunks)
	}
	if total == 0 {
		return nil, fmt.Errorf("所选书籍尚无分块，请先导入")
	}
	// 同一本书同时只允许一个活跃任务，避免重复提交导致队列堆积、产物互相覆盖。
	if active, err := s.Store.ActiveJobForBooks(req.BookIDs); err != nil {
		return nil, err
	} else if active != nil {
		return nil, fmt.Errorf("这些书籍已有进行中的任务 #%d（%s），请等待完成或先取消后再提交", active.ID, active.Status)
	}
	typ := req.Type
	if typ == "" {
		typ = "run"
	}
	settings := req.Settings
	if settings == nil {
		settings = map[string]any{}
	}
	if req.Mode != "" {
		settings["mode"] = req.Mode
	}
	if settingString(settings, "mode") == "" {
		settings["mode"] = "auto"
	}
	j := model.Job{Type: typ, BookIDs: req.BookIDs, ProfileIDs: req.ProfileIDs, Settings: settings, TotalChunks: total}
	id, err := s.Store.CreateJob(j)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.queue = append(s.queue, id)
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
	view, _ := s.GetJob(id)
	return view, nil
}

// ProfilesFor resolves the LLM profiles for a job, falling back to config.local.json
// when the database has none (keeps the CLI's BYOK key working from the API).
func (s *Scheduler) ProfilesFor(ids []int64) []model.LLMProfile {
	all, _ := s.Store.ListProfiles()
	var out []model.LLMProfile
	if len(ids) > 0 {
		want := map[int64]bool{}
		for _, id := range ids {
			want[id] = true
		}
		for _, p := range all {
			if want[p.ID] {
				out = append(out, p)
			}
		}
	} else {
		out = all
	}
	if len(out) == 0 {
		if local, err := llm.LoadProfilesFromFile("config.local.json"); err == nil {
			out = local
		}
	}
	return out
}

func (s *Scheduler) GetJob(id int64) (*model.Job, error) {
	return s.Store.GetJob(id)
}

// ListJobs returns recent jobs newest-first.
func (s *Scheduler) ListJobs(limit int) ([]model.Job, error) {
	return s.Store.ListJobs(limit)
}

// CleanFinishedJobs removes terminal job records and their events.
func (s *Scheduler) CleanFinishedJobs() (int, error) {
	n, err := s.Store.CleanFinishedJobs()
	s.mu.Lock()
	if err == nil {
		// 清理不在队列里的已结束任务 id，避免残留。
		kept := s.queue[:0]
		for _, id := range s.queue {
			if j, e := s.Store.GetJob(id); e == nil && j.Status != "done" && j.Status != "done_with_errors" && j.Status != "failed" && j.Status != "interrupted" && j.Status != "canceled" {
				kept = append(kept, id)
			}
		}
		s.queue = kept
	}
	s.mu.Unlock()
	return n, err
}

// Pause suspends a running job at the next checkpoint.
func (s *Scheduler) Pause(id int64) error {
	s.mu.Lock()
	lj := s.live[id]
	s.mu.Unlock()
	if lj == nil {
		return fmt.Errorf("任务 #%d 未在运行", id)
	}
	lj.mu.Lock()
	lj.paused = true
	lj.mu.Unlock()
	_ = s.Store.UpdateJob(id, "paused", 0, 0, 0, 0)
	s.emit(id, "warn", "control", "job paused", nil)
	return nil
}

// Resume resumes a paused job.
func (s *Scheduler) Resume(id int64) error {
	s.mu.Lock()
	lj := s.live[id]
	s.mu.Unlock()
	if lj == nil {
		return fmt.Errorf("任务 #%d 无运行上下文", id)
	}
	lj.mu.Lock()
	lj.paused = false
	close(lj.wake)
	lj.wake = make(chan struct{})
	lj.mu.Unlock()
	_ = s.Store.UpdateJob(id, "running", 0, 0, 0, 0)
	s.emit(id, "info", "control", "job resumed", nil)
	return nil
}

// Cancel stops a running or queued job.
func (s *Scheduler) Cancel(id int64) error {
	s.mu.Lock()
	lj := s.live[id]
	inQueue := false
	for i, qid := range s.queue {
		if qid == id {
			s.queue = append(s.queue[:i], s.queue[i+1:]...)
			inQueue = true
			break
		}
	}
	s.mu.Unlock()
	if lj != nil {
		lj.cancel()
	}
	if lj == nil && !inQueue {
		return fmt.Errorf("任务 #%d 未处于活动状态", id)
	}
	_ = s.Store.UpdateJob(id, "canceled", 0, 0, 0, 0)
	s.emit(id, "warn", "control", "job canceled", nil)
	return nil
}

func (s *Scheduler) worker() {
	for {
		s.mu.Lock()
		for len(s.queue) == 0 {
			s.mu.Unlock()
			<-s.notify
			s.mu.Lock()
		}
		id := s.queue[0]
		s.queue = s.queue[1:]
		s.mu.Unlock()

		ctx, cancel := context.WithCancel(context.Background())
		lj := &liveJob{cancel: cancel, wake: make(chan struct{})}
		s.mu.Lock()
		s.live[id] = lj
		s.mu.Unlock()
		s.runJob(ctx, lj, id)
		s.mu.Lock()
		delete(s.live, id)
		s.mu.Unlock()
		cancel()
	}
}

// checkpoint blocks while paused and returns false when canceled.
func (s *Scheduler) checkpoint(ctx context.Context, lj *liveJob, jobID int64) bool {
	for {
		lj.mu.Lock()
		paused := lj.paused
		wake := lj.wake
		lj.mu.Unlock()
		if !paused {
			select {
			case <-ctx.Done():
				return false
			default:
				return true
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-wake:
		}
	}
}

func (s *Scheduler) runJob(ctx context.Context, lj *liveJob, id int64) {
	job, err := s.Store.GetJob(id)
	if err != nil {
		return
	}
	_ = s.Store.UpdateJob(id, "running", 0, 0, 0, job.TotalChunks)
	s.emit(id, "info", "job", "任务已开始", map[string]any{"type": job.Type, "books": job.BookIDs})

	c := llm.New(s.ProfilesFor(job.ProfileIDs), true, func(msg string) {
		s.emit(id, "debug", "llm", msg, nil)
	})
	if !c.HasProfiles() {
		s.emit(id, "error", "job", "没有启用的 LLM 配置，请先在设置中配置接口（BYOK）", nil)
		_ = s.Store.UpdateJob(id, "failed", 0, 0, 0, job.TotalChunks)
		return
	}

	processed := 0
	failed := 0
	outputs := []map[string]any{}
	for _, bookID := range job.BookIDs {
		if !s.checkpoint(ctx, lj, id) {
			return
		}
		book, err := s.Store.GetBook(bookID)
		if err != nil {
			s.emit(id, "error", "book", fmt.Sprintf("书籍 #%d 不存在", bookID), nil)
			continue
		}
		chunks, _ := s.Store.ListChunks(bookID)
		book.ChunkCount = len(chunks)
		a := &analyzer.Analyzer{LLM: c, Store: s.Store, Log: func(msg string) {
			s.emit(id, "debug", "analyze", msg, nil)
		}}

		if job.Type == "run" || job.Type == "analyze" {
			_ = s.Store.UpdateBookStatus(bookID, "analyzing")
			s.emit(id, "info", "book", fmt.Sprintf("开始分析《%s》（共 %d 块）", book.Title, len(chunks)),
				map[string]any{"book_id": bookID, "book_title": book.Title})
			consecutiveFails := 0
			bookBroken := false
			for i, ch := range chunks {
				if !s.checkpoint(ctx, lj, id) {
					return
				}
				if ch.Status == model.StatusDone {
					consecutiveFails = 0
					processed++
					_ = s.Store.UpdateJob(id, "running", bookID, ch.Seq, processed, job.TotalChunks)
					continue
				}
				if ch.Status == model.StatusFailed && ch.Retries >= 3 {
					processed++
					s.emit(id, "warn", "chunk", fmt.Sprintf("第 %d/%d 块重试 %d 次后仍失败，已跳过", ch.Seq, len(chunks), ch.Retries),
						map[string]any{"book_id": bookID, "seq": ch.Seq})
					_ = s.Store.UpdateJob(id, "running", bookID, ch.Seq, processed, job.TotalChunks)
					continue
				}
				summary, err := a.AnalyzeChunk(ctx, book, ch)
				if err != nil {
					failed++
					consecutiveFails++
					_ = s.Store.BumpChunkRetry(ch.ID)
					_ = s.Store.MarkChunk(ch.ID, model.StatusFailed, "", err.Error())
					s.emit(id, "error", "chunk", fmt.Sprintf("第 %d/%d 块失败：%v", ch.Seq, len(chunks), err),
						map[string]any{"book_id": bookID, "seq": ch.Seq})
					if consecutiveFails >= 5 {
						bookBroken = true
						s.emit(id, "error", "book", fmt.Sprintf("熔断：《%s》连续 %d 块失败，跳过剩余块，本书不生成产物", book.Title, consecutiveFails),
							map[string]any{"book_id": bookID})
						for _, rest := range chunks[i+1:] {
							_ = s.Store.MarkChunk(rest.ID, model.StatusSkipped, "", "circuit breaker")
							processed++
						}
						break
					}
				} else {
					consecutiveFails = 0
					_ = s.Store.MarkChunk(ch.ID, model.StatusDone, summary, "")
					s.emit(id, "info", "chunk", fmt.Sprintf("第 %d/%d 块完成", ch.Seq, len(chunks)),
						map[string]any{"book_id": bookID, "seq": ch.Seq, "summary": summary})
				}
				processed++
				_ = s.Store.UpdateJob(id, "running", bookID, ch.Seq, processed, job.TotalChunks)
			}
			if bookBroken {
				_ = s.Store.UpdateBookStatus(bookID, "partial")
				continue
			}
			_ = s.Store.UpdateBookStatus(bookID, "analyzed")
		}

		if job.Type == "run" || job.Type == "products" {
			if !s.checkpoint(ctx, lj, id) {
				return
			}
			path, stageErrors := s.generateProducts(ctx, lj, id, a, book, job.Settings)
			failed += stageErrors
			if path != "" {
				outputs = append(outputs, map[string]any{"book_id": bookID, "title": book.Title, "path": path})
			}
			if ctx.Err() == nil {
				s.emit(id, "info", "book", fmt.Sprintf("《%s》处理完成", book.Title),
					map[string]any{"book_id": bookID, "book_title": book.Title, "path": path})
			}
		}
	}

	status := "done"
	if failed > 0 {
		status = "done_with_errors"
	}
	_ = s.Store.UpdateJob(id, status, 0, 0, processed, job.TotalChunks)
	s.emit(id, "info", "job", "任务已结束", map[string]any{
		"processed": processed, "failed": failed, "status": status,
		"mode": settingString(job.Settings, "mode"), "outputs": outputs,
	})
}

// generateProducts runs the selected product stages for one book and returns
// the final package path (empty when the package stage was not selected).
func (s *Scheduler) generateProducts(ctx context.Context, lj *liveJob, jobID int64, a *analyzer.Analyzer, book *model.Book, settings map[string]any) (string, int) {
	outdir := filepath.Join(s.OutDir, naming.SafeDir(book.Title))
	_ = os.MkdirAll(outdir, 0o755)

	allStages := []string{"render", "brief", "prompt", "worldbook", "landing", "posttx", "package"}
	allowed := map[string]bool{}
	if raw, ok := settings["stages"]; ok {
		switch v := raw.(type) {
		case []string:
			for _, name := range v {
				allowed[name] = true
			}
		case []any:
			for _, item := range v {
				if name, ok := item.(string); ok {
					allowed[name] = true
				}
			}
		}
	}
	if len(allowed) == 0 {
		for _, name := range allStages {
			allowed[name] = true
		}
	}
	shouldRun := func(name string) bool { return allowed[name] }
	force := settingString(settings, "force") == "true" || settings["force"] == true
	stageErrors := []string{}
	stageTotal := 0
	for _, name := range allStages {
		if shouldRun(name) {
			stageTotal++
		}
	}
	stageNo := 0
	stage := func(name string, fn func() error) {
		if !shouldRun(name) {
			return
		}
		stageNo++
		if !s.checkpoint(ctx, lj, jobID) {
			return
		}
		meta := map[string]any{"book_id": book.ID, "book_title": book.Title, "stage_no": stageNo, "stage_total": stageTotal}
		s.emit(jobID, "info", name, fmt.Sprintf("阶段 %d/%d 开始", stageNo, stageTotal), meta)
		if err := fn(); err != nil {
			stageErrors = append(stageErrors, name)
			s.emit(jobID, "error", name, err.Error(), meta)
			return
		}
		s.emit(jobID, "info", name, fmt.Sprintf("阶段 %d/%d 完成", stageNo, stageTotal), meta)
	}
	hasArtifact := func(typ string) bool {
		_, err := s.Store.GetArtifact(book.ID, typ)
		return err == nil
	}

	stage("render", func() error {
		files, err := renderer.Render(s.Store, book, outdir)
		if err == nil {
			s.emit(jobID, "info", "render", fmt.Sprintf("发现 %d 个 Markdown 文件", len(files)), nil)
		}
		return err
	})

	var brief map[string]any
	stage("brief", func() error {
		if !force && hasArtifact("brief") {
			if art, err := s.Store.GetArtifact(book.ID, "brief"); err == nil {
				brief = art.Payload
			}
			return nil
		}
		v, err := a.GenerateBrief(ctx, book)
		brief = v
		return err
	})
	if brief == nil {
		if art, err := s.Store.GetArtifact(book.ID, "brief"); err == nil {
			brief = art.Payload
		}
	}
	if brief == nil {
		return "", 0
	}

	// Settings win; otherwise a user-written direction is kept as-is. When the
	// user leaves it blank (custom idea not filled), fall back to the recommended
	// first direction so generation never runs on an empty branch.
	selectionChanged := false
	configChanged := false
	autoPicked := []string{}
	moduleNote := ""
	for _, key := range []string{"memory_module", "encyclopedia_module"} {
		if _, ok := settings[key]; !ok {
			continue
		}
		enabled := settingBool(settings, key)
		if brief[key] != enabled {
			brief[key] = enabled
			configChanged = true
			label := "记忆模块"
			if key == "encyclopedia_module" {
				label = "小百科"
			}
			if enabled {
				moduleNote += "；" + label + "已开启"
			} else {
				moduleNote += "；" + label + "已关闭"
			}
		}
	}
	if chosen := settingString(settings, "selected_direction"); chosen != "" {
		if settingString(brief, "selected_direction") != chosen {
			brief["selected_direction"] = chosen
			selectionChanged = true
		}
	} else if settingString(brief, "selected_direction") == "" {
		if dirs, ok := brief["directions"].([]any); ok && len(dirs) > 0 {
			if first, ok := dirs[0].(map[string]any); ok {
				if name := settingString(first, "name"); name != "" {
					brief["selected_direction"] = name
					selectionChanged = true
					autoPicked = append(autoPicked, "推荐方向")
				}
			}
		}
	}
	// Unattended runs play the main viewpoint role. "玩家自定义" is left empty
	// on purpose so the landing page can ask the player to fill it in.
	if chosen := settingString(settings, "selected_role"); chosen != "" {
		if settingString(brief, "selected_role") != chosen {
			brief["selected_role"] = chosen
			selectionChanged = true
		}
	} else if settingString(brief, "selected_role") == "" {
		if idea := settingString(brief, "custom_role_idea"); idea != "" {
			brief["selected_role"] = "玩家自定义"
			selectionChanged = true
			autoPicked = append(autoPicked, "自定义角色")
		} else {
			mainRole := nestedString(brief, "protagonist", "name")
			if roles, ok := brief["playable_roles"].([]any); ok && len(roles) > 0 {
				inRoles := false
				for _, raw := range roles {
					if m, ok := raw.(map[string]any); ok && mainRole != "" && settingString(m, "name") == mainRole {
						inRoles = true
						break
					}
				}
				if !inRoles || mainRole == "玩家自定义" {
					if first, ok := roles[0].(map[string]any); ok {
						if name := settingString(first, "name"); name != "" && name != "玩家自定义" {
							mainRole = name
						}
					}
				}
			}
			if mainRole != "" && mainRole != "玩家自定义" {
				brief["selected_role"] = mainRole
				selectionChanged = true
				autoPicked = append(autoPicked, "主角扮演")
			}
		}
	}
	if selectionChanged || configChanged {
		if _, err := s.Store.UpsertArtifact(model.Artifact{
			BookID: book.ID, Type: "brief", Title: "故事设定卡", Payload: brief, Status: model.StatusDone,
		}); err != nil {
			s.emit(jobID, "warn", "brief", "方向/角色/模块设置已更新但保存失败: "+err.Error(), nil)
		} else {
			note := moduleNote
			if len(autoPicked) > 0 {
				note = "；用户未填写，自动采用" + strings.Join(autoPicked, "、") + note
			}
			s.emit(jobID, "info", "brief", fmt.Sprintf("已选定：方向「%s」· 玩家扮演「%s」%s",
				settingString(brief, "selected_direction"), roleLabel(brief), note),
				map[string]any{
					"book_id": book.ID, "direction": settingString(brief, "selected_direction"),
					"role": settingString(brief, "selected_role"), "memory_module": settingBool(brief, "memory_module"),
					"encyclopedia_module": settingBool(brief, "encyclopedia_module"),
				})
		}
	}

	stage("prompt", func() error {
		if !force && hasArtifact("prompt") {
			return nil
		}
		text, err := a.GeneratePrompt(ctx, book, brief)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(outdir, "prompt.md"), []byte(text), 0o644)
	})
	stage("worldbook", func() error {
		if !force && hasArtifact("worldbook") {
			return nil
		}
		entries, err := a.GenerateWorldBook(ctx, book, brief)
		if err != nil {
			return err
		}
		analyzer.SortEntries(entries)
		var b strings.Builder
		for _, e := range entries {
			fmt.Fprintf(&b, "词条：%s（类型：%s）\n触发关键词：%s\n世界书内容：%s\n阶段：%s\n关联词条：%s\n\n---\n\n",
				e.Name, e.Type, strings.Join(e.Keywords, "、"), e.Content, e.Phase, e.Related)
		}
		return os.WriteFile(filepath.Join(outdir, "worldbook.md"), []byte(b.String()), 0o644)
	})
	stage("landing", func() error {
		if !force && hasArtifact("landing") {
			return nil
		}
		html, err := a.GenerateLandingPage(ctx, book, brief)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(outdir, "landing.html"), []byte(html), 0o644)
	})
	stage("posttx", func() error {
		if !force && hasArtifact("posttx") {
			return nil
		}
		text, err := a.GeneratePostTx(ctx, book, brief)
		if err != nil {
			return err
		}
		if strings.TrimSpace(text) == "" {
			return nil
		}
		_, err = s.Store.UpsertArtifact(model.Artifact{
			BookID: book.ID, Type: "posttx", Title: "文风铁律", PayloadText: text, Status: model.StatusDone,
		})
		if err == nil {
			err = os.WriteFile(filepath.Join(outdir, "post_tx.md"), []byte(text), 0o644)
		}
		return err
	})

	pkgPath := ""
	stage("package", func() error {
		path, err := pipeline.AssemblePackage(s.Store, book, filepath.Join(outdir, "package"))
		if err != nil {
			return err
		}
		pkgPath = path
		s.emit(jobID, "info", "package", "已保存："+path, map[string]any{"book_id": book.ID, "path": path})
		return nil
	})
	if len(stageErrors) > 0 {
		_ = s.Store.UpdateBookStatus(book.ID, "partial")
		s.emit(jobID, "warn", "book", fmt.Sprintf("《%s》部分产物阶段失败：%s；可从失败阶段续跑",
			book.Title, strings.Join(stageErrors, "、")), map[string]any{"book_id": book.ID, "stages": stageErrors})
	} else if shouldRun("package") {
		_ = s.Store.UpdateBookStatus(book.ID, "done")
	}
	return pkgPath, len(stageErrors)
}

func settingString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func settingBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	switch v := m[key].(type) {
	case bool:
		return v
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		return s == "true" || s == "1" || s == "yes" || s == "on"
	case float64:
		return v != 0
	case int:
		return v != 0
	}
	return false
}

func nestedString(m map[string]any, key, sub string) string {
	if m == nil {
		return ""
	}
	child, ok := m[key].(map[string]any)
	if !ok {
		return ""
	}
	return settingString(child, sub)
}

func roleLabel(brief map[string]any) string {
	if name := settingString(brief, "selected_role"); name != "" {
		return name
	}
	if name := nestedString(brief, "protagonist", "name"); name != "" {
		return name
	}
	return "玩家自定义"
}

