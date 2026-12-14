package audit

import (
	"path/filepath"
	"strconv"
	"testing"
)

func TestAddListAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.json")
	l := Open(path)
	l.Add(Event{Kind: "new_contact", PeerID: "a", PeerName: "A"})
	l.Add(Event{Kind: "key_changed", PeerID: "a", PeerName: "A"})

	check := func(l *Log) {
		t.Helper()
		got := l.List()
		if len(got) != 2 || got[0].Kind != "key_changed" || got[1].Kind != "new_contact" {
			t.Fatalf("ожидали два события, новые первыми, получили %+v", got)
		}
		if got[0].Time.IsZero() {
			t.Fatal("время события должно проставляться автоматически")
		}
	}
	check(l)
	check(Open(path))
}

func TestLogIsCapped(t *testing.T) {
	l := Open(filepath.Join(t.TempDir(), "log.json"))
	for i := 0; i < maxEvents+100; i++ {
		l.Add(Event{Kind: "e" + strconv.Itoa(i)})
	}
	got := l.List()
	if len(got) != maxEvents {
		t.Fatalf("записей %d, ожидали не больше %d", len(got), maxEvents)
	}
	if got[0].Kind != "e"+strconv.Itoa(maxEvents+99) {
		t.Fatalf("первой должна быть самая новая запись, получили %q", got[0].Kind)
	}
}
