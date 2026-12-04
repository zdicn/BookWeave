// Package model defines the core data structures of BookWeave.
package model

import "time"

// Book is one imported novel file.
type Book struct {
	ID         int64     `json:"id"`
	Title      string    `json:"title"`
	FilePath   string    `json:"file_path"`
	FileHash   string    `json:"file_hash"`
	CharCount  int       `json:"char_count"`
	ChunkCount int       `json:"chunk_count"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Chunk is one analysis unit cut from a book.
type Chunk struct {
	ID          int64     `json:"id"`
	BookID      int64     `json:"book_id"`
	Seq         int       `json:"seq"`
	CharStart   int       `json:"char_start"`
	CharEnd     int       `json:"char_end"`
	TokenEst    int       `json:"token_est"`
	Chapter     string    `json:"chapter"`
	OverlapPrev int       `json:"overlap_prev"`
	Status      string    `json:"status"`
	Retries     int       `json:"retries"`
	Summary     string    `json:"summary"`
	Error       string    `json:"error"`
	Text        string    `json:"text,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Fact is one extracted structured fact.
type Fact struct {
	ID             int64          `json:"id"`
	BookID         int64          `json:"book_id"`
	Kind           string         `json:"kind"` // character / relation / event / setting / special
	CanonicalKey   string         `json:"canonical_key"`
	Aliases        []string       `json:"aliases"`
	Payload        map[string]any `json:"payload"`
	Evidence       []Evidence     `json:"evidence"`
	Status         string         `json:"status"` // active / superseded / conflict / pending
	Confidence     float64        `json:"confidence"`
	FirstChunkID   int64          `json:"first_chunk_id"`
	UpdatedChunkID int64          `json:"updated_chunk_id"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// Evidence links a fact back to a source chunk.
type Evidence struct {
	ChunkID int64  `json:"chunk_id"`
	Chapter string `json:"chapter"`
	Quote   string `json:"quote"`
}

// Artifact is a generated product (brief / prompt / worldbook / landing / package).
type Artifact struct {
	ID          int64          `json:"id"`
	BookID      int64          `json:"book_id"`
	Type        string         `json:"type"`
	Title       string         `json:"title"`
	PayloadText string         `json:"payload_text,omitempty"`
	Payload     map[string]any `json:"payload,omitempty"`
	Status      string         `json:"status"`
	SourceRefs  []int64        `json:"source_refs,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// LLMProfile is a BYOK connection config.
type LLMProfile struct {
	ID         int64          `json:"id"`
	Name       string         `json:"name"`
	BaseURL    string         `json:"base_url"`
	APIKey     string         `json:"api_key"`
	Model      string         `json:"model"`
	Params     map[string]any `json:"params"`
	Priority   int            `json:"priority"`
	Enabled    bool           `json:"enabled"`
	RetryCount int            `json:"retry_count"`
	FailCount  int            `json:"fail_count"`
}

// Job is one analysis run bound to a set of books.
type Job struct {
	ID                 int64          `json:"id"`
	Type               string         `json:"type"`
	BookIDs            []int64        `json:"book_ids"`
	ProfileIDs         []int64        `json:"profile_ids"`
	Settings           map[string]any `json:"settings"`
	Status             string         `json:"status"`
	CurrentBookID      int64          `json:"current_book_id"`
	CurrentChunkSeq    int            `json:"current_chunk_seq"`
	ProcessedChunks    int            `json:"processed_chunks"`
	TotalChunks        int            `json:"total_chunks"`
	ProcessedArtifacts int            `json:"processed_artifacts"`
	TotalArtifacts     int            `json:"total_artifacts"`
	CreatedAt          time.Time      `json:"created_at"`
	StartedAt          *time.Time     `json:"started_at,omitempty"`
	FinishedAt         *time.Time     `json:"finished_at,omitempty"`
}

// BookProgress reports the per-book progress inside one job.
type BookProgress struct {
	BookID       int64           `json:"book_id"`
	Title        string          `json:"title"`
	Status       string          `json:"status"`
	TotalChunks  int             `json:"total_chunks"`
	DoneChunks   int             `json:"done_chunks"`
	FailedChunks int             `json:"failed_chunks"`
	ChunkPct     int             `json:"chunk_pct"`
	Products     map[string]bool `json:"products"`
	PackagePath  string          `json:"package_path,omitempty"`
}

// JobEvent is a persisted progress event.
type JobEvent struct {
	ID      int64          `json:"id"`
	JobID   int64          `json:"job_id"`
	TS      time.Time      `json:"ts"`
	Level   string         `json:"level"`
	Stage   string         `json:"stage"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data,omitempty"`
}

// Fact kinds.
const (
	KindCharacter = "character"
	KindRelation  = "relation"
	KindEvent     = "event"
	KindSetting   = "setting"
	KindSpecial   = "special"
)

var AllKinds = []string{KindCharacter, KindRelation, KindEvent, KindSetting, KindSpecial}

// Status values.
const (
	StatusPending     = "pending"
	StatusProcessing  = "processing"
	StatusDone        = "done"
	StatusFailed      = "failed"
	StatusSkipped     = "skipped"
	StatusActive      = "active"
	StatusSuperseded  = "superseded"
	StatusConflict    = "conflict"
	StatusInterrupted = "interrupted"
)
