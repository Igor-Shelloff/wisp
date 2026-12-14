package store

import (
	"path/filepath"
	"testing"
	"time"
)

func newDeleteTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "messages.json")
	s := New(path)
	if err := s.Load(); err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestDeleteMessagesRemovesAndFixesUnread(t *testing.T) {
	s, _ := newDeleteTestStore(t)
	now := time.Now()
	_ = s.Add(Message{ID: "m1", PeerID: "bob", FromMe: true, Text: "я", Timestamp: now})
	_ = s.Add(Message{ID: "m2", PeerID: "bob", Text: "он1", Timestamp: now})
	_ = s.Add(Message{ID: "m3", PeerID: "bob", Text: "он2", Timestamp: now})
	_ = s.Add(Message{ID: "m4", PeerID: "carol", Text: "другой чат", Timestamp: now})

	removed, err := s.DeleteMessages([]string{"m2", "m1", "нет-такого"}, "")
	if err != nil || len(removed) != 2 {
		t.Fatalf("удалено %d, %v", len(removed), err)
	}
	if got := s.Messages("bob"); len(got) != 1 || got[0].ID != "m3" {
		t.Fatalf("в беседе должно остаться одно сообщение: %+v", got)
	}
	if len(s.Messages("carol")) != 1 {
		t.Fatal("чужая беседа не должна затрагиваться")
	}

	for _, c := range s.Conversations() {
		if c.PeerID == "bob" && c.Unread != 1 {
			t.Fatalf("непрочитанных должно быть 1, получили %d", c.Unread)
		}
	}
	if s.HasMessage("m2") {
		t.Fatal("удалённое сообщение не должно числиться в индексе")
	}
}

func TestTombstoneBlocksLateCopyAndSurvivesRestart(t *testing.T) {
	s, path := newDeleteTestStore(t)
	_ = s.Add(Message{ID: "m1", PeerID: "bob", Text: "x", Timestamp: time.Now()})
	_, _ = s.DeleteMessages([]string{"m1"}, "bob")

	tomb, ok := s.Tombstone("m1")
	if !ok || tomb.By != "bob" {
		t.Fatalf("надгробие не создано: %+v %v", tomb, ok)
	}

	if err := s.AddTombstones([]Tombstone{{ID: "future", By: "bob"}}); err != nil {
		t.Fatal(err)
	}

	again := New(path)
	if err := again.Load(); err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Tombstone("m1"); !ok {
		t.Fatal("надгробие должно пережить перезапуск")
	}
	if t2, ok := again.Tombstone("future"); !ok || t2.By != "bob" {
		t.Fatalf("надгробие для будущего сообщения: %+v %v", t2, ok)
	}
}

func TestOldTombstonesAreDroppedOnLoad(t *testing.T) {
	s, path := newDeleteTestStore(t)
	old := time.Now().Add(-40 * 24 * time.Hour).Unix()
	_ = s.AddTombstones([]Tombstone{{ID: "old", At: old}, {ID: "fresh", At: time.Now().Unix()}})
	again := New(path)
	_ = again.Load()
	if _, ok := again.Tombstone("old"); ok {
		t.Error("надгробие старше 35 дней должно исчезнуть")
	}
	if _, ok := again.Tombstone("fresh"); !ok {
		t.Error("свежее надгробие должно остаться")
	}
}

func TestDeleteConversationLeavesTombstones(t *testing.T) {
	s, _ := newDeleteTestStore(t)
	_ = s.Add(Message{ID: "m1", PeerID: "bob", Text: "x", Timestamp: time.Now()})
	_ = s.Add(Message{ID: "m2", PeerID: "carol", Text: "y", Timestamp: time.Now()})
	if err := s.DeleteConversation("bob"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Tombstone("m1"); !ok {
		t.Fatal("после удаления беседы запоздавшая копия не должна возвращаться")
	}
	if _, ok := s.Tombstone("m2"); ok {
		t.Fatal("сообщения другой беседы затрагиваться не должны")
	}
}

func TestScrubRepliesHidesQuotedText(t *testing.T) {
	s, _ := newDeleteTestStore(t)
	_ = s.Add(Message{ID: "m1", PeerID: "bob", Text: "секрет", Timestamp: time.Now()})
	_ = s.Add(Message{ID: "m2", PeerID: "bob", FromMe: true, Text: "ответ", ReplyToID: "m1", ReplyToText: "секрет", Timestamp: time.Now()})
	_ = s.Add(Message{ID: "m3", PeerID: "carol", Text: "ответ там", ReplyToID: "m1", ReplyToText: "секрет", Timestamp: time.Now()})

	changed := s.ScrubReplies("bob", map[string]bool{"m1": true}, "@deleted")
	if len(changed) != 1 || changed[0].ID != "m2" || changed[0].ReplyToText != "@deleted" {
		t.Fatalf("изменённые ответы: %+v", changed)
	}
	if m, _ := s.GetMessage("m3"); m.ReplyToText != "секрет" {
		t.Fatal("ответы в других беседах трогать нельзя")
	}
	if again := s.ScrubReplies("bob", map[string]bool{"m1": true}, "@deleted"); len(again) != 0 {
		t.Fatal("повторная очистка не должна менять уже очищенное")
	}
}
