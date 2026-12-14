package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
	"wisp/internal/e2e"
	"wisp/internal/mailbox"
	"wisp/internal/relay"
	"wisp/internal/store"
	"wisp/internal/wgconfig"
)

func TestOfflinePrekeyRetryAndRevocation(t *testing.T) {
	cfg := relay.DefaultConfig(t.TempDir())
	cfg.DeviceDir = t.TempDir()
	s, err := relay.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewTLSServer(s.RestrictedHandler())
	defer ts.Close()
	senderPub, sender, _ := ed25519.GenerateKey(rand.Reader)
	recipientPub, recipient, _ := ed25519.GenerateKey(rand.Reader)
	client := func(k ed25519.PrivateKey) *mailbox.Client {
		c := mailbox.NewClient(ts.URL, k)
		c.HTTP = ts.Client()
		return c
	}
	from, to := client(sender), client(recipient)
	ctx := context.Background()
	if _, err := to.List(ctx); err == nil {
		t.Fatal("unregistered TLS client accepted")
	}
	for _, pub := range [][]byte{senderPub, recipientPub} {
		if err := os.WriteFile(filepath.Join(cfg.DeviceDir, mailbox.Addr(pub)), []byte("active device"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "keys.json")
	ring, err := readPrekeys(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = ring.replenish(ctx, to); err != nil {
		t.Fatal(err)
	}
	const id = "sample-file-1"
	k, err := from.Claim(ctx, recipientPub, id)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := from.Claim(ctx, recipientPub, id)
	if err != nil || !bytes.Equal(k.Key, retry.Key) {
		t.Fatal("claim was not idempotent", err)
	}
	other, err := from.Claim(ctx, recipientPub, "sample-file-2")
	if err != nil || bytes.Equal(k.Key, other.Key) {
		t.Fatal("same key served twice", err)
	}
	h := mailbox.Header{Kind: "file", ID: id, From: "sender", FileName: "notes.txt"}
	body := []byte("confidential")
	blob, err := mailbox.BuildForPrekey(h, body, sender, recipientPub, k)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mailbox.Parse(recipient.Seed(), to.Addr(), blob); err == nil {
		t.Fatal("identity alone opened a v2 envelope")
	}
	ring, err = readPrekeys(path)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mailbox.OpenPrekey(ring.keys[hex.EncodeToString(k.Key)].Private, to.Addr(), blob)
	if err != nil || !bytes.Equal(msg.Body, body) || msg.Header.FileName != h.FileName {
		t.Fatal("round trip failed", err)
	}
	if err = from.Put(ctx, to.Addr(), id, blob); err != nil {
		t.Fatal(err)
	}
	if entries, err := to.List(ctx); err != nil || len(entries) != 1 {
		t.Fatal("missing message", err)
	}
	if err = os.WriteFile(filepath.Join(cfg.DeviceDir, to.Addr()), []byte("revoked device"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, op := range []func() error{
		func() error { _, err := to.Get(ctx, id); return err },
		func() error { return from.Put(ctx, to.Addr(), id, blob) },
		func() error { _, err := from.Claim(ctx, recipientPub, "sample-file-3"); return err },
	} {
		err := op()
		var httpErr *mailbox.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Status != 403 {
			t.Fatalf("expected revocation, got %v", err)
		}
	}
	k.Expires = time.Now().Add(time.Hour).Unix()
	if _, err = mailbox.BuildForPrekey(h, body, sender, recipientPub, k); err == nil {
		t.Fatal("accepted altered prekey")
	}
}

func TestConsumeOfflineKeyOnlyAfterCommitAndReceipt(t *testing.T) {
	s, err := relay.New(relay.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	a := NewApp()
	a.e2eKeys, err = e2e.Generate()
	if err != nil {
		t.Fatal(err)
	}
	a.knownPeers, err = e2e.LoadKnownPeers(filepath.Join(t.TempDir(), "peers.json"))
	if err != nil {
		t.Fatal(err)
	}
	a.myID = "recipient"
	sender, err := e2e.Generate()
	if err != nil {
		t.Fatal(err)
	}
	a.store = store.New(filepath.Join(t.TempDir(), "messages.json"))
	defer a.store.Close()
	ring, err := readPrekeys(filepath.Join(t.TempDir(), "ring.json"))
	if err != nil {
		t.Fatal(err)
	}
	k, priv, err := mailbox.NewPrekey(a.e2eKeys.PrivateKey(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h := mailbox.Header{ID: "stored-letter", From: "peer", Kind: "chat", Text: "test"}
	blob, err := mailbox.BuildForPrekey(h, nil, sender.PrivateKey(), a.e2eKeys.SignPublic, k)
	if err != nil {
		t.Fatal(err)
	}
	id := mailbox.PrekeyID(blob)
	ring.keys[id] = localPrekey{Key: k, Private: priv, Published: true}
	if err = ring.save(); err != nil {
		t.Fatal(err)
	}
	if err = a.store.Add(store.Message{ID: h.ID, PeerID: h.From, Text: h.Text}); err != nil {
		t.Fatal(err)
	}
	if a.handleStoredEnvelope(blob, ring) || len(ring.keys[id].Private) == 0 {
		t.Fatal("discarded private key before receipt")
	}
	a.clientConf = &wgconfig.ClientConfig{RelayAddr: "test"}
	a.mb = mailbox.NewClient(ts.URL, a.e2eKeys.PrivateKey())
	a.mbAddr = "test"
	a.connected = true
	if !a.handleStoredEnvelope(blob, ring) {
		t.Fatal("could not deposit receipt")
	}
	ring, err = readPrekeys(ring.path)
	if err != nil {
		t.Fatal(err)
	}
	if len(ring.keys[id].Private) != 0 || !a.handleStoredEnvelope(blob, ring) {
		t.Fatal("consumed key reused")
	}
	receipts, err := mailbox.NewClient(ts.URL, sender.PrivateKey()).List(context.Background())
	if err != nil || len(receipts) != 1 || len(a.store.Messages(h.From)) != 1 {
		t.Fatal("duplicate message or missing receipt", err)
	}
}
