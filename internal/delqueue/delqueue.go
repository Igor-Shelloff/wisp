package delqueue

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"wisp/internal/secure"
)

type Item struct {
	ID      string   `json:"id"`
	Scope   string   `json:"scope"`
	IDs     []string `json:"ids"`
	Targets []string `json:"targets"`
	Created int64    `json:"created"`
}

func (it Item) clone() Item {
	it.IDs = append([]string(nil), it.IDs...)
	it.Targets = append([]string(nil), it.Targets...)
	return it
}

type Queue struct {
	mu    sync.Mutex
	path  string
	items []Item
}

func New(path string) *Queue { return &Queue{path: path} }

func Load(path string) (*Queue, error) {
	q := New(path)
	data, err := secure.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return q, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, &q.items); err != nil {
		q.items = nil
	}
	return q, nil
}

func (q *Queue) saveLocked() error {
	data, err := json.Marshal(q.items)
	if err != nil {
		return err
	}
	return secure.WriteFile(q.path, data, 0o600)
}

func (q *Queue) Add(it Item) error {
	if len(it.IDs) == 0 || len(it.Targets) == 0 {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if it.Created == 0 {
		it.Created = time.Now().Unix()
	}
	q.items = append(q.items, it.clone())
	return q.saveLocked()
}

func (q *Queue) Pending() []Item {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Item, len(q.items))
	for i, it := range q.items {
		out[i] = it.clone()
	}
	return out
}

func (q *Queue) Done(itemID, target string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	kept := q.items[:0:0]
	for _, it := range q.items {
		if it.ID == itemID {
			var left []string
			for _, t := range it.Targets {
				if t != target {
					left = append(left, t)
				}
			}
			it.Targets = left
			if len(it.Targets) == 0 {
				continue
			}
		}
		kept = append(kept, it)
	}
	q.items = kept
	return q.saveLocked()
}

func (q *Queue) Prune(now time.Time, ttl time.Duration) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	cutoff := now.Add(-ttl).Unix()
	kept := q.items[:0:0]
	for _, it := range q.items {
		if it.Created >= cutoff {
			kept = append(kept, it)
		}
	}
	if len(kept) == len(q.items) {
		return nil
	}
	q.items = kept
	return q.saveLocked()
}
