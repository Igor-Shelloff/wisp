package main

import (
	"encoding/base64"
	"path/filepath"
	"testing"
	"wisp/internal/e2e"
	"wisp/internal/store"
)

func TestAcknowledgementSnapshot(t *testing.T) {
	a := NewApp()
	a.store = store.New(filepath.Join(t.TempDir(), "messages.json"))
	defer a.store.Close()
	known, err := e2e.LoadKnownPeers(filepath.Join(t.TempDir(), "peers.json"))
	if err != nil {
		t.Fatal(err)
	}
	a.knownPeers = known
	signer, _ := e2e.Generate()
	if _, _, err = known.Update("member", "Member", signer.SignPublic); err != nil {
		t.Fatal(err)
	}
	if _, _, err = known.Update("other", "Other", signer.SignPublic); err != nil {
		t.Fatal(err)
	}
	m := store.Message{ID: "notice", PeerID: channelKey("news"), FromMe: true, RequireAck: true, RecipientKeys: map[string]string{"member": base64.StdEncoding.EncodeToString(signer.SignPublic)}}
	if err = a.store.Add(m); err != nil {
		t.Fatal(err)
	}
	a.receiveNoticeAck("other", m.PeerID, m.ID)
	a.receiveNoticeAck("member", channelKey("elsewhere"), m.ID)
	if got, _ := a.store.GetMessage(m.ID); len(got.Acknowledged) != 0 {
		t.Fatal("unapproved acknowledgement")
	}
	for range 2 {
		if !a.receiveNoticeAck("member", m.PeerID, m.ID) {
			t.Fatal("rejected")
		}
	}
	if got, _ := a.store.GetMessage(m.ID); len(got.Acknowledged) != 1 || got.Acknowledged[0] != "member" {
		t.Fatal(got)
	}
}
func TestMentions(t *testing.T) {
	for text, want := range map[string]bool{"@Ира!": true, "привет, @ира": true, "(@ALL)": true, "@Ирина": false, "a@ира": false, "@all_staff": false} {
		if mentioned(text, "Ира") != want {
			t.Fatal(text)
		}
	}
}

func TestFileSelectionRequiresOSDialog(t *testing.T) {
	a := NewApp()
	a.selection = fileSelection{peer: "selected", token: "test"}
	if err := a.SendReviewedFile("other", "test", "", ""); err == nil {
		t.Fatal("wrong peer")
	}
	if err := a.SendReviewedFile("selected", "arbitrary.txt", "", ""); err == nil {
		t.Fatal("path accepted")
	}
	if err := a.SendReviewedFile("selected", "test", "", ""); err == nil {
		t.Fatal("expired selection")
	}
}
