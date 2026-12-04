// Package store provides SQLite persistence for BookWeave.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"bookweave/internal/model"
	_ "modernc.org/sqlite"
)

// Store wraps the SQLite database.
type Store struct {
	DB *sql.DB
}

// Open creates or opens the database and initializes schema.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;"); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{DB: db}
	if err = s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS books(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  title TEXT NOT NULL, file_path TEXT NOT NULL UNIQUE, file_hash TEXT,
  char_count INTEGER DEFAULT 0, chunk_count INTEGER DEFAULT 0,
  status TEXT DEFAULT 'pending', created_at TEXT, updated_at TEXT
);
CREATE TABLE IF NOT EXISTS chunks(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  book_id INTEGER NOT NULL, seq INTEGER NOT NULL,
  char_start INTEGER, char_end INTEGER, token_est INTEGER, chapter TEXT,
  overlap_prev INTEGER DEFAULT 0, text TEXT,
  status TEXT DEFAULT 'pending', retries INTEGER DEFAULT 0,
  summary TEXT DEFAULT '', error TEXT DEFAULT '', created_at TEXT,
  UNIQUE(book_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_chunks_status ON chunks(book_id,status);
CREATE TABLE IF NOT EXISTS facts(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  book_id INTEGER NOT NULL, kind TEXT NOT NULL, canonical_key TEXT NOT NULL,
  aliases_json TEXT DEFAULT '[]', payload_json TEXT NOT NULL, evidence_json TEXT DEFAULT '[]',
  status TEXT DEFAULT 'active', confidence REAL DEFAULT 1.0,
  first_chunk_id INTEGER, updated_chunk_id INTEGER,
  created_at TEXT, updated_at TEXT,
  UNIQUE(book_id, kind, canonical_key)
);
CREATE INDEX IF NOT EXISTS idx_facts_book_kind ON facts(book_id,kind,status);
CREATE TABLE IF NOT EXISTS aliases(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  book_id INTEGER NOT NULL, alias TEXT NOT NULL, fact_id INTEGER NOT NULL,
  UNIQUE(book_id, alias)
);
CREATE TABLE IF NOT EXISTS artifacts(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  book_id INTEGER NOT NULL, type TEXT NOT NULL, title TEXT,
  payload_text TEXT, payload_json TEXT, status TEXT DEFAULT 'draft',
  source_refs_json TEXT DEFAULT '[]', created_at TEXT, updated_at TEXT,
  UNIQUE(book_id, type)
);
CREATE TABLE IF NOT EXISTS jobs(
  id INTEGER PRIMARY KEY AUTOINCREMENT, type TEXT,
  book_ids_json TEXT, profile_ids_json TEXT, settings_json TEXT,
  status TEXT DEFAULT 'queued', current_book_id INTEGER, current_chunk_seq INTEGER,
  processed_chunks INTEGER DEFAULT 0, total_chunks INTEGER DEFAULT 0,
  processed_artifacts INTEGER DEFAULT 0, total_artifacts INTEGER DEFAULT 0,
  created_at TEXT, started_at TEXT, finished_at TEXT
);
CREATE TABLE IF NOT EXISTS job_events(
  id INTEGER PRIMARY KEY AUTOINCREMENT, job_id INTEGER NOT NULL,
  ts TEXT, level TEXT, stage TEXT DEFAULT '', message TEXT, data_json TEXT
);
CREATE INDEX IF NOT EXISTS idx_events_job ON job_events(job_id,id);
CREATE TABLE IF NOT EXISTS llm_profiles(
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, base_url TEXT, api_key_enc TEXT,
  model TEXT, params_json TEXT, priority INTEGER DEFAULT 0,
  enabled INTEGER DEFAULT 1, fail_count INTEGER DEFAULT 0, retry_count INTEGER DEFAULT 3
);
CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY, value_json TEXT);
`
	if _, err := s.DB.Exec(schema); err != nil {
		return err
	}
	// Lightweight forward migration: add columns introduced after the initial schema.
	if !s.hasColumn("job_events", "stage") {
		_, _ = s.DB.Exec(`ALTER TABLE job_events ADD COLUMN stage TEXT DEFAULT ''`)
	}
	// Chunk boundaries changed from token-budget splitting to one chunk per
	// chapter. Old chunks/facts point at different ranges, so discard the
	// derived data once and let the user re-analyze. Artifacts are preserved.
	const chunkPlan = "chapter-v1"
	if v := s.GetSetting("chunk_plan", nil); v != chunkPlan {
		tx, err := s.DB.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, table := range []string{"chunks", "facts", "aliases"} {
			if _, err = tx.Exec(`DELETE FROM ` + table); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(`UPDATE books SET chunk_count=0,status='pending'`); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO settings(key,value_json) VALUES('chunk_plan',?) ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, `"`+chunkPlan+`"`); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) hasColumn(table, col string) bool {
	rows, err := s.DB.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err == nil && name == col {
			return true
		}
	}
	return false
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// ---------- Books ----------

func (s *Store) GetOrCreateBook(title, path, hash string, charCount int) (*model.Book, error) {
	var b model.Book
	var created, updated string
	err := s.DB.QueryRow(`SELECT id,title,file_path,file_hash,char_count,chunk_count,status,created_at,updated_at FROM books WHERE file_path=?`, path).
		Scan(&b.ID, &b.Title, &b.FilePath, &b.FileHash, &b.CharCount, &b.ChunkCount, &b.Status, &created, &updated)
	if err == sql.ErrNoRows {
		res, e := s.DB.Exec(`INSERT INTO books(title,file_path,file_hash,char_count,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
			title, path, hash, charCount, model.StatusPending, now(), now())
		if e != nil {
			return nil, e
		}
		id, _ := res.LastInsertId()
		return s.GetBook(id)
	}
	if err != nil {
		return nil, err
	}
	// Re-importing the same path with changed content must refresh metadata and
	// invalidate old chunks/facts/artifacts; otherwise stale results survive.
	if b.FileHash != hash || b.CharCount != charCount || b.Title != title {
		tx, e := s.DB.Begin()
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		if _, e = tx.Exec(`UPDATE books SET title=?,file_hash=?,char_count=?,status='pending',updated_at=? WHERE id=?`, title, hash, charCount, now(), b.ID); e != nil {
			return nil, e
		}
		for _, table := range []string{"chunks", "facts", "aliases", "artifacts"} {
			if _, e = tx.Exec(`DELETE FROM `+table+` WHERE book_id=?`, b.ID); e != nil {
				return nil, e
			}
		}
		if e = tx.Commit(); e != nil {
			return nil, e
		}
		return s.GetBook(b.ID)
	}
	b.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	b.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return &b, nil
}

