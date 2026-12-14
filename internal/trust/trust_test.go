package trust

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"testing"
)

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestIssueAndVerify(t *testing.T) {
	adminPub, adminPriv := keys(t)
	annaPub, _ := keys(t)

	att := Issue(adminPriv, "admin-1", "anna", annaPub)
	if !att.Verify(adminPub) {
		t.Fatal("подпись администратора должна проходить проверку")
	}
	if !att.Covers("anna", annaPub) {
		t.Fatal("подтверждение должно относиться к Анне и её ключу")
	}
}

func TestVerifyRejectsForgeries(t *testing.T) {
	adminPub, adminPriv := keys(t)
	otherPub, _ := keys(t)
	annaPub, _ := keys(t)
	attackerPub, _ := keys(t)

	att := Issue(adminPriv, "admin-1", "anna", annaPub)

	if att.Verify(otherPub) {
		t.Error("чужой ключ администратора не должен подходить")
	}

	forged := att
	forged.SignPub = Issue(adminPriv, "admin-1", "anna", attackerPub).SignPub
	if forged.Verify(adminPub) {
		t.Error("подпись не должна подходить к подменённому ключу")
	}

	forged = att
	forged.PeerID = "boris"
	if forged.Verify(adminPub) {
		t.Error("подпись не должна подходить к другому сотруднику")
	}

	forged = att
	forged.By = "admin-2"
	if forged.Verify(adminPub) {
		t.Error("подпись не должна подходить к другому администратору")
	}
	if att.Covers("anna", attackerPub) || att.Covers("boris", annaPub) {
		t.Error("Covers должна проверять и сотрудника, и ключ")
	}
	var empty *Attestation
	if empty.Verify(adminPub) || (&Attestation{}).Verify(adminPub) || att.Verify(nil) {
		t.Error("пустые и неполные данные не должны проходить проверку")
	}
}

func TestInvitesPersistAndReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invites.json")
	v, err := OpenInvites(path)
	if err != nil {
		t.Fatal(err)
	}
	v.Add("Anna", "10.9.9.5")
	v.Add("Boris", "10.9.9.6")
	v.Add("Anna 2", "10.9.9.5")

	again, err := OpenInvites(path)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := again.ByIP("10.9.9.5"); !ok || r.Name != "Anna 2" {
		t.Fatalf("ожидали «Anna 2», получили %+v %v", r, ok)
	}
	if _, ok := again.ByIP("10.9.9.99"); ok {
		t.Fatal("для неизвестного адреса приглашения быть не должно")
	}
}

func TestIssuedDeliveryTracking(t *testing.T) {
	_, adminPriv := keys(t)
	pub1, _ := keys(t)
	pub2, _ := keys(t)
	path := filepath.Join(t.TempDir(), "issued.json")
	s, _ := OpenIssued(path)

	a1 := Issue(adminPriv, "admin", "anna", pub1)
	s.Put(a1)
	if got := s.Undelivered(); len(got) != 1 || got[0].PeerID != "anna" {
		t.Fatalf("ожидали одно недоставленное подтверждение, получили %+v", got)
	}

	a2 := Issue(adminPriv, "admin", "anna", pub2)
	s.Put(a2)
	s.MarkDelivered("anna", a1.Sig)
	if len(s.Undelivered()) != 1 {
		t.Fatal("устаревшая отметка о доставке не должна засчитываться")
	}
	s.MarkDelivered("anna", a2.Sig)
	if len(s.Undelivered()) != 0 {
		t.Fatal("после доставки список должен быть пуст")
	}
	reloaded, _ := OpenIssued(path)
	if len(reloaded.Undelivered()) != 0 {
		t.Fatal("отметка о доставке должна сохраняться на диске")
	}
}

func TestMineRoundTrip(t *testing.T) {
	_, adminPriv := keys(t)
	pub, _ := keys(t)
	path := filepath.Join(t.TempDir(), "mine.json")
	if got, err := LoadMine(path); got != nil || err != nil {
		t.Fatalf("без файла ожидали nil, получили %+v %v", got, err)
	}
	att := Issue(adminPriv, "admin", "anna", pub)
	if err := SaveMine(path, att); err != nil {
		t.Fatal(err)
	}
	got, err := LoadMine(path)
	if err != nil || got == nil || got.Sig != att.Sig {
		t.Fatalf("загрузка: %+v %v", got, err)
	}
}

func TestRevokeOneOfTwoIdenticalNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invites.json")
	v, err := OpenInvites(path)
	if err != nil {
		t.Fatal(err)
	}
	a := InviteRecord{Name: "Anna", DeviceID: "first", IP: "10.10.0.2"}
	b := InviteRecord{Name: "Anna", DeviceID: "second", IP: "10.10.0.3"}
	for _, r := range []InviteRecord{a, b} {
		if err := v.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	a.Revoked = true
	if err := v.Save(a); err != nil {
		t.Fatal(err)
	}
	v, err = OpenInvites(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v.ByIP(a.IP); ok {
		t.Fatal("revoked invite trusted")
	}
	if current, ok := v.ByIP(b.IP); !ok || current.DeviceID != "second" {
		t.Fatal("other device lost access")
	}
}

func TestInvitesScopedByServer(t *testing.T) {
	v, err := OpenInvites(filepath.Join(t.TempDir(), "invites.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = v.Add("Alice", "10.9.9.2"); err != nil {
		t.Fatal(err)
	}
	if err = v.BindLegacy("a"); err != nil {
		t.Fatal(err)
	}
	if err = v.Save(InviteRecord{ServerKey: "b", Name: "Bob", IP: "10.9.9.2", Revoked: true}); err != nil {
		t.Fatal(err)
	}
	if r, ok := v.ByNetworkIP("a", "10.9.9.2"); !ok || r.Name != "Alice" {
		t.Fatal(r)
	}
	if _, ok := v.ByNetworkIP("b", "10.9.9.2"); ok {
		t.Fatal("revocation ignored")
	}
}
