package store

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
	"wisp/internal/secure"
)

func TestMigrationAndPagination(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "messages.json")
	if err := secure.WriteFile(path, []byte(`[{"id":"a","peer_id":"p","text":"old"},{"id":"b","peer_id":"p"},{"id":"c","peer_id":"p"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := secure.WriteFile(filepath.Join(dir, "tombstones.json"), []byte(`[{"id":"gone","at":2147483647}]`), 0600); err != nil {
		t.Fatal(err)
	}
	s := New(path)
	if err := s.Load(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Tombstone("gone"); !ok {
		t.Fatal("missing migrated tombstone")
	}
	ms, more, err := s.Page("p", "", 2)
	if err != nil || !more || ids(ms) != "b,c" {
		t.Fatalf("first page %v, %v", ms, more)
	}
	ms, more, err = s.Page("p", "b", 2)
	if err != nil || more || ids(ms) != "a" {
		t.Fatal("invalid earlier page")
	}
	if _, err := s.DeleteMessages([]string{"b"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	next := New(path)
	if err := next.Load(); err != nil {
		t.Fatal(err)
	}
	if ids(next.Messages("p")) != "a,c" {
		t.Fatal("migration repeated after restart")
	}
}
func TestSnapshotSurvivesRestartAndSourceRemoval(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "messages.json")
	file := filepath.Join(dir, "report.txt")
	body := bytes.Repeat([]byte("private attachment"), 40000)
	if err := os.WriteFile(file, body, 0600); err != nil {
		t.Fatal(err)
	}
	s := New(path)
	m := Message{ID: "file", PeerID: "bob", FromMe: true, IsFile: true, Pending: true, FilePath: file, FileName: "report.txt"}
	if err := s.QueueFile(m, 1); err == nil || s.HasMessage(m.ID) {
		t.Fatal("failed snapshot created outbox entry")
	}
	if err := s.QueueFile(m, 1<<20); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	s = New(path)
	if err := s.Load(); err != nil {
		t.Fatal(err)
	}
	ms := s.GetPending()
	if len(ms) != 1 {
		t.Fatal("outbox missing")
	}
	f, size, err := s.OpenAttachment(ms[0])
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	f.Close()
	if err != nil || size != int64(len(body)) || !bytes.Equal(got, body) {
		t.Fatalf("incomplete snapshot: %v", err)
	}
	if _, err := s.DeleteMessages([]string{m.ID}, ""); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM attachment_chunks").Scan(&count); err != nil || count != 0 {
		t.Fatal("orphaned snapshot")
	}
}
