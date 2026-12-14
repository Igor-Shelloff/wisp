package groups

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func record(creator person, version int64, members ...person) Record {
	r := Record{ID: "group-0001-aaaa", Name: "Команда", Creator: creator.id, Version: version}
	r.Members = append(r.Members, creator.member())
	for _, m := range members {
		r.Members = append(r.Members, m.member())
	}
	r.Sign(creator.priv)
	return r
}

func TestSignedRecordVerifies(t *testing.T) {
	alice, bob := newPerson(t, "alice"), newPerson(t, "bob")
	r := record(alice, 1, bob)
	if err := r.Verify(); err != nil {
		t.Fatalf("верная запись отвергнута: %v", err)
	}
}

func TestTamperedRecordIsRejected(t *testing.T) {
	alice, bob, mallory := newPerson(t, "alice"), newPerson(t, "bob"), newPerson(t, "mallory")

	r := record(alice, 1, bob)
	r.Members = append(r.Members, mallory.member())
	if err := r.Verify(); !errors.Is(err, ErrBadSignature) {
		t.Errorf("добавленный участник: ожидали ErrBadSignature, получили %v", err)
	}

	r = record(alice, 1, bob)
	r.Name = "Другое название"
	if err := r.Verify(); !errors.Is(err, ErrBadSignature) {
		t.Errorf("изменённое название: ожидали ErrBadSignature, получили %v", err)
	}

	r = record(alice, 1, bob)
	r.Version = 99
	if err := r.Verify(); !errors.Is(err, ErrBadSignature) {
		t.Errorf("изменённая версия: ожидали ErrBadSignature, получили %v", err)
	}

	r = record(alice, 1, bob)
	r.Sig = ""
	r.Sign(mallory.priv)
	if err := r.Verify(); err == nil {
		t.Error("запись, подписанная чужим ключом под видом создателя, должна отвергаться")
	}
}

