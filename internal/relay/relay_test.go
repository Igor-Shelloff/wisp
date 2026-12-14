package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wisp/internal/mailbox"
)

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func setup(t *testing.T, tweak func(*Config)) (*Server, *httptest.Server) {
	t.Helper()
	cfg := DefaultConfig(t.TempDir())
	if tweak != nil {
		tweak(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return s, ts
}

func envelope(n int) []byte { return bytes.Repeat([]byte{7}, n) }

func TestPutListGetDelete(t *testing.T) {
	_, ts := setup(t, nil)
	bobPub, bobPriv := newKey(t)
	_, alicePriv := newKey(t)
	alice := mailbox.NewClient(ts.URL, alicePriv)
	bob := mailbox.NewClient(ts.URL, bobPriv)
	ctx := context.Background()
	id := "11111111-2222-3333-4444-555555555555"
	data := envelope(500)

	if err := alice.Put(ctx, mailbox.Addr(bobPub), id, data); err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := alice.Put(ctx, mailbox.Addr(bobPub), id, data); err != nil {
		t.Fatalf("повторная отправка того же письма должна быть безопасной: %v", err)
	}
	list, err := bob.List(ctx)
	if err != nil || len(list) != 1 || list[0].ID != id || list[0].Size != 500 {
		t.Fatalf("список: %+v %v", list, err)
	}
	got, err := bob.Get(ctx, id)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("get: %v", err)
	}
	if err := bob.Delete(ctx, id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if list, _ := bob.List(ctx); len(list) != 0 {
		t.Fatal("после удаления ящик должен быть пуст")
	}
	if err := bob.Delete(ctx, id); err != nil {
		t.Fatalf("повторное удаление не должно быть ошибкой: %v", err)
	}
}

func rawReq(t *testing.T, method, url string, body []byte, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestOnlyOwnerCanReadOrDelete(t *testing.T) {
	_, ts := setup(t, nil)
	bobPub, bobPriv := newKey(t)
	_, malloryPriv := newKey(t)
	id := "11111111-2222-3333-4444-555555555555"
	mallory := mailbox.NewClient(ts.URL, malloryPriv)
	if err := mallory.Put(context.Background(), mailbox.Addr(bobPub), id, envelope(100)); err != nil {
		t.Fatal(err)
	}

	box := mailbox.Addr(bobPub)
	srvNow := time.Now().Unix()
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1/box/" + box}, {"GET", "/v1/box/" + box + "/" + id}, {"DELETE", "/v1/box/" + box + "/" + id},
	} {

		if r := rawReq(t, c.method, ts.URL+c.path, nil, nil); r.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s без подписи: %d, ожидали 401", c.method, c.path, r.StatusCode)
		}

		p, tsS, sig := mailbox.SignRequest(malloryPriv, c.method, c.path, srvNow)
		h := map[string]string{"X-Wisp-Pub": p, "X-Wisp-Ts": tsS, "X-Wisp-Sig": sig}
		if r := rawReq(t, c.method, ts.URL+c.path, nil, h); r.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s чужим ключом: %d, ожидали 401", c.method, c.path, r.StatusCode)
		}

		p, tsS, sig = mailbox.SignRequest(bobPriv, c.method, c.path, srvNow-10_000)
		h = map[string]string{"X-Wisp-Pub": p, "X-Wisp-Ts": tsS, "X-Wisp-Sig": sig}
		if r := rawReq(t, c.method, ts.URL+c.path, nil, h); r.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s устаревший: %d, ожидали 401", c.method, c.path, r.StatusCode)
		}
	}
}

func TestBadNamesAreRejected(t *testing.T) {
	_, ts := setup(t, nil)
	good := strings.Repeat("a", 32)
	for _, path := range []string{
		"/v1/box/../etc/passwd/x", "/v1/box/" + good + "/../../x", "/v1/box/" + strings.Repeat("A", 32) + "/11111111",
		"/v1/box/" + good + "/short", "/v1/box/" + good + "/a%2f..%2fb1234567",
	} {
		if r := rawReq(t, "PUT", ts.URL+path, envelope(100), nil); r.StatusCode < 400 || r.StatusCode >= 500 {
			t.Errorf("PUT %s: %d, ожидали отказ 4xx", path, r.StatusCode)
		}
	}
}

