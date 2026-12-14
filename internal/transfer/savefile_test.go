package transfer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveFileUsesSafeUniqueNames(t *testing.T) {
	dir := t.TempDir()
	p1, err := saveFileIn(dir, "../../отчёт.pdf", []byte("первый"))
	if err != nil {
		t.Fatal(err)
	}
	p2, err := saveFileIn(dir, "отчёт.pdf", []byte("второй"))
	if err != nil {
		t.Fatal(err)
	}
	if p1 == p2 {
		t.Fatal("файлы с одинаковым именем не должны затирать друг друга")
	}
	if filepath.Dir(p1) != dir || filepath.Dir(p2) != dir {
		t.Fatalf("файлы должны лежать прямо в папке: %s, %s", p1, p2)
	}
	if got, _ := os.ReadFile(p1); string(got) != "первый" {
		t.Fatalf("содержимое первого файла: %q", got)
	}
}