func TestStructuralValidation(t *testing.T) {
	alice, bob := newPerson(t, "alice"), newPerson(t, "bob")
	bad := map[string]func(r *Record){
		"пустое название":          func(r *Record) { r.Name = "   " },
		"слишком длинное название": func(r *Record) { r.Name = strings.Repeat("я", MaxNameRunes+1) },
		"нулевая версия":           func(r *Record) { r.Version = 0 },
		"плохой идентификатор":     func(r *Record) { r.ID = "../x" },
		"дубликат участника":       func(r *Record) { r.Members = append(r.Members, r.Members[1]) },
		"создателя нет в составе":  func(r *Record) { r.Members = r.Members[1:] },
		"мусорный ключ участника":  func(r *Record) { r.Members[1].Pub = "не base64" },
	}
	for name, mut := range bad {
		r := record(alice, 1, bob)
		mut(&r)
		r.Sign(alice.priv)
		if err := r.Verify(); err == nil {
			t.Errorf("%s: запись должна отвергаться", name)
		}
	}

	r := Record{ID: "group-0002-bbbb", Name: "Все", Creator: alice.id, Version: 1}
	r.Members = append(r.Members, alice.member())
	for i := 0; i < MaxMembers; i++ {
		r.Members = append(r.Members, newPerson(t, "p"+string(rune('a'+i%26))+strings.Repeat("x", i/26)).member())
	}
	r.Sign(alice.priv)
	if err := r.Verify(); err == nil {
		t.Errorf("группа из %d участников (максимум %d) должна отвергаться", len(r.Members), MaxMembers)
	}
}

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Load(filepath.Join(t.TempDir(), "groups.json"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestApplyCreatesUpdatesAndIgnoresOld(t *testing.T) {
	alice, bob, carol := newPerson(t, "alice"), newPerson(t, "bob"), newPerson(t, "carol")
	s := newStore(t)

	if out, err := s.Apply(record(alice, 1, bob), "bob"); err != nil || out != Created {
		t.Fatalf("первая запись: %v %v", out, err)
	}
	if out, _ := s.Apply(record(alice, 1, bob), "bob"); out != Ignored {
		t.Errorf("та же версия должна игнорироваться, получили %v", out)
	}
	if out, err := s.Apply(record(alice, 2, bob, carol), "bob"); err != nil || out != Updated {
		t.Fatalf("новая версия: %v %v", out, err)
	}
	if out, _ := s.Apply(record(alice, 1, bob), "bob"); out != Ignored {
		t.Errorf("откат на старую версию должен игнорироваться, получили %v", out)
	}
	e, _ := s.Get("group-0001-aaaa")
	if e.Record.Version != 2 || len(e.Record.Members) != 3 || !e.Active {
		t.Fatalf("после обновлений: %+v", e)
	}
}

func TestApplyRefusesChangedCreator(t *testing.T) {
	alice, bob, mallory := newPerson(t, "alice"), newPerson(t, "bob"), newPerson(t, "mallory")
	s := newStore(t)
	s.Apply(record(alice, 1, bob), "bob")

	fake := Record{ID: "group-0001-aaaa", Name: "Захват", Creator: mallory.id, Version: 5}
	fake.Members = []Member{mallory.member(), bob.member()}
	fake.Sign(mallory.priv)
	if _, err := s.Apply(fake, "bob"); !errors.Is(err, ErrCreatorMismatch) {
		t.Fatalf("смена создателя: ожидали ErrCreatorMismatch, получили %v", err)
	}
	e, _ := s.Get("group-0001-aaaa")
	if e.Record.Creator != "alice" {
		t.Fatal("создатель группы не должен меняться")
	}
}

func TestApplyRemovalDisbandAndReactivation(t *testing.T) {
	alice, bob, carol := newPerson(t, "alice"), newPerson(t, "bob"), newPerson(t, "carol")
	s := newStore(t)
	s.Apply(record(alice, 1, bob, carol), "bob")

	if out, err := s.Apply(record(alice, 2, carol), "bob"); err != nil || out != Deactivated {
		t.Fatalf("исключение: %v %v", out, err)
	}
	if e, _ := s.Get("group-0001-aaaa"); e.Active {
		t.Fatal("после исключения группа должна стать неактивной")
	}

	if out, _ := s.Apply(record(alice, 3, bob, carol), "bob"); out != Created {
		t.Fatalf("возвращение: ожидали Created, получили %v", out)
	}

	r := record(alice, 4, bob, carol)
	r.Disbanded = true
	r.Sign(alice.priv)
	if out, _ := s.Apply(r, "bob"); out != Deactivated {
		t.Fatalf("удаление группы: ожидали Deactivated, получили %v", out)
	}
}

func TestApplyIgnoresGroupsWeAreNotIn(t *testing.T) {
	alice, bob, carol := newPerson(t, "alice"), newPerson(t, "bob"), newPerson(t, "carol")
	s := newStore(t)
	if out, _ := s.Apply(record(alice, 1, bob), "carol"); out != Ignored {
		t.Fatalf("о чужой группе записывать ничего не нужно, получили %v", out)
	}
	if len(s.List()) != 0 {
		t.Fatal("чужая группа не должна появляться в списке")
	}
	_ = carol
}

func TestStorePersistsAndKeepsCopies(t *testing.T) {
	alice, bob := newPerson(t, "alice"), newPerson(t, "bob")
	path := filepath.Join(t.TempDir(), "groups.json")
	s, _ := Load(path)
	if err := s.Put(Entry{Record: record(alice, 1, bob), Active: true, Unsent: []string{"bob"}}); err != nil {
		t.Fatal(err)
	}

	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := again.Get("group-0001-aaaa")
	if !ok || !e.Active || len(e.Unsent) != 1 || e.Record.Name != "Команда" {
		t.Fatalf("после перезагрузки: %+v %v", e, ok)
	}

	e.Record.Members[0].Name = "ПОДМЕНА"
	e.Unsent[0] = "x"
	e2, _ := again.Get("group-0001-aaaa")
	if e2.Record.Members[0].Name == "ПОДМЕНА" || e2.Unsent[0] == "x" {
		t.Fatal("Get должен возвращать независимую копию")
	}
}

func TestLoadKeepsCorruptFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "groups.json")
	os.WriteFile(path, []byte("{это не json"), 0o600)
	s, err := Load(path)
	if err == nil || s == nil {
		t.Fatal("повреждённый файл: ожидали ошибку и пустое хранилище")
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "groups.json.corrupt-*"))
	if len(matches) != 1 {
		t.Fatalf("копия повреждённого файла должна сохраниться, нашли %d", len(matches))
	}
}

func TestCleanName(t *testing.T) {
	if got := CleanName("  Отдел   продаж \n"); got != "Отдел продаж" {
		t.Errorf("получили %q", got)
	}
	if got := CleanName(strings.Repeat("ы", 100)); len([]rune(got)) != MaxNameRunes {
		t.Errorf("длина %d, ожидали %d", len([]rune(got)), MaxNameRunes)
	}
}

func TestExpiryIsSignedAndAppliesAtDeadline(t *testing.T) {
	owner, temporary := newPerson(t, "owner"), newPerson(t, "temporary")
	r := record(owner, 1, temporary)
	r.Members[1].Until = 1000
	if r.Verify() == nil {
		t.Fatal("unsigned expiry accepted")
	}
	r.Sign(owner.priv)
	if err := r.Verify(); err != nil {
		t.Fatal(err)
	}
	if !r.Allows(temporary.id, time.Unix(999, 0)) || r.Allows(temporary.id, time.Unix(1000, 0)) || !r.Allows(owner.id, time.Unix(1001, 0)) {
		t.Fatal("membership boundary")
	}
}
