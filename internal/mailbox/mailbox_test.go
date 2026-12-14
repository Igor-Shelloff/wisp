package mailbox

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/curve25519"
)

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestBoxKeyDerivationAgrees(t *testing.T) {
	for i := 0; i < 50; i++ {
		pub, priv := newKey(t)
		fromPub, err := BoxPublicKey(pub)
		if err != nil {
			t.Fatal(err)
		}
		fromSeed, err := curve25519.X25519(boxPrivateKey(priv.Seed()), curve25519.Basepoint)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(fromPub, fromSeed) {
			t.Fatalf("итерация %d: ключи шифрования не совпали", i)
		}
	}
}

func TestSealOpenRoundTrip(t *testing.T) {
	pub, priv := newKey(t)
	secret := []byte("совершенно секретное сообщение")
	env, err := Seal(pub, secret)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(env, []byte("секретное")) {
		t.Fatal("конверт не должен содержать открытый текст")
	}
	got, err := Open(priv.Seed(), env)
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("получили %q, %v", got, err)
	}
}

func TestOpenRejectsWrongKeyAndTampering(t *testing.T) {
	pub, priv := newKey(t)
	_, otherPriv := newKey(t)
	env, _ := Seal(pub, []byte("привет"))

	if _, err := Open(otherPriv.Seed(), env); err == nil {
		t.Fatal("чужой ключ не должен открывать конверт")
	}
	for _, pos := range []int{0, 5, 40, len(env) - 1} {
		bad := append([]byte{}, env...)
		bad[pos] ^= 0x01
		if _, err := Open(priv.Seed(), bad); err == nil {
			t.Fatalf("изменённый байт %d должен ломать конверт", pos)
		}
	}
	if _, err := Open(priv.Seed(), env[:20]); err == nil {
		t.Fatal("обрезанный конверт должен отвергаться")
	}

	env2, _ := Seal(pub, []byte("привет"))
	if bytes.Equal(env, env2) {
		t.Fatal("одинаковые сообщения должны давать разные конверты")
	}
}

func TestBuildParseChatAndFile(t *testing.T) {
	alicePub, alicePriv := newKey(t)
	bobPub, bobPriv := newKey(t)

	file := bytes.Repeat([]byte("данные файла "), 1000)
	env, err := Build(Header{ID: "11111111-2222-3333-4444-555555555555", From: "alice", FromName: "Алиса", TS: 1700000000, Kind: "file", FileName: "отчёт.pdf", Text: "вот файл"}, file, alicePriv, bobPub)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := Parse(bobPriv.Seed(), Addr(bobPub), env)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.From != "alice" || msg.Header.FileName != "отчёт.pdf" || msg.Header.Text != "вот файл" || !bytes.Equal(msg.Body, file) {
		t.Fatalf("сообщение дошло с искажениями: %+v", msg.Header)
	}
	if !bytes.Equal(msg.SenderPub, alicePub) {
		t.Fatal("ключ отправителя должен совпадать с ключом Алисы")
	}

	env, _ = Build(Header{ID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", From: "alice", Kind: "chat", Text: "привет"}, nil, alicePriv, bobPub)
	msg, err = Parse(bobPriv.Seed(), Addr(bobPub), env)
	if err != nil || msg.Header.Text != "привет" || len(msg.Body) != 0 {
		t.Fatalf("chat: %+v %v", msg, err)
	}
}

func TestParseRejectsWrongRecipientAndForgery(t *testing.T) {
	alicePub, alicePriv := newKey(t)
	bobPub, bobPriv := newKey(t)
	carolPub, _ := newKey(t)
	_, malloryPriv := newKey(t)

	env, _ := Build(Header{ID: "11111111-2222-3333-4444-555555555555", Kind: "chat", Text: "тебе"}, nil, alicePriv, bobPub)
	if _, err := Parse(bobPriv.Seed(), Addr(carolPub), env); !errors.Is(err, ErrWrongRecipient) {
		t.Fatalf("письмо для другого ящика: ожидали ErrWrongRecipient, получили %v", err)
	}

	h := Header{V: 1, ID: "11111111-2222-3333-4444-555555555555", Kind: "chat", Text: "я Алиса", To: Addr(bobPub),
		FromPub: base64.StdEncoding.EncodeToString(alicePub), BodySHA: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}
	h.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(malloryPriv, signingInput(h)))
	hb, _ := json.Marshal(h)
	forged, _ := Seal(bobPub, append(hb, '\n'))
	if _, err := Parse(bobPriv.Seed(), Addr(bobPub), forged); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("подделка: ожидали ErrBadSignature, получили %v", err)
	}

	h2 := Header{V: 1, ID: "11111111-2222-3333-4444-555555555555", Kind: "file", To: Addr(bobPub),
		FromPub: base64.StdEncoding.EncodeToString(alicePub), BodySHA: "00"}
	h2.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(alicePriv, signingInput(h2)))
	hb2, _ := json.Marshal(h2)
	swapped, _ := Seal(bobPub, append(append(hb2, '\n'), []byte("подмена")...))
	if _, err := Parse(bobPriv.Seed(), Addr(bobPub), swapped); !errors.Is(err, ErrBadBody) {
		t.Fatalf("подмена вложения: ожидали ErrBadBody, получили %v", err)
	}
}

