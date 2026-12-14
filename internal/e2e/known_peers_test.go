package e2e

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func newTestPeers(t *testing.T) (*KnownPeers, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "known_peers.json")
	kp, err := LoadKnownPeers(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return kp, path
}

func mustKey(t *testing.T) []byte {
	t.Helper()
	k, err := Generate()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return k.SignPublic
}

func mustState(t *testing.T, kp *KnownPeers, id string) KnownPeer {
	t.Helper()
	p, ok := kp.Get(id)
	if !ok {
		t.Fatalf("контакт %q не найден", id)
	}
	return p
}

func TestFirstContactIsUnverified(t *testing.T) {
	kp, _ := newTestPeers(t)
	first, changed, err := kp.Update("polly", "Polly", mustKey(t))
	if err != nil || !first || changed {
		t.Fatalf("Update: first=%v changed=%v err=%v", first, changed, err)
	}
	if got := mustState(t, kp, "polly").TrustState(); got != TrustUnverified {
		t.Fatalf("состояние = %q, ожидали %q", got, TrustUnverified)
	}
}

func TestKeyChangeIsRecordedButNotTrusted(t *testing.T) {
	kp, _ := newTestPeers(t)
	oldPub, newPub := mustKey(t), mustKey(t)
	kp.Update("den", "Den", oldPub)

	isNew, err := kp.NoteKeyChange("den", newPub)
	if err != nil || !isNew {
		t.Fatalf("NoteKeyChange: isNew=%v err=%v", isNew, err)
	}
	p := mustState(t, kp, "den")
	if p.TrustState() != TrustChanged {
		t.Fatalf("состояние = %q, ожидали %q", p.TrustState(), TrustChanged)
	}
	if !PubEquals(p.SignPub, oldPub) {
		t.Fatal("основной ключ не должен меняться без подтверждения")
	}
	if known, matches := kp.Verify("den", newPub); !known || matches {
		t.Fatal("новый ключ не должен считаться доверенным")
	}
	if again, _ := kp.NoteKeyChange("den", newPub); again {
		t.Fatal("повтор того же ключа не должен считаться новостью")
	}
}

func TestConfirmAcceptsNewKeyOnlyWithMatchingCode(t *testing.T) {
	kp, _ := newTestPeers(t)
	oldPub, newPub := mustKey(t), mustKey(t)
	kp.Update("den", "Den", oldPub)
	kp.NoteKeyChange("den", newPub)

	if err := kp.Confirm("den", CodeFor(oldPub)); !errors.Is(err, ErrCodeMismatch) {
		t.Fatalf("код старого ключа должен быть отвергнут, получили %v", err)
	}
	if err := kp.Confirm("den", ""); !errors.Is(err, ErrCodeMismatch) {
		t.Fatalf("пустой код должен быть отвергнут, получили %v", err)
	}
	if mustState(t, kp, "den").TrustState() != TrustChanged {
		t.Fatal("после отказа контакт должен остаться в состоянии «нужна проверка»")
	}

	code := strings.ToLower(strings.ReplaceAll(CodeFor(newPub), " ", ""))
	if err := kp.Confirm("den", code); err != nil {
		t.Fatalf("верный код отвергнут: %v", err)
	}
	p := mustState(t, kp, "den")
	if p.TrustState() != TrustVerified || !PubEquals(p.SignPub, newPub) || len(p.PendingSignPub) != 0 {
		t.Fatalf("после подтверждения ожидали новый ключ и «подтверждён», получили %+v", p)
	}
	if known, matches := kp.Verify("den", newPub); !known || !matches {
		t.Fatal("новый ключ должен стать доверенным")
	}
}

func TestKeyRotationDuringCheckIsRejected(t *testing.T) {
	kp, _ := newTestPeers(t)
	kp.Update("den", "Den", mustKey(t))
	kp.NoteKeyChange("den", mustKey(t))
	shownCode := CodeFor(mustState(t, kp, "den").PendingSignPub)

	kp.NoteKeyChange("den", mustKey(t))

	if err := kp.Confirm("den", shownCode); !errors.Is(err, ErrCodeMismatch) {
		t.Fatalf("подтверждение устаревшего кода должно быть отвергнуто, получили %v", err)
	}
}

