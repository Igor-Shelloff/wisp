package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryAndLocalSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	s := New(path)
	for _, m := range []Message{
		{ID: "1", PeerID: "g", Author: "sender", Text: "hello", Timestamp: time.Unix(1, 0)},
		{ID: "2", PeerID: "g", Author: "sender", FileName: "photo.png", IsFile: true, Timestamp: time.Unix(2, 0)},
		{ID: "3", PeerID: "g", FromMe: true, Text: "world", Timestamp: time.Unix(3, 0)},
	} {
		if err := s.Add(m); err != nil {
			t.Fatal(err)
		}
	}
	if s.FirstUnread("g") != "1" {
		t.Fatal("first unread")
	}
	s.MarkRead("g")
	if s.FirstUnread("g") != "" {
		t.Fatal("read")
	}
	if got := s.SearchFiltered(Filter{Files: true, Author: "sender", Query: "PNG", Since: 2, Until: 3}, 10); len(got) != 1 || got[0].ID != "2" {
		t.Fatal(got)
	}
	if got := s.SearchFiltered(Filter{Author: "me", Until: 3}, 10); len(got) != 0 {
		t.Fatal(got)
	}
	if err := s.SavePreferences("x", Preferences{Pin: "2"}); err == nil {
		t.Fatal("cross-chat pin")
	}
	if err := s.SavePreferences("g", Preferences{Pin: "2", Notifications: "mentions"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAckState("1", "queued"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = New(path)
	defer s.Close()
	if p, err := s.Preferences("g"); err != nil || p.Pin != "2" || p.Notifications != "mentions" {
		t.Fatal(p, err)
	}
	if pending := s.GetPending(); len(pending) != 1 || pending[0].ID != "1" {
		t.Fatal(pending)
	}
	if err := s.SetAckState("1", "sent"); err != nil || len(s.GetPending()) != 0 {
		t.Fatal(err)
	}
	if _, err := s.DeleteMessages([]string{"2"}, ""); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Preferences("g"); err != nil || p.Pin != "" {
		t.Fatal(p, err)
	}
}
