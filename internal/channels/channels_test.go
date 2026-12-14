package channels

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

type person struct {
	id   string
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
}

func newPerson(t *testing.T, id string) person {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return person{id: id, priv: priv, pub: pub}
}

func (p person) member() Member {
	return Member{ID: p.id, Name: "Имя-" + p.id, Pub: base64.StdEncoding.EncodeToString(p.pub)}
}

const cid = "channel-0001-aaaa"

func create(admin person) Record {
	r := Record{ID: cid, Name: "Новости", Version: 1}
	r.Grant = NewGrant(cid, 1, admin.member(), admin.priv)
	r.Sign(ByAdmin, admin.priv)
	return r
}

func adminTransfer(prev Record, admin, to person) Record {
	r := prev.Clone()
	r.Grant = NewGrant(cid, prev.Epoch()+1, to.member(), admin.priv)
	r.Version = prev.Version + 1
	r.Sign(ByAdmin, admin.priv)
	return r
}

func TestAdminCreatedChannelVerifies(t *testing.T) {
	admin := newPerson(t, "admin")
	r := create(admin)
	if err := r.Verify(admin.pub); err != nil {
		t.Fatalf("верный канал отвергнут: %v", err)
	}
	if r.Owner().ID != "admin" || r.Epoch() != 1 || !r.IsPublisher("admin") || r.IsPublisher("bob") {
		t.Fatalf("владелец/издатели определены неверно: %+v", r)
	}
	if _, ok := r.Publisher("admin"); !ok {
		t.Fatal("владелец должен находиться среди издателей")
	}
}

func TestChannelNotCreatedByAdminIsRejected(t *testing.T) {
	admin, mallory := newPerson(t, "admin"), newPerson(t, "mallory")

	r := Record{ID: cid, Name: "Фальшивые новости", Version: 1}
	r.Grant = NewGrant(cid, 1, mallory.member(), mallory.priv)
	r.Sign(ByAdmin, mallory.priv)
	if err := r.Verify(admin.pub); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("канал не от администратора: ожидали ErrBadSignature, получили %v", err)
	}
}

func TestOwnerCanEditButNotDisbandNorTransfer(t *testing.T) {
	admin, smm, editor := newPerson(t, "admin"), newPerson(t, "smm"), newPerson(t, "editor")
	r := adminTransfer(create(admin), admin, smm)

	r2 := r.Clone()
	r2.Name = "Новости компании"
	r2.Editors = []Member{editor.member()}
	r2.Version++
	r2.Sign(ByOwner, smm.priv)
	if err := r2.Verify(admin.pub); err != nil {
		t.Fatalf("правка владельца отвергнута: %v", err)
	}
	if !r2.IsPublisher("editor") || !r2.IsPublisher("smm") {
		t.Fatal("владелец и редактор должны быть издателями")
	}

	r3 := r2.Clone()
	r3.Disbanded = true
	r3.Version++
	r3.Sign(ByOwner, smm.priv)
	if err := r3.Verify(admin.pub); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("удаление владельцем: ожидали ErrNotAllowed, получили %v", err)
	}
	r3.Sign(ByAdmin, admin.priv)
	if err := r3.Verify(admin.pub); err != nil {
		t.Fatalf("удаление администратором отвергнуто: %v", err)
	}

	r4 := r2.Clone()
	r4.Grant = NewGrant(cid, r2.Epoch()+1, editor.member(), smm.priv)
	r4.Version++
	r4.Sign(ByOwner, smm.priv)
	if err := r4.Verify(admin.pub); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("передача управления владельцем: ожидали ErrBadSignature, получили %v", err)
	}

	r5 := r2.Clone()
	r5.Grant.OwnerID = "editor"
	r5.Grant.OwnerPub = base64.StdEncoding.EncodeToString(editor.pub)
	r5.Sign(ByOwner, editor.priv)
	if err := r5.Verify(admin.pub); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("подмена владельца: ожидали ErrBadSignature, получили %v", err)
	}

	r6 := r2.Clone()
	r6.Version++
	r6.Sign(ByOwner, editor.priv)
	if err := r6.Verify(admin.pub); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("запись, подписанная редактором: ожидали ErrBadSignature, получили %v", err)
	}
}

