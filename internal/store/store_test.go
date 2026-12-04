package store

import (
	"path/filepath"
	"testing"
)

// Switching to one-chunk-per-chapter invalidates all old chunk offsets.
// The migration must drop derived chunks/facts once, keep artifacts, and
// must not keep firing on later openings.
func TestMigrateRebuildsChunksForChapterPlan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bookweave.db")

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO books(id,title,file_path,file_hash,char_count,chunk_count,status,created_at,updated_at) VALUES(1,'书','/tmp/book.txt','h',100,10,'done','','')`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO chunks(book_id,seq,chapter,text,status,created_at) VALUES(1,1,'第一章','旧分块','done','')`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO facts(book_id,kind,canonical_key,payload_json,first_chunk_id,updated_chunk_id,created_at,updated_at) VALUES(1,'character','甲','{}',1,1,'','')`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO aliases(book_id,alias,fact_id) VALUES(1,'甲',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO artifacts(book_id,type,title,payload_text,status,created_at,updated_at) VALUES(1,'prompt','提示词','内容','draft','','')`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`UPDATE settings SET value_json='"token-v1"' WHERE key='chunk_plan'`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	for table, want := range map[string]int{"chunks": 0, "facts": 0, "aliases": 0, "artifacts": 1} {
		var got int
		if err = s.DB.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s count = %d, want %d", table, got, want)
		}
	}
	var status string
	var chunkCount int
	if err = s.DB.QueryRow(`SELECT status,chunk_count FROM books WHERE id=1`).Scan(&status, &chunkCount); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || chunkCount != 0 {
		t.Fatalf("book status=%q chunk_count=%d, want pending/0", status, chunkCount)
	}
	var version string
	if err = s.DB.QueryRow(`SELECT value_json FROM settings WHERE key='chunk_plan'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != `"chapter-v1"` {
		t.Fatalf("chunk_plan = %s, want chapter-v1", version)
	}

	// A later open must not wipe chapters created after migration.
	if _, err = s.DB.Exec(`INSERT INTO chunks(book_id,seq,chapter,text,status,created_at) VALUES(1,1,'第一章','新分块','pending','')`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var chunks int
	if err = s.DB.QueryRow(`SELECT COUNT(*) FROM chunks`).Scan(&chunks); err != nil {
		t.Fatal(err)
	}
	if chunks != 1 {
		t.Fatalf("chunks after second open = %d, want 1", chunks)
	}
}
