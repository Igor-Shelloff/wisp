package delqueue

import (
	"path/filepath"
	"testing"
	"time"
)

func TestQueueDeliversPerTargetAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "delete_queue.json")
	q, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Add(Item{ID: "i1", Scope: "g1", IDs: []string{"m1", "m2"}, Targets: []string{"bob", "carol"}}); err != nil {
		t.Fatal(err)
	}
	if err := q.Add(Item{ID: "empty", Scope: "", IDs: nil, Targets: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if len(q.Pending()) != 1 {
		t.Fatalf("пустая просьба не должна попадать в очередь: %+v", q.Pending())
	}

	again, _ := Load(path)
	if p := again.Pending(); len(p) != 1 || len(p[0].Targets) != 2 {
		t.Fatalf("очередь не сохранилась: %+v", p)
	}

	if err := again.Done("i1", "bob"); err != nil {
		t.Fatal(err)
	}
	if p := again.Pending(); len(p) != 1 || len(p[0].Targets) != 1 || p[0].Targets[0] != "carol" {
		t.Fatalf("после доставки Бобу: %+v", p)
	}

	_ = again.Done("i1", "carol")
	if len(again.Pending()) != 0 {
		t.Fatal("доставленная всем просьба должна уйти из очереди")
	}
}

func TestPendingReturnsCopies(t *testing.T) {
	q := New(filepath.Join(t.TempDir(), "q.json"))
	_ = q.Add(Item{ID: "i1", IDs: []string{"m1"}, Targets: []string{"bob"}})
	p := q.Pending()
	p[0].IDs[0] = "ПОДМЕНА"
	p[0].Targets[0] = "x"
	if q2 := q.Pending(); q2[0].IDs[0] != "m1" || q2[0].Targets[0] != "bob" {
		t.Fatal("Pending должен возвращать независимые копии")
	}
}

func TestPruneDropsOldRequests(t *testing.T) {
	q := New(filepath.Join(t.TempDir(), "q.json"))
	now := time.Now()
	_ = q.Add(Item{ID: "old", IDs: []string{"m1"}, Targets: []string{"bob"}, Created: now.Add(-40 * 24 * time.Hour).Unix()})
	_ = q.Add(Item{ID: "new", IDs: []string{"m2"}, Targets: []string{"bob"}, Created: now.Unix()})
	if err := q.Prune(now, 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if p := q.Pending(); len(p) != 1 || p[0].ID != "new" {
		t.Fatalf("после очистки должна остаться только свежая просьба: %+v", p)
	}
}