func TestStructuralLimits(t *testing.T) {
	admin := newPerson(t, "admin")
	cases := map[string]func(r *Record){
		"пустое название":           func(r *Record) { r.Name = "  " },
		"длинное название":          func(r *Record) { r.Name = strings.Repeat("я", MaxNameRunes+1) },
		"плохой идентификатор":      func(r *Record) { r.ID = "../x" },
		"нулевая версия":            func(r *Record) { r.Version = 0 },
		"редактор-дубликат":         func(r *Record) { m := newPerson(t, "e").member(); r.Editors = []Member{m, m} },
		"владелец среди редакторов": func(r *Record) { r.Editors = []Member{admin.member()} },
	}
	for name, mut := range cases {
		r := create(admin)
		mut(&r)
		r.Sign(ByAdmin, admin.priv)
		if err := r.Verify(admin.pub); err == nil {
			t.Errorf("%s: запись должна отвергаться", name)
		}
	}
	r := create(admin)
	for i := 0; i <= MaxEditors; i++ {
		r.Editors = append(r.Editors, newPerson(t, "ed"+strings.Repeat("x", i)).member())
	}
	r.Sign(ByAdmin, admin.priv)
	if err := r.Verify(admin.pub); err == nil {
		t.Errorf("%d редакторов (максимум %d) должны отвергаться", len(r.Editors), MaxEditors)
	}
}

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Load(filepath.Join(t.TempDir(), "channels.json"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestApplyOrderingAndRollback(t *testing.T) {
	admin, smm, deputy := newPerson(t, "admin"), newPerson(t, "smm"), newPerson(t, "deputy")
	s := newStore(t)

	r1 := create(admin)
	if out, err := s.Apply(r1, admin.pub); err != nil || out != Created {
		t.Fatalf("создание: %v %v", out, err)
	}
	if out, _ := s.Apply(r1, admin.pub); out != Ignored {
		t.Errorf("повтор той же версии игнорируется, получили %v", out)
	}

	r2 := adminTransfer(r1, admin, smm)
	if out, _ := s.Apply(r2, admin.pub); out != Updated {
		t.Fatalf("передача управления: %v", out)
	}

	old := r1.Clone()
	old.Name = "Откат"
	old.Version = 99
	old.Sign(ByAdmin, admin.priv)
	if out, _ := s.Apply(old, admin.pub); out != Ignored {
		t.Errorf("запись прежней эпохи должна игнорироваться, получили %v", out)
	}

	r3 := r2.Clone()
	r3.Name = "Новости SMM"
	r3.Version++
	r3.Sign(ByOwner, smm.priv)
	if out, _ := s.Apply(r3, admin.pub); out != Updated {
		t.Fatalf("правка владельца: %v", out)
	}
	if out, _ := s.Apply(r2, admin.pub); out != Ignored {
		t.Errorf("откат версии: ожидали Ignored, получили %v", out)
	}

	r4 := adminTransfer(r3, admin, deputy)
	if out, _ := s.Apply(r4, admin.pub); out != Updated {
		t.Fatalf("переназначение администратором: %v", out)
	}
	if e, _ := s.Get(cid); e.Record.Owner().ID != "deputy" || e.Record.Epoch() != 3 {
		t.Fatalf("после переназначения: %+v", e.Record.Grant)
	}

	ex := r3.Clone()
	ex.Version = 500
	ex.Editors = []Member{smm.member()}
	ex.Sign(ByOwner, smm.priv)
	if out, _ := s.Apply(ex, admin.pub); out != Ignored {
		t.Errorf("запись бывшего владельца должна игнорироваться, получили %v", out)
	}
}

func TestApplyTwoGrantsInOneEpochKeepsFirst(t *testing.T) {
	admin, smm, other := newPerson(t, "admin"), newPerson(t, "smm"), newPerson(t, "other")
	s := newStore(t)
	base := create(admin)
	s.Apply(base, admin.pub)

	a := adminTransfer(base, admin, smm)
	b := adminTransfer(base, admin, other)
	if out, _ := s.Apply(a, admin.pub); out != Updated {
		t.Fatalf("первая передача: %v", out)
	}
	if out, _ := s.Apply(b, admin.pub); out != Ignored {
		t.Errorf("вторая передача того же номера: ожидали Ignored, получили %v", out)
	}
	if e, _ := s.Get(cid); e.Record.Owner().ID != "smm" {
		t.Fatalf("первый принятый владелец должен остаться, получили %s", e.Record.Owner().ID)
	}
}

func TestStatelessVerificationAndDisband(t *testing.T) {
	admin, smm := newPerson(t, "admin"), newPerson(t, "smm")
	latest := adminTransfer(create(admin), admin, smm)
	latest.Name = "Позднее название"
	latest.Version = 7
	latest.Sign(ByAdmin, admin.priv)

	s := newStore(t)
	if out, err := s.Apply(latest, admin.pub); err != nil || out != Created {
		t.Fatalf("запись без истории: %v %v", out, err)
	}

	gone := latest.Clone()
	gone.Disbanded = true
	gone.Version++
	gone.Sign(ByAdmin, admin.priv)
	if out, _ := s.Apply(gone, admin.pub); out != Disbanded {
		t.Fatalf("удаление канала: %v", out)
	}
	if e, _ := s.Get(cid); e.Active {
		t.Fatal("удалённый канал должен быть неактивным")
	}

	revive := gone.Clone()
	revive.Disbanded = false
	revive.Version++
	revive.Sign(ByOwner, smm.priv)
	if out, _ := s.Apply(revive, admin.pub); out != Ignored {
		t.Errorf("оживление владельцем: ожидали Ignored, получили %v", out)
	}
}

func TestStorePersistsRecipients(t *testing.T) {
	admin := newPerson(t, "admin")
	path := filepath.Join(t.TempDir(), "channels.json")
	s, _ := Load(path)
	if err := s.Put(Entry{Record: create(admin), Active: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRecipients(cid, []string{"bob", "carol", "bob"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRecipients(cid, []string{"carol", "dave"}); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := again.Get(cid)
	if !ok || len(e.Seen) != 3 || len(e.Unsent) != 3 {
		t.Fatalf("получатели не сохранились или задвоились: %+v", e)
	}
	e.Seen[0] = "x"
	if e2, _ := again.Get(cid); e2.Seen[0] == "x" {
		t.Fatal("Get должен возвращать независимую копию")
	}
}