func TestBuildRejectsHugeAttachment(t *testing.T) {
	pub, priv := newKey(t)
	if _, err := Build(Header{ID: "11111111-2222-3333-4444-555555555555"}, make([]byte, MaxBody+1), priv, pub); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ожидали ErrTooLarge, получили %v", err)
	}
}

func TestRequestAuth(t *testing.T) {
	pub, priv := newKey(t)
	_, otherPriv := newKey(t)
	addr := Addr(pub)
	path := "/v1/box/" + addr
	now := int64(1_700_000_000)

	p, ts, sig := SignRequest(priv, "GET", path, now)
	if err := VerifyRequest("GET", path, p, ts, sig, addr, now+5); err != nil {
		t.Fatalf("верный запрос отвергнут: %v", err)
	}
	if VerifyRequest("DELETE", path, p, ts, sig, addr, now) == nil {
		t.Error("подпись не должна подходить к другому методу")
	}
	if VerifyRequest("GET", path+"x", p, ts, sig, addr, now) == nil {
		t.Error("подпись не должна подходить к другому пути")
	}
	if VerifyRequest("GET", path, p, ts, sig, addr, now+MaxClockSkew+1) == nil {
		t.Error("устаревший запрос должен отвергаться")
	}
	op, ots, osig := SignRequest(otherPriv, "GET", path, now)
	if VerifyRequest("GET", path, op, ots, osig, addr, now) == nil {
		t.Error("чужой ключ не должен открывать чужой ящик")
	}
	if VerifyRequest("GET", path, "!!!", ts, sig, addr, now) == nil || VerifyRequest("GET", path, p, "abc", sig, addr, now) == nil {
		t.Error("мусор в заголовках должен отвергаться")
	}
}

func TestValidators(t *testing.T) {
	good, _ := newKey(t)
	if !ValidAddr(Addr(good)) || len(Addr(good)) != 32 {
		t.Error("адрес ящика должен быть 32 hex-символа")
	}
	for _, bad := range []string{"", "../etc/passwd", strings.Repeat("a", 31), strings.Repeat("A", 32), strings.Repeat("g", 32)} {
		if ValidAddr(bad) {
			t.Errorf("адрес %q должен отвергаться", bad)
		}
	}
	for _, ok := range []string{"11111111-2222-3333-4444-555555555555", "abcdefgh"} {
		if !ValidID(ok) {
			t.Errorf("id %q должен приниматься", ok)
		}
	}
	for _, bad := range []string{"", "short", "../../x", "a/b/c/d/e/f", strings.Repeat("a", 65), "id with space"} {
		if ValidID(bad) {
			t.Errorf("id %q должен отвергаться", bad)
		}
	}
}

func TestGroupFieldsTravelAndStayOutOfPlainMessages(t *testing.T) {
	alicePub, alicePriv := newKey(t)
	bobPub, bobPriv := newKey(t)
	_ = alicePub

	env, err := Build(Header{ID: "11111111-2222-3333-4444-555555555555", From: "alice", Kind: "group_update", GroupID: "group-0001-aaaa", GroupRec: `{"id":"x"}`}, nil, alicePriv, bobPub)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := Parse(bobPriv.Seed(), Addr(bobPub), env)
	if err != nil || msg.Header.GroupID != "group-0001-aaaa" || msg.Header.GroupRec != `{"id":"x"}` || msg.Header.Kind != "group_update" {
		t.Fatalf("групповые поля не дошли: %+v %v", msg, err)
	}

	plain, _ := json.Marshal(Header{ID: "x", Kind: "chat"})
	if strings.Contains(string(plain), "group_") {
		t.Fatalf("в обычном сообщении не должно быть групповых полей: %s", plain)
	}
}
