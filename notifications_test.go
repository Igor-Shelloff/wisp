package main

import (
	"path/filepath"
	"strings"
	"testing"
	"wisp/internal/store"
)

func TestTrayPrivacyAndFocus(t *testing.T) {
	a := NewApp()
	a.myName = "Ира"
	a.activeChat = "peer"
	a.store = store.New(filepath.Join(t.TempDir(), "messages.json"))
	defer a.store.Close()
	for _, m := range []store.Message{{ID: "one", PeerID: "peer", Text: "private"}, {ID: "two", PeerID: "peer", Text: "@Ира, привет"}} {
		if err := a.store.Add(m); err != nil {
			t.Fatal(err)
		}
	}
	list := []alert{{peer: "peer", message: "one"}, {peer: "peer", message: "one"}, {peer: "peer", message: "two"}}
	if a.alertBody(list, AppSettings{}) != "" {
		t.Fatal("alert for focused chat")
	}
	a.hidden.Store(true)
	a.MarkRead("peer")
	if got := a.alertBody(list, AppSettings{}); got != "2 новых сообщения" {
		t.Fatalf("tray burst %q", got)
	}
	if a.alertBody(list, AppSettings{DisableNotifications: true}) != "" {
		t.Fatal("disabled notifications")
	}
	if got := a.alertBody(list[:1], AppSettings{}); got != "Новое сообщение" {
		t.Fatal("content in default preview", got)
	}
	if got := a.alertBody(list[:1], AppSettings{NotificationPreview: true}); got != "private" {
		t.Fatal("optional preview", got)
	}
	if !a.trayState().Unread {
		t.Fatal("tray badge missing")
	}
	a.hidden.Store(false)
	a.SetWindowFocused(false)
	a.MarkRead("peer")
	if err := a.SaveChatPreferences("peer", "mentions", ""); err != nil {
		t.Fatal(err)
	}
	if got := a.alertBody(list, AppSettings{NotificationPreview: true}); got != "@Ира, привет" {
		t.Fatal("mention lost", got)
	}
	if err := a.SaveChatPreferences("peer", "mute", ""); err != nil {
		t.Fatal(err)
	}
	if got := a.alertBody(list, AppSettings{}); got != "" {
		t.Fatal("mute ignored", got)
	}
	if err := a.SaveChatPreferences("peer", "", ""); err != nil {
		t.Fatal(err)
	}
	a.store.MarkRead("peer")
	if a.trayState().Unread || a.alertBody(list, AppSettings{}) != "" {
		t.Fatal("alert after read")
	}
}
func TestNotificationActivation(t *testing.T) {
	var n notificationCenter
	first := n.remember("private-peer", 0)
	if first == "" || strings.Contains(first, "private-peer") || n.targets[first] != "private-peer" {
		t.Fatal("activation mapping")
	}
	for i := 0; i < 130; i++ {
		n.remember("another", 0)
	}
	if len(n.targets) > 128 || n.targets[first] != "" {
		t.Fatal("unbounded token map")
	}
	n.reset()
	if len(n.targets) > 0 || n.remember("old", 0) != "" {
		t.Fatal("token from wiped profile")
	}
}

func TestNotificationLanguages(t *testing.T) {
	a := NewApp()
	for _, lang := range []string{"ru", "en", "de", "es", "fr", "pt-BR"} {
		a.lang = lang
		for key := range trayTexts["en"] {
			if trayTexts[lang][key] == "" {
				t.Errorf("missing %s.%s", lang, key)
			}
		}
		if a.notificationText(1, "") != trayTexts[lang]["one"] || a.notificationText(7, "") != "7 "+trayTexts[lang]["many"] {
			t.Errorf("wrong notification language %s", lang)
		}
	}
}