func (s *Store) GetBook(id int64) (*model.Book, error) {
	var b model.Book
	var created, updated string
	err := s.DB.QueryRow(`SELECT id,title,file_path,file_hash,char_count,chunk_count,status,created_at,updated_at FROM books WHERE id=?`, id).
		Scan(&b.ID, &b.Title, &b.FilePath, &b.FileHash, &b.CharCount, &b.ChunkCount, &b.Status, &created, &updated)
	if err != nil {
		return nil, err
	}
	b.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	b.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return &b, nil
}

func (s *Store) ListBooks() ([]model.Book, error) {
	rows, err := s.DB.Query(`SELECT id,title,file_path,char_count,chunk_count,status,created_at FROM books ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Book
	for rows.Next() {
		var b model.Book
		var created string
		if err := rows.Scan(&b.ID, &b.Title, &b.FilePath, &b.CharCount, &b.ChunkCount, &b.Status, &created); err != nil {
			return nil, err
		}
		b.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) UpdateBookStatus(id int64, status string) error {
	_, err := s.DB.Exec(`UPDATE books SET status=?,updated_at=? WHERE id=?`, status, now(), id)
	return err
}

func (s *Store) UpdateBookChunkCount(id int64, count int) error {
	_, err := s.DB.Exec(`UPDATE books SET chunk_count=?,updated_at=? WHERE id=?`, count, now(), id)
	return err
}

// ---------- Chunks ----------

func (s *Store) InsertChunks(chunks []model.Chunk) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO chunks(book_id,seq,char_start,char_end,token_est,chapter,overlap_prev,text,status,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, c := range chunks {
		if _, err = stmt.Exec(c.BookID, c.Seq, c.CharStart, c.CharEnd, c.TokenEst, c.Chapter, c.OverlapPrev, c.Text, model.StatusPending, now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListChunks(bookID int64) ([]model.Chunk, error) {
	rows, err := s.DB.Query(`SELECT id,book_id,seq,char_start,char_end,token_est,chapter,overlap_prev,text,status,retries,summary,error FROM chunks WHERE book_id=? ORDER BY seq`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Chunk
	for rows.Next() {
		var c model.Chunk
		var created string
		if err := rows.Scan(&c.ID, &c.BookID, &c.Seq, &c.CharStart, &c.CharEnd, &c.TokenEst, &c.Chapter, &c.OverlapPrev, &c.Text, &c.Status, &c.Retries, &c.Summary, &c.Error); err != nil {
			return nil, err
		}
		_ = created
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetPendingChunks(bookID int64, limit int) ([]model.Chunk, error) {
	rows, err := s.DB.Query(`SELECT id,book_id,seq,char_start,char_end,token_est,chapter,overlap_prev,text,retries FROM chunks WHERE book_id=? AND status IN ('pending','failed') ORDER BY CASE WHEN status='failed' THEN 0 ELSE 1 END, seq LIMIT ?`, bookID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Chunk
	for rows.Next() {
		var c model.Chunk
		if err := rows.Scan(&c.ID, &c.BookID, &c.Seq, &c.CharStart, &c.CharEnd, &c.TokenEst, &c.Chapter, &c.OverlapPrev, &c.Text, &c.Retries); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) MarkChunk(id int64, status, summary, errMsg string) error {
	_, err := s.DB.Exec(`UPDATE chunks SET status=?,summary=?,error=? WHERE id=?`, status, summary, errMsg, id)
	return err
}

func (s *Store) BumpChunkRetry(id int64) error {
	_, err := s.DB.Exec(`UPDATE chunks SET retries=retries+1 WHERE id=?`, id)
	return err
}

// TrimChunks drops chunks with seq beyond the current plan length.
func (s *Store) TrimChunks(bookID int64, keep int) error {
	_, err := s.DB.Exec(`DELETE FROM chunks WHERE book_id=? AND seq>?`, bookID, keep)
	return err
}

// ResetChunks requeues failed/skipped chunks for a book so analysis can be retried.
func (s *Store) ResetChunks(bookID int64) (int, error) {
	res, err := s.DB.Exec(`UPDATE chunks SET status='pending', retries=0, error='' WHERE book_id=? AND status IN ('failed','skipped')`, bookID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ---------- Facts ----------

func (s *Store) UpsertFact(f model.Fact) (int64, error) {
	aliases, _ := json.Marshal(f.Aliases)
	payload, _ := json.Marshal(f.Payload)
	evidence, _ := json.Marshal(f.Evidence)
	conf := f.Confidence
	if conf == 0 {
		conf = 1.0
	}
	if f.Status == "" {
		f.Status = model.StatusActive
	}
	_, err := s.DB.Exec(`
INSERT INTO facts(book_id,kind,canonical_key,aliases_json,payload_json,evidence_json,status,confidence,first_chunk_id,updated_chunk_id,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(book_id,kind,canonical_key) DO UPDATE SET
 aliases_json=excluded.aliases_json, payload_json=excluded.payload_json,
 evidence_json=excluded.evidence_json, status=excluded.status,
 confidence=excluded.confidence, updated_chunk_id=excluded.updated_chunk_id, updated_at=excluded.updated_at`,
		f.BookID, f.Kind, f.CanonicalKey, string(aliases), string(payload), string(evidence),
		f.Status, conf, f.FirstChunkID, f.UpdatedChunkID, now(), now())
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.DB.QueryRow(`SELECT id FROM facts WHERE book_id=? AND kind=? AND canonical_key=?`, f.BookID, f.Kind, f.CanonicalKey).Scan(&id)
	if err != nil {
		return 0, err
	}
	for _, a := range f.Aliases {
		s.DB.Exec(`INSERT OR IGNORE INTO aliases(book_id,alias,fact_id) VALUES(?,?,?)`, f.BookID, a, id)
	}
	return id, nil
}

func (s *Store) ListFacts(bookID int64, kind string) ([]model.Fact, error) {
	q := `SELECT id,kind,canonical_key,aliases_json,payload_json,evidence_json,status,confidence,first_chunk_id,updated_chunk_id FROM facts WHERE book_id=?`
	args := []any{bookID}
	if kind != "" {
		q += ` AND kind=?`
		args = append(args, kind)
	}
	q += ` ORDER BY kind, id`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Fact
	for rows.Next() {
		var f model.Fact
		var aliases, payload, evidence string
		if err := rows.Scan(&f.ID, &f.Kind, &f.CanonicalKey, &aliases, &payload, &evidence, &f.Status, &f.Confidence, &f.FirstChunkID, &f.UpdatedChunkID); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(aliases), &f.Aliases)
		_ = json.Unmarshal([]byte(payload), &f.Payload)
		_ = json.Unmarshal([]byte(evidence), &f.Evidence)
		f.BookID = bookID
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) ResolveAlias(bookID int64, alias string) (int64, error) {
	var id int64
	err := s.DB.QueryRow(`SELECT fact_id FROM aliases WHERE book_id=? AND alias=?`, bookID, alias).Scan(&id)
	return id, err
}

// GetFact returns one fact by id.
func (s *Store) GetFact(id int64) (*model.Fact, error) {
	var f model.Fact
	var aliases, payload, evidence string
	var created, updated string
	err := s.DB.QueryRow(`SELECT id,book_id,kind,canonical_key,aliases_json,payload_json,evidence_json,status,confidence,first_chunk_id,updated_chunk_id,created_at,updated_at FROM facts WHERE id=?`, id).
		Scan(&f.ID, &f.BookID, &f.Kind, &f.CanonicalKey, &aliases, &payload, &evidence, &f.Status, &f.Confidence, &f.FirstChunkID, &f.UpdatedChunkID, &created, &updated)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(aliases), &f.Aliases)
	_ = json.Unmarshal([]byte(payload), &f.Payload)
	_ = json.Unmarshal([]byte(evidence), &f.Evidence)
	return &f, nil
}

func (s *Store) CountFacts(bookID int64) (map[string]int, error) {
	rows, err := s.DB.Query(`SELECT kind,COUNT(*) FROM facts WHERE book_id=? AND status='active' GROUP BY kind`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// ---------- Artifacts ----------

func (s *Store) UpsertArtifact(a model.Artifact) (int64, error) {
	payload, _ := json.Marshal(a.Payload)
	refs, _ := json.Marshal(a.SourceRefs)
	if a.Status == "" {
		a.Status = model.StatusDone
	}
	_, err := s.DB.Exec(`
INSERT INTO artifacts(book_id,type,title,payload_text,payload_json,status,source_refs_json,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?)
ON CONFLICT(book_id,type) DO UPDATE SET title=excluded.title,payload_text=excluded.payload_text,
 payload_json=excluded.payload_json,status=excluded.status,source_refs_json=excluded.source_refs_json,updated_at=excluded.updated_at`,
		a.BookID, a.Type, a.Title, a.PayloadText, string(payload), a.Status, string(refs), now(), now())
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.DB.QueryRow(`SELECT id FROM artifacts WHERE book_id=? AND type=?`, a.BookID, a.Type).Scan(&id)
	return id, err
}

func (s *Store) GetArtifact(bookID int64, typ string) (*model.Artifact, error) {
	var a model.Artifact
	var payload, refs string
	var created, updated string
	err := s.DB.QueryRow(`SELECT id,book_id,type,title,payload_text,payload_json,status,source_refs_json,created_at,updated_at FROM artifacts WHERE book_id=? AND type=?`, bookID, typ).
		Scan(&a.ID, &a.BookID, &a.Type, &a.Title, &a.PayloadText, &payload, &a.Status, &refs, &created, &updated)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(payload), &a.Payload)
	_ = json.Unmarshal([]byte(refs), &a.SourceRefs)
	a.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	a.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return &a, nil
}

// ---------- Jobs / events ----------

func (s *Store) GetJob(id int64) (*model.Job, error) {
	var j model.Job
	var books, profiles, settings string
	var created, started, finished string
	err := s.DB.QueryRow(`SELECT id,type,book_ids_json,profile_ids_json,settings_json,status,COALESCE(current_book_id,0),COALESCE(current_chunk_seq,0),COALESCE(processed_chunks,0),COALESCE(total_chunks,0),created_at,COALESCE(started_at,''),COALESCE(finished_at,'') FROM jobs WHERE id=?`, id).
		Scan(&j.ID, &j.Type, &books, &profiles, &settings, &j.Status, &j.CurrentBookID, &j.CurrentChunkSeq, &j.ProcessedChunks, &j.TotalChunks, &created, &started, &finished)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(books), &j.BookIDs)
	_ = json.Unmarshal([]byte(profiles), &j.ProfileIDs)
	_ = json.Unmarshal([]byte(settings), &j.Settings)
	j.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	if started != "" {
		t, _ := time.Parse(time.RFC3339Nano, started)
		j.StartedAt = &t
	}
	if finished != "" {
		t, _ := time.Parse(time.RFC3339Nano, finished)
		j.FinishedAt = &t
	}
	return &j, nil
}

// ListJobs returns jobs newest-first.
func (s *Store) ListJobs(limit int) ([]model.Job, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.DB.Query(`SELECT id,type,book_ids_json,profile_ids_json,settings_json,status,COALESCE(current_book_id,0),COALESCE(current_chunk_seq,0),COALESCE(processed_chunks,0),COALESCE(total_chunks,0),created_at,COALESCE(started_at,''),COALESCE(finished_at,''),COALESCE(processed_artifacts,0),COALESCE(total_artifacts,0) FROM jobs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Job{}
	for rows.Next() {
		var j model.Job
		var books, profiles, settings, created, started, finished string
		if err := rows.Scan(&j.ID, &j.Type, &books, &profiles, &settings, &j.Status, &j.CurrentBookID, &j.CurrentChunkSeq, &j.ProcessedChunks, &j.TotalChunks, &created, &started, &finished, &j.ProcessedArtifacts, &j.TotalArtifacts); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(books), &j.BookIDs)
		_ = json.Unmarshal([]byte(profiles), &j.ProfileIDs)
		_ = json.Unmarshal([]byte(settings), &j.Settings)
		j.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		if started != "" {
			t, _ := time.Parse(time.RFC3339Nano, started)
			j.StartedAt = &t
		}
		if finished != "" {
			t, _ := time.Parse(time.RFC3339Nano, finished)
			j.FinishedAt = &t
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ActiveJobForBooks returns the newest active job that shares any of the given
// books, so the scheduler can refuse duplicate submissions for the same book.
func (s *Store) ActiveJobForBooks(bookIDs []int64) (*model.Job, error) {
	if len(bookIDs) == 0 {
		return nil, nil
	}
	jobs, err := s.ListJobs(0)
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		if j.Status != "running" && j.Status != "paused" && j.Status != "queued" && j.Status != model.StatusPending {
			continue
		}
		for _, a := range j.BookIDs {
			for _, b := range bookIDs {
				if a == b {
					job := j
					return &job, nil
				}
			}
		}
	}
	return nil, nil
}

// CleanFinishedJobs deletes terminal jobs (and their events), keeping active
// ones. It returns the number of jobs removed.
func (s *Store) CleanFinishedJobs() (int, error) {
	res, err := s.DB.Exec(`DELETE FROM jobs WHERE status NOT IN ('running','paused','queued','pending')`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	_, _ = s.DB.Exec(`DELETE FROM job_events WHERE job_id NOT IN (SELECT id FROM jobs)`)
	return int(n), nil
}

func (s *Store) CreateJob(j model.Job) (int64, error) {
	books, _ := json.Marshal(j.BookIDs)
	profiles, _ := json.Marshal(j.ProfileIDs)
	settings, _ := json.Marshal(j.Settings)
	res, err := s.DB.Exec(`INSERT INTO jobs(type,book_ids_json,profile_ids_json,settings_json,status,total_chunks,created_at) VALUES(?,?,?,?,?,?,?)`,
		j.Type, string(books), string(profiles), string(settings), model.StatusPending, j.TotalChunks, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateJob(id int64, status string, curBook int64, curSeq, processed, total int) error {
	started := ""
	finished := ""
	if status == "running" {
		started = now()
	}
	if status == "done" || status == "canceled" || status == "done_with_errors" {
		finished = now()
	}
	_, err := s.DB.Exec(`UPDATE jobs SET status=?,current_book_id=?,current_chunk_seq=?,processed_chunks=?,total_chunks=?,started_at=COALESCE(started_at,?),finished_at=CASE WHEN ?='' THEN finished_at ELSE ? END WHERE id=?`,
		status, curBook, curSeq, processed, total, started, finished, finished, id)
	return err
}

func (s *Store) AddEvent(jobID int64, level, stage, message string, data map[string]any) {
	b, _ := json.Marshal(data)
	s.DB.Exec(`INSERT INTO job_events(job_id,ts,level,stage,message,data_json) VALUES(?,?,?,?,?,?)`, jobID, now(), level, stage, message, string(b))
}

func (s *Store) ListEvents(jobID int64, afterID int64, limit int) ([]model.JobEvent, error) {
	rows, err := s.DB.Query(`SELECT id,ts,level,COALESCE(stage,''),message,data_json FROM job_events WHERE job_id=? AND id>? ORDER BY id LIMIT ?`, jobID, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.JobEvent
	for rows.Next() {
		var e model.JobEvent
		var ts, data string
		if err := rows.Scan(&e.ID, &ts, &e.Level, &e.Stage, &e.Message, &data); err != nil {
			return nil, err
		}
		e.TS, _ = time.Parse(time.RFC3339Nano, ts)
		_ = json.Unmarshal([]byte(data), &e.Data)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---------- LLM profiles ----------

func (s *Store) ListProfiles() ([]model.LLMProfile, error) {
	rows, err := s.DB.Query(`SELECT id,name,base_url,api_key_enc,model,params_json,priority,enabled,fail_count,retry_count FROM llm_profiles ORDER BY priority DESC,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.LLMProfile
	for rows.Next() {
		var p model.LLMProfile
		var params string
		var enabled int
		if err := rows.Scan(&p.ID, &p.Name, &p.BaseURL, &p.APIKey, &p.Model, &params, &p.Priority, &enabled, &p.FailCount, &p.RetryCount); err != nil {
			return nil, err
		}
		p.Enabled = enabled == 1
		_ = json.Unmarshal([]byte(params), &p.Params)
		out = append(out, p)
	}
	return out, rows.Err()
}

// AddProfile inserts a BYOK LLM profile.
func (s *Store) AddProfile(p model.LLMProfile) (int64, error) {
	params, _ := json.Marshal(p.Params)
	enabled := 0
	if p.Enabled {
		enabled = 1
	}
	res, err := s.DB.Exec(`INSERT INTO llm_profiles(name,base_url,api_key_enc,model,params_json,priority,enabled,retry_count) VALUES(?,?,?,?,?,?,?,?)`,
		p.Name, p.BaseURL, p.APIKey, p.Model, string(params), p.Priority, enabled, p.RetryCount)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// DeleteArtifact removes a generated artifact so it can be regenerated.
func (s *Store) DeleteArtifact(bookID int64, typ string) error {
	_, err := s.DB.Exec(`DELETE FROM artifacts WHERE book_id=? AND type=?`, bookID, typ)
	return err
}

// UpdateProfile updates a BYOK profile's editable fields.
func (s *Store) UpdateProfile(p model.LLMProfile) error {
	params, _ := json.Marshal(p.Params)
	enabled := 0
	if p.Enabled {
		enabled = 1
	}
	_, err := s.DB.Exec(`UPDATE llm_profiles SET name=?,base_url=?,api_key_enc=?,model=?,params_json=?,priority=?,enabled=?,retry_count=? WHERE id=?`,
		p.Name, p.BaseURL, p.APIKey, p.Model, string(params), p.Priority, enabled, p.RetryCount, p.ID)
	return err
}

// DeleteProfile removes a BYOK profile.
func (s *Store) DeleteProfile(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM llm_profiles WHERE id=?`, id)
	return err
}

func (s *Store) BumpProfileFail(id int64) error {
	_, err := s.DB.Exec(`UPDATE llm_profiles SET fail_count=fail_count+1 WHERE id=?`, id)
	return err
}

func (s *Store) ResetProfileFail(id int64) error {
	_, err := s.DB.Exec(`UPDATE llm_profiles SET fail_count=0 WHERE id=?`, id)
	return err
}

// ---------- Settings ----------

func (s *Store) GetSetting(key string, fallback any) any {
	var raw string
	if err := s.DB.QueryRow(`SELECT value_json FROM settings WHERE key=?`, key).Scan(&raw); err != nil {
		return fallback
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return fallback
	}
	return v
}

func (s *Store) SetSetting(key string, value any) error {
	b, _ := json.Marshal(value)
	_, err := s.DB.Exec(`INSERT INTO settings(key,value_json) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, key, string(b))
	return err
}

// StatusCounts returns a short summary for CLI display.
func (s *Store) StatusCounts(bookID int64) (map[string]int, error) {
	rows, err := s.DB.Query(`SELECT status,COUNT(*) FROM chunks WHERE book_id=? GROUP BY status`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, fmt.Errorf("scan status: %w", err)
		}
		out[k] = n
	}
	return out, rows.Err()
}
