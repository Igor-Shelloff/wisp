package main

import (
	"path/filepath"
	"testing"
	"wisp/internal/e2e"
	"wisp/internal/store"
	"wisp/internal/wgconfig"
)

func TestReactionScopeAndOrdering(t *testing.T) {
	a := NewApp()
	a.myID = "owner"
	a.clientConf = &wgconfig.ClientConfig{ServerPublicKey: "test"}
	dir := t.TempDir()
	a.store = store.New(filepath.Join(dir, "messages.json"))
	defer a.store.Close()
	var err error
	a.knownPeers, err = e2e.LoadKnownPeers(filepath.Join(dir, "peers.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"peer", "other"} {
		signer, _ := e2e.Generate()
		if _, _, err := a.knownPeers.Update(id, id, signer.SignPublic); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.store.Add(store.Message{ID: "first", PeerID: "peer", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	a.receiveReaction("other", "", "first", "🔥", 1)
	a.receiveReaction("peer", "g:other", "first", "🔥", 2)
	a.receiveReaction("peer", "", "first", "not an emoji", 3)
	if m, _ := a.store.GetMessage("first"); len(m.Reactions) != 0 {
		t.Fatal("wrong actor, scope or reaction")
	}
	a.receiveReaction("peer", "", "first", "🔥", 1)
	if m, _ := a.store.GetMessage("first"); toMessageView(m).Reactions["peer"] != "🔥" {
		t.Fatal("valid reaction lost")
	}
	a.receiveReaction("peer", "", "first", "", 2)
	a.receiveReaction("peer", "", "first", "🔥", 1)
	if m, _ := a.store.GetMessage("first"); len(toMessageView(m).Reactions) > 0 {
		t.Fatal("stale reaction after removal")
	}
	if err := a.store.QueueReaction("first", "owner", "👍", "test", map[string]string{"peer": "key"}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.QueueReaction("first", "owner", "🔥", "test", map[string]string{"peer": "key"}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.FinishReaction("first", "owner", 1, nil); err != nil {
		t.Fatal(err)
	}
	pending := a.store.GetPending()
	if len(pending) != 1 || pending[0].Reactions["owner"].Emoji != "🔥" || pending[0].Pending {
		t.Fatal("stale completion, or message queued again")
	}
	if a.canSendReaction(pending[0], "peer") {
		t.Fatal("sent to changed key")
	}
	if err := a.store.FinishReaction("first", "owner", 2, nil); err != nil {
		t.Fatal(err)
	}
	if len(a.store.GetPending()) != 0 {
		t.Fatal("reaction stayed queued")
	}
}
