// Package naming provides consistent, filesystem-safe names for books and artifacts.
package naming

import (
	"fmt"
	"strings"
	"time"
)

var unsafeChars = strings.NewReplacer(
	"\\", "_", "/", "_", ":", "_", "*", "_", "?", "_",
	"\"", "_", "<", "_", ">", "_", "|", "_",
)

// WorkTitle strips a common numeric import prefix (e.g. "100222_书名") so
// artifacts are named by the actual work title rather than the import index.
func WorkTitle(title string) string {
	s := strings.TrimSpace(title)
	if i := strings.Index(s, "_"); i > 0 && i <= 12 && strings.Trim(s[:i], "0123456789") == "" {
		s = strings.TrimSpace(s[i+1:])
	}
	return s
}

// SafeDir returns a safe directory name for a book. Keeps Chinese intact by
// truncating on runes rather than bytes.
func SafeDir(title string) string {
	s := unsafeChars.Replace(WorkTitle(title))
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 60 {
		s = strings.TrimSpace(string(r[:60]))
	}
	if s == "" {
		s = "book"
	}
	return s
}

// SafeFilename returns a safe file name for an artifact. Empty names fall back
// to a timestamped placeholder.
func SafeFilename(title string) string {
	s := unsafeChars.Replace(WorkTitle(title))
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 60 {
		s = strings.TrimSpace(string(r[:60]))
	}
	if s == "" {
		s = fmt.Sprintf("package-%d", time.Now().Unix())
	}
	return s
}
