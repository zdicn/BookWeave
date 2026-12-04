package naming

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestWorkTitle(t *testing.T) {
	cases := map[string]string{
		"100222_书名":          "书名",
		"123_标题":             "标题",
		"  42_ 带空格  ":        "带空格",
		"没有前缀":               "没有前缀",
		"1234567890123_超长前缀": "1234567890123_超长前缀", // >12 位不当作序号前缀，原样保留
		"abc_标题":             "abc_标题",
		"_下划线开头":             "_下划线开头",
	}
	for in, want := range cases {
		if got := WorkTitle(in); got != want {
			t.Errorf("WorkTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSafeDirAndFilename(t *testing.T) {
	bad := `书名:含/非法\字符*?<>|"结束`
	for _, fn := range []func(string) string{SafeDir, SafeFilename} {
		got := fn(bad)
		for _, ch := range `\/:*?"<>|` {
			if strings.ContainsRune(got, rune(ch)) {
				t.Errorf("%s left illegal char %q in %q", "safe name", ch, got)
			}
		}
	}
	if got := SafeDir("   "); got != "book" {
		t.Errorf("empty SafeDir = %q, want book", got)
	}
	if got := SafeFilename("   "); !strings.HasPrefix(got, "package-") {
		t.Errorf("empty SafeFilename = %q, want package- prefix", got)
	}
}

func TestSafeNameUnicodeTruncation(t *testing.T) {
	long := strings.Repeat("中", 100)
	got := SafeDir(long)
	if utf8.RuneCountInString(got) != 60 {
		t.Errorf("SafeDir truncated to %d runes, want 60", utf8.RuneCountInString(got))
	}
	if !utf8.ValidString(got) {
		t.Error("SafeDir produced invalid UTF-8")
	}
}
