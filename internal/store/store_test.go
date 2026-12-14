package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wisp/internal/secure"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	return New(filepath.Join(t.TempDir(), "messages.json"))
}

func ids(msgs []Message) string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.ID
	}
	return strings.Join(out, ",")
}

func TestSearchIgnoresCaseAndFindsFiles(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	s.Add(Message{ID: "1", PeerID: "p", Text: "Привет, мир", Timestamp: now})
	s.Add(Message{ID: "2", PeerID: "p", Text: "hello World", Timestamp: now})
	s.Add(Message{ID: "3", PeerID: "q", IsFile: true, FileName: "Отчёт.PDF", Timestamp: now})

	cases := []struct{ query, want string }{
		{"ПРИВЕТ", "1"},
		{"world", "2"},
		{"отчёт", "3"},
		{"zzz", ""},
		{"   ", ""},
	}
	for _, c := range cases {
		if got := ids(s.Search(c.query, 10)); got != c.want {
			t.Errorf("Search(%q) = %q, ожидали %q", c.query, got, c.want)
		}
	}
}

func TestSearchNewestFirstAndLimit(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	for _, id := range []string{"1", "2", "3", "4"} {
		s.Add(Message{ID: id, PeerID: "p", Text: "тест " + id, Timestamp: now})
	}
	if got := ids(s.Search("тест", 10)); got != "4,3,2,1" {
		t.Errorf("порядок %q, ожидали новые первыми: 4,3,2,1", got)
	}
	if got := ids(s.Search("тест", 2)); got != "4,3" {
		t.Errorf("с лимитом 2: %q, ожидали 4,3", got)
	}
	if s.Search("тест", 0) != nil {
		t.Error("при лимите 0 результат должен быть пустым")
	}
}

func TestPersistsAndRestoresUnread(t *testing.T) {
	path := filepath.Join(t.TempDir(), "messages.json")
	s := New(path)
	now := time.Now()
	s.Add(Message{ID: "1", PeerID: "p", Text: "от собеседника", Timestamp: now})
	s.Add(Message{ID: "2", PeerID: "p", FromMe: true, Text: "от меня", Timestamp: now})
	s.Add(Message{ID: "3", PeerID: "p", Text: "ещё", Timestamp: now, Read: true})

	again := New(path)
	if err := again.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(again.Messages("p")) != 3 {
		t.Fatalf("сообщений %d, ожидали 3", len(again.Messages("p")))
	}
	convs := again.Conversations()
	if len(convs) != 1 || convs[0].Unread != 1 {
		t.Fatalf("после перезапуска непрочитанных должно быть 1, получили %+v", convs)
	}
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Fatal("временный файл не должен оставаться после записи")
	}
}

func TestCorruptFileIsBackedUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "messages.json")
	os.WriteFile(path, []byte("{это не json"), 0o600)

	s := New(path)
	if err := s.Load(); err == nil {
		t.Fatal("повреждённый файл должен давать ошибку")
	}
	matches, _ := filepath.Glob(path + ".corrupt-*")
	if len(matches) != 1 {
		t.Fatalf("ожидали одну копию повреждённого файла, нашли %d", len(matches))
	}
}

func TestAddIfNewRejectsDuplicates(t *testing.T) {
	s := newTestStore(t)
	m := Message{ID: "same", PeerID: "p", Text: "привет", Timestamp: time.Now()}
	if added, err := s.AddIfNew(m); !added || err != nil {
		t.Fatalf("первое добавление: added=%v err=%v", added, err)
	}
	if added, _ := s.AddIfNew(m); added {
		t.Fatal("повторное сообщение с тем же id не должно добавляться")
	}
	if len(s.Messages("p")) != 1 {
		t.Fatal("в истории должно остаться одно сообщение")
	}
	s.DeleteConversation("p")
	if s.HasMessage("same") {
		t.Fatal("после удаления диалога id должен освободиться")
	}
}

func TestReceivedFilePathsSkipsSentFiles(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	s.Add(Message{ID: "1", PeerID: "p", IsFile: true, FilePath: "C:/Downloads/Wisp/a.pdf", Timestamp: now})
	s.Add(Message{ID: "2", PeerID: "p", FromMe: true, IsFile: true, FilePath: "C:/Users/me/Documents/мой.docx", Timestamp: now})
	s.Add(Message{ID: "3", PeerID: "p", Text: "просто текст", Timestamp: now})

	got := s.ReceivedFilePaths()
	if len(got) != 1 || got[0] != "C:/Downloads/Wisp/a.pdf" {
		t.Fatalf("получили %v: отправленные вами файлы и текст в список попадать не должны", got)
	}
}

type xorProtector struct{ reject bool }

func (xorProtector) Enabled() bool { return true }
func (p xorProtector) Protect(d []byte) ([]byte, error) {
	out := make([]byte, len(d))
	for i, b := range d {
		out[i] = b ^ 0x33
	}
	return out, nil
}
func (p xorProtector) Unprotect(d []byte) ([]byte, error) {
	if p.reject {
		return nil, errors.New("wrong user")
	}
	return p.Protect(d)
}

func TestHistoryIsEncryptedOnDisk(t *testing.T) {
	defer secure.SetProtector(xorProtector{})()
	path := filepath.Join(t.TempDir(), "messages.json")
	s := New(path)
	s.Add(Message{ID: "1", PeerID: "p", Text: "совершенно секретно", Timestamp: time.Now()})

	raw, _ := os.ReadFile(New(path).databasePath())
	if strings.Contains(string(raw), "секретно") {
		t.Fatal("история не должна лежать на диске открытым текстом")
	}
	again := New(path)
	if err := again.Load(); err != nil || len(again.Messages("p")) != 1 {
		t.Fatalf("история должна читаться: %v", err)
	}
}

func TestUnreadableHistoryIsNeverOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "messages.json")
	restore := secure.SetProtector(xorProtector{})
	New(path).Add(Message{ID: "1", PeerID: "p", Text: "важное", Timestamp: time.Now()})
	restore()
	before, _ := os.ReadFile(New(path).databasePath())

	defer secure.SetProtector(xorProtector{reject: true})()
	s := New(path)
	if err := s.Load(); !errors.Is(err, secure.ErrCannotDecrypt) {
		t.Fatalf("ожидали ErrCannotDecrypt, получили %v", err)
	}
	if err := s.Add(Message{ID: "2", PeerID: "p", Text: "новое", Timestamp: time.Now()}); err == nil {
		t.Fatal("запись в нечитаемую историю должна отклоняться")
	}
	after, _ := os.ReadFile(New(path).databasePath())
	if string(before) != string(after) {
		t.Fatal("нечитаемый файл истории нельзя перезаписывать")
	}
}