func TestConfirmUnknownPeer(t *testing.T) {
	kp, _ := newTestPeers(t)
	if err := kp.Confirm("nobody", "AAAA"); err == nil {
		t.Fatal("для неизвестного контакта должна быть ошибка")
	}
}

func TestStateSurvivesRestart(t *testing.T) {
	kp, path := newTestPeers(t)
	pubA, pubB := mustKey(t), mustKey(t)
	kp.Update("a", "A", pubA)
	kp.NoteKeyChange("a", mustKey(t))
	kp.Update("b", "B", pubB)
	if err := kp.Confirm("b", CodeFor(pubB)); err != nil {
		t.Fatalf("confirm: %v", err)
	}

	again, err := LoadKnownPeers(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := mustState(t, again, "a").TrustState(); got != TrustChanged {
		t.Fatalf("a: %q, ожидали %q", got, TrustChanged)
	}
	if got := mustState(t, again, "b").TrustState(); got != TrustVerified {
		t.Fatalf("b: %q, ожидали %q", got, TrustVerified)
	}
}

func TestEventsAreReportedInOrder(t *testing.T) {
	kp, _ := newTestPeers(t)
	var got []string
	kp.SetOnEvent(func(kind, id, name string) { got = append(got, kind+":"+id) })

	k2 := mustKey(t)
	kp.Update("a", "A", mustKey(t))
	kp.NoteKeyChange("a", k2)
	kp.NoteKeyChange("a", k2)
	kp.Confirm("a", CodeFor(k2))

	want := []string{"new_contact:a", "key_changed:a", "verified:a"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("события %v, ожидали %v", got, want)
	}
}

func TestCodeFormat(t *testing.T) {
	pub := mustKey(t)
	code := CodeFor(pub)
	groups := strings.Split(code, " ")
	if len(groups) != 6 {
		t.Fatalf("групп %d, ожидали 6: %q", len(groups), code)
	}
	for _, g := range groups {
		if len(g) != 4 {
			t.Fatalf("группа %q должна быть из 4 символов", g)
		}
	}
	if code != strings.ToUpper(code) {
		t.Fatal("код должен быть в верхнем регистре")
	}
	if CodeFor(mustKey(t)) == code {
		t.Fatal("у разных ключей коды должны различаться")
	}
	if CodeFor(nil) != "" {
		t.Fatal("для пустого ключа код должен быть пустым")
	}
}

func TestAdminAttestationStates(t *testing.T) {
	kp, _ := newTestPeers(t)
	pub := mustKey(t)
	kp.Update("anna", "Anna", pub)

	if ok, err := kp.SetAttested("anna", mustKey(t), "admin"); ok || err != nil {
		t.Fatal("подтверждение для чужого ключа не должно приниматься")
	}
	if ok, err := kp.SetAttested("anna", pub, "admin"); !ok || err != nil {
		t.Fatalf("подтверждение для текущего ключа должно приниматься: ok=%v err=%v", ok, err)
	}
	if got := mustState(t, kp, "anna").TrustState(); got != TrustAdmin {
		t.Fatalf("состояние = %q, ожидали %q", got, TrustAdmin)
	}
	if ok, _ := kp.SetAttested("anna", pub, "admin"); ok {
		t.Fatal("повторное подтверждение не должно считаться новостью")
	}

	if err := kp.Confirm("anna", CodeFor(pub)); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if got := mustState(t, kp, "anna").TrustState(); got != TrustVerified {
		t.Fatalf("после сверки ожидали %q, получили %q", TrustVerified, got)
	}
}

func TestKeyChangeDropsAdminAttestation(t *testing.T) {
	kp, _ := newTestPeers(t)
	oldPub, newPub := mustKey(t), mustKey(t)
	kp.Update("anna", "Anna", oldPub)
	kp.SetAttested("anna", oldPub, "admin")

	kp.NoteKeyChangeFrom("anna", newPub, "10.9.9.5")
	p := mustState(t, kp, "anna")
	if p.TrustState() != TrustChanged || p.PendingIP != "10.9.9.5" {
		t.Fatalf("ожидали «нужна проверка» с адресом 10.9.9.5, получили %+v", p)
	}

	if err := kp.Confirm("anna", CodeFor(newPub)); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	p = mustState(t, kp, "anna")
	if p.AttestedBy != "" || p.PendingIP != "" || p.TrustState() != TrustVerified {
		t.Fatalf("ожидали сброс подтверждения администратора и адреса, получили %+v", p)
	}
}

func TestAcceptAttestedKeyReplacesKey(t *testing.T) {
	kp, _ := newTestPeers(t)
	oldPub, newPub := mustKey(t), mustKey(t)
	kp.Update("anna", "Anna", oldPub)
	if err := kp.Confirm("anna", CodeFor(oldPub)); err != nil {
		t.Fatal(err)
	}
	kp.NoteKeyChangeFrom("anna", newPub, "10.9.9.5")

	if ok, err := kp.AcceptAttestedKey("anna", newPub, "admin"); !ok || err != nil {
		t.Fatalf("ключ, за который поручился администратор, должен приниматься: ok=%v err=%v", ok, err)
	}
	p := mustState(t, kp, "anna")
	if !PubEquals(p.SignPub, newPub) || len(p.PendingSignPub) != 0 || p.Verified || p.TrustState() != TrustAdmin {
		t.Fatalf("после принятия ключа ожидали «подтверждён администратором» без ручной сверки: %+v", p)
	}
	if known, matches := kp.Verify("anna", newPub); !known || !matches {
		t.Fatal("новый ключ должен стать доверенным")
	}
	if ok, _ := kp.AcceptAttestedKey("anna", newPub, "admin"); ok {
		t.Fatal("тот же ключ повторно принимать не нужно")
	}
	if ok, _ := kp.AcceptAttestedKey("nobody", newPub, "admin"); ok {
		t.Fatal("для неизвестного контакта ничего не принимается")
	}
}

func TestAttestationSurvivesRestartAndCanBeCleared(t *testing.T) {
	kp, path := newTestPeers(t)
	pub := mustKey(t)
	kp.Update("anna", "Anna", pub)
	kp.SetAttested("anna", pub, "admin")

	again, err := LoadKnownPeers(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustState(t, again, "anna").TrustState(); got != TrustAdmin {
		t.Fatalf("после перезапуска ожидали %q, получили %q", TrustAdmin, got)
	}
	if err := again.ClearAttestations(); err != nil {
		t.Fatal(err)
	}
	if got := mustState(t, again, "anna").TrustState(); got != TrustUnverified {
		t.Fatalf("после снятия подтверждений ожидали %q, получили %q", TrustUnverified, got)
	}
}

func TestAttestedEventIsReported(t *testing.T) {
	kp, _ := newTestPeers(t)
	var got []string
	kp.SetOnEvent(func(kind, id, name string) { got = append(got, kind+":"+id) })
	pub := mustKey(t)
	kp.Update("a", "A", pub)
	kp.SetAttested("a", pub, "admin")
	kp.SetAttested("a", pub, "admin")

	want := "new_contact:a,attested:a"
	if strings.Join(got, ",") != want {
		t.Fatalf("события %v, ожидали %s", got, want)
	}
}

func TestCodesEqual(t *testing.T) {
	if !CodesEqual("A1B2 C3D4", "a1b2c3d4") {
		t.Error("пробелы и регистр не должны влиять")
	}
	if CodesEqual("", "") || CodesEqual("A1B2", "A1B3") {
		t.Error("пустые и разные коды равными быть не должны")
	}
}
