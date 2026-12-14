package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSetUndeliveredDrivesPending(t *testing.T) {
	path := filepath.Join(t.TempDir(), "messages.json")
	s := New(path)
	if err := s.Load(); err != nil {
		t.Fatal(err)
	}
	msg := Message{ID: "m1", PeerID: "g:group-1", FromMe: true, Text: "привет", Timestamp: time.Now(),
		Pending: true, Author: "me", AuthorName: "Я", Undelivered: []string{"bob", "carol"}}
	if err := s.Add(msg); err != nil {
		t.Fatal(err)
	}

	if err := s.SetUndelivered("m1", []string{"carol"}); err != nil {
		t.Fatal(err)
	}
	got, ok := s.GetMessage("m1")
	if !ok || !got.Pending || len(got.Undelivered) != 1 || got.Undelivered[0] != "carol" {
		t.Fatalf("после доставки Бобу: %+v", got)
	}
	if err := s.SetUndelivered("m1", nil); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetMessage("m1")
	if got.Pending || len(got.Undelivered) != 0 {
		t.Fatalf("всем доставлено, сообщение больше не должно быть в очереди: %+v", got)
	}

	again := New(path)
	if err := again.Load(); err != nil {
		t.Fatal(err)
	}
	m, ok := again.GetMessage("m1")
	if !ok || m.Author != "me" || m.AuthorName != "Я" || m.Pending {
		t.Fatalf("после перезагрузки: %+v", m)
	}
	if len(again.GetPending()) != 0 {
		t.Fatal("доставленное сообщение не должно попадать в очередь отправки")
	}
}

func TestGetMessageReturnsIndependentCopy(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "messages.json"))
	_ = s.Load()
	_ = s.Add(Message{ID: "m2", PeerID: "g:x", FromMe: true, Timestamp: time.Now(), Pending: true, Undelivered: []string{"a", "b"}})
	m, _ := s.GetMessage("m2")
	m.Undelivered[0] = "ПОДМЕНА"
	again, _ := s.GetMessage("m2")
	if again.Undelivered[0] != "a" {
		t.Fatal("GetMessage должен возвращать независимую копию")
	}
}
