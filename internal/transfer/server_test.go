package transfer

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"отчёт 2026.pdf":      "отчёт 2026.pdf",
		"../../Windows/a.exe": "a.exe",
		`..\..\evil.dll`:      "evil.dll",
		"file.txt:stream":     "file.txt_stream",
		"a<b>c?.txt":          "a_b_c_.txt",
		"CON":                 "_CON",
		"nul.txt":             "_nul.txt",
		"  name. ":            "name",
		"":                    "",
		"..":                  "",
		"/":                   "",
	}
	for in, want := range cases {
		if got := sanitizeName(in); got != want {
			t.Errorf("sanitizeName(%q) = %q, ожидали %q", in, got, want)
		}
	}
	if long := sanitizeName(strings.Repeat("я", 300) + ".txt"); len([]rune(long)) > 150 {
		t.Errorf("слишком длинное имя: %d символов", len([]rune(long)))
	}
}

func TestIsInSaveDir(t *testing.T) {
	dir := DefaultSaveDir()
	yes := []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "отчёт (1).pdf")}
	no := []string{
		"",
		filepath.Join(dir, "sub", "a.txt"),
		filepath.Join(filepath.Dir(dir), "a.txt"),
		filepath.Join(dir, "..", "a.txt"),
		filepath.Join(filepath.Dir(dir), "Wisp2", "a.txt"),
		"a.txt",
	}
	for _, p := range yes {
		if !IsInSaveDir(p) {
			t.Errorf("%q должен считаться полученным файлом", p)
		}
	}
	for _, p := range no {
		if IsInSaveDir(p) {
			t.Errorf("%q не должен считаться полученным файлом", p)
		}
	}
}
