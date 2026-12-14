package main

import (
	"path/filepath"
	"testing"
	"wisp/internal/e2e"
	"wisp/internal/mailbox"
	"wisp/internal/store"
)

func TestMailboxKeepsUncommittedMessage(t *testing.T) {
	recipient, err := e2e.Generate()
	if err != nil {
		t.Fatal(err)
	}
	sender, err := e2e.Generate()
	if err != nil {
		t.Fatal(err)
	}
	known, err := e2e.LoadKnownPeers(filepath.Join(t.TempDir(), "peers.json"))
	if err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	a.e2eKeys = recipient
	a.knownPeers = known
	path := filepath.Join(t.TempDir(), "messages.json")
	a.store = store.New(path)
	if err := a.store.Close(); err != nil {
		t.Fatal(err)
	}
	h := mailbox.Header{ID: "11111111-2222-3333-4444-555555555555", From: "peer", Kind: "chat", Text: "hello"}
	blob, err := mailbox.Build(h, nil, sender.PrivateKey(), recipient.SignPublic)
	if err != nil {
		t.Fatal(err)
	}
	if a.handleStoredEnvelope(blob, nil) {
		t.Fatal("mailbox may delete an uncommitted message")
	}
	a.store = store.New(path)
	if err := a.store.Add(store.Message{ID: h.ID, PeerID: h.From, Text: h.Text}); err != nil {
		t.Fatal(err)
	}
	if a.handleStoredEnvelope(blob, nil) || len(a.store.Messages(h.From)) != 1 {
		t.Fatal("delivery without a receipt must remain retryable and idempotent")
	}
}
