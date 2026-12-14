package peers

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"

	"wisp/internal/trust"
)

func genKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestAttestationValid(t *testing.T) {
	adminPub, adminPriv := genKey(t)
	annaPub, _ := genKey(t)
	attackerPub, _ := genKey(t)
	strangerPub, strangerPriv := genKey(t)

	d := &Discovery{anchorID: "admin", anchorPub: adminPub}
	att := trust.Issue(adminPriv, "admin", "anna", annaPub)

	good := &discoveryMsg{ID: "anna", Att: &att}
	if !d.attestationValid(good, annaPub) {
		t.Error("верное подтверждение администратора должно приниматься")
	}
	if d.attestationValid(good, attackerPub) {
		t.Error("подтверждение не должно действовать для другого ключа")
	}
	if d.attestationValid(&discoveryMsg{ID: "boris", Att: &att}, annaPub) {
		t.Error("подтверждение не должно действовать для другого сотрудника")
	}
	if d.attestationValid(&discoveryMsg{ID: "anna"}, annaPub) {
		t.Error("без подтверждения доверия быть не должно")
	}

	fake := trust.Issue(strangerPriv, "admin", "anna", annaPub)
	if d.attestationValid(&discoveryMsg{ID: "anna", Att: &fake}, annaPub) {
		t.Error("подпись не администратора не должна приниматься")
	}
	_ = strangerPub

	if !d.attestationValid(&discoveryMsg{ID: "admin"}, adminPub) {
		t.Error("администратор с ключом из приглашения должен считаться подтверждённым")
	}
	if d.attestationValid(&discoveryMsg{ID: "admin"}, attackerPub) {
		t.Error("другой ключ под именем администратора не должен приниматься")
	}

	if (&Discovery{}).attestationValid(good, annaPub) {
		t.Error("без администратора из приглашения доверять подтверждениям нельзя")
	}
}

type fakeErr struct{ msg string }

func (e fakeErr) Error() string { return e.msg }

func TestFatalReadErrorOnlyWhenSocketClosed(t *testing.T) {
	if !fatalReadError(net.ErrClosed) {
		t.Error("закрытый сокет: слушать больше нечем")
	}
	if !fatalReadError(&net.OpError{Op: "read", Err: net.ErrClosed}) {
		t.Error("закрытый сокет в обёртке тоже должен останавливать приём")
	}

	reset := &net.OpError{Op: "read", Net: "udp", Err: fakeErr{"wsarecvfrom: An existing connection was forcibly closed by the remote host."}}
	if fatalReadError(reset) {
		t.Error("временная ошибка «соединение сброшено» не должна останавливать приём объявлений")
	}
}

func TestStatsStartEmpty(t *testing.T) {
	d := &Discovery{peers: map[string]*Peer{}}
	st := d.Stats()
	if st.Sent != 0 || st.Received != 0 || !st.LastHeard.IsZero() || st.Peers != 0 {
		t.Fatalf("новая статистика должна быть пустой: %+v", st)
	}
}
