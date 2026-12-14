package mailbox

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestFallbackAndRecovery(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var live atomic.Bool
	var attempts atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/time" {
			fmt.Fprintf(w, "{\"now\":%d}", time.Now().Unix())
			return
		}
		if VerifyHTTP(r, Addr(pub), time.Now().Unix()) != nil {
			http.Error(w, "bad signature", 401)
			return
		}
		fmt.Fprint(w, "[]")
	})
	vpn := httptest.NewServer(handler)
	defer vpn.Close()
	https := httptest.NewTLSServer(handler)
	defer https.Close()
	c := NewTunnelClient(vpn.URL, priv, func(ctx context.Context, n, a string) (net.Conn, error) {
		attempts.Add(1)
		if !live.Load() {
			return nil, errors.New("offline")
		}
		return (&net.Dialer{}).DialContext(ctx, n, a)
	})
	if c.SetFallback(vpn.URL) == nil {
		t.Fatal("accepted http")
	}
	if err = c.SetFallback(https.URL); err != nil {
		t.Fatal(err)
	}
	c.external.Transport.(*http.Transport).TLSClientConfig.RootCAs = https.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	if _, err = c.List(context.Background()); err != nil || !c.UsingBackup() || attempts.Load() != 1 {
		t.Fatal("fallback", err, attempts.Load())
	}
	https.Close()
	live.Store(true)
	if _, err = c.List(context.Background()); err != nil || c.UsingBackup() {
		t.Fatal("tunnel did not resume", err)
	}
}
