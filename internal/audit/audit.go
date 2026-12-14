package audit

import (
	"encoding/json"
	"sync"
	"time"

	"wisp/internal/secure"
)

const maxEvents = 500

type Event struct {
	Time     time.Time `json:"time"`
	Kind     string    `json:"kind"`
	PeerID   string    `json:"peerId"`
	PeerName string    `json:"peerName"`
}

type Log struct {
	mu     sync.Mutex
	path   string
	events []Event
}

func Open(path string) *Log {
	l := &Log{path: path}
	if data, err := secure.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &l.events)
	}
	return l
}

func (l *Log) Add(e Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	l.events = append(l.events, e)
	if len(l.events) > maxEvents {
		l.events = l.events[len(l.events)-maxEvents:]
	}
	l.saveLocked()
}

func (l *Log) List() []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Event, len(l.events))
	for i, e := range l.events {
		out[len(l.events)-1-i] = e
	}
	return out
}

func (l *Log) saveLocked() {
	data, err := json.MarshalIndent(l.events, "", "  ")
	if err != nil {
		return
	}
	_ = secure.WriteFile(l.path, data, 0o600)
}