func asHTTP(err error, target **mailbox.HTTPError) bool {
	if e, ok := err.(*mailbox.HTTPError); ok {
		*target = e
		return true
	}
	return false
}

func TestLimits(t *testing.T) {
	_, ts := setup(t, func(c *Config) { c.MaxBoxMessages = 3; c.MaxMessage = 1000; c.PutsPerMinute = 100 })
	pub, _ := newKey(t)
	_, priv := newKey(t)
	c := mailbox.NewClient(ts.URL, priv)
	ctx := context.Background()
	box := mailbox.Addr(pub)

	for i, id := range []string{"aaaaaaa1", "aaaaaaa2", "aaaaaaa3"} {
		if err := c.Put(ctx, box, id, envelope(100)); err != nil {
			t.Fatalf("письмо %d: %v", i, err)
		}
	}
	err := c.Put(ctx, box, "aaaaaaa4", envelope(100))
	var he *mailbox.HTTPError
	if !asHTTP(err, &he) || he.Status != http.StatusInsufficientStorage {
		t.Fatalf("переполненный ящик: ожидали 507, получили %v", err)
	}
	if err := c.Put(ctx, box, "aaaaaaa1", envelope(100)); err != nil {
		t.Fatalf("повтор уже лежащего письма не должен упираться в лимит: %v", err)
	}
	if err := c.Put(ctx, mailbox.Addr(pub)[:31]+"b", "bbbbbbb1", envelope(2000)); !asHTTP(err, &he) || he.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("слишком большое письмо: ожидали 413, получили %v", err)
	}
	if err := c.Put(ctx, box, "bbbbbbb2", envelope(10)); !asHTTP(err, &he) || he.Status != http.StatusBadRequest {
		t.Fatalf("слишком маленький конверт: ожидали 400, получили %v", err)
	}
}

func TestRateLimit(t *testing.T) {
	_, ts := setup(t, func(c *Config) { c.PutsPerMinute = 3 })
	pub, _ := newKey(t)
	_, priv := newKey(t)
	c := mailbox.NewClient(ts.URL, priv)
	ctx := context.Background()
	var last error
	for i := 0; i < 5; i++ {
		last = c.Put(ctx, mailbox.Addr(pub), "ccccccc"+string(rune('1'+i)), envelope(100))
	}
	var he *mailbox.HTTPError
	if !asHTTP(last, &he) || he.Status != http.StatusTooManyRequests {
		t.Fatalf("после лимита ожидали 429, получили %v", last)
	}
}

func TestCleanupRemovesExpired(t *testing.T) {
	s, ts := setup(t, func(c *Config) { c.TTL = 24 * time.Hour })
	bobPub, bobPriv := newKey(t)
	_, alicePriv := newKey(t)
	alice := mailbox.NewClient(ts.URL, alicePriv)
	bob := mailbox.NewClient(ts.URL, bobPriv)
	ctx := context.Background()
	alice.Put(ctx, mailbox.Addr(bobPub), "ddddddd1", envelope(100))

	if n := s.Cleanup(); n != 0 {
		t.Fatalf("свежее письмо не должно удаляться, удалено %d", n)
	}
	s.now = func() time.Time { return time.Now().Add(48 * time.Hour) }
	if n := s.Cleanup(); n != 1 {
		t.Fatalf("старое письмо должно удалиться, удалено %d", n)
	}
	s.now = time.Now
	if list, _ := bob.List(ctx); len(list) != 0 {
		t.Fatal("после очистки ящик должен быть пуст")
	}
}

func TestTimeEndpoint(t *testing.T) {
	_, ts := setup(t, nil)
	_, priv := newKey(t)
	c := mailbox.NewClient(ts.URL, priv)
	now, err := c.ServerTime(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Now().Unix() - now; d > 5 || d < -5 {
		t.Fatalf("время сервера отличается на %d с", d)
	}
}
