package main

import (
	"strings"
	"unicode"
	"wisp/internal/store"
)

func (a *App) ChatPreferences(peer string) (store.Preferences, error) {
	return a.store.Preferences(peer)
}
func (a *App) SaveChatPreferences(peer, notifications, pin string) error {
	return a.store.SavePreferences(peer, store.Preferences{Notifications: notifications, Pin: pin})
}

func mentioned(text, name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	boundary := func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) && r != '_' && r != '@' }
	chars := []rune(text)
	for i, c := range chars {
		if c != '@' || i > 0 && !boundary(chars[i-1]) {
			continue
		}
		for _, word := range []string{name, "all"} {
			end := i + 1 + len([]rune(word))
			if end <= len(chars) && (end == len(chars) || boundary(chars[end])) && strings.EqualFold(string(chars[i+1:end]), word) {
				return true
			}
		}
	}
	return false
}

func (a *App) notifyMessage(m store.Message) {
	p, err := a.store.Preferences(m.PeerID)
	if err != nil || p.Notifications == "mute" {
		return
	}
	a.mu.Lock()
	name := a.myName
	a.mu.Unlock()
	if p.Notifications != "mentions" || mentioned(m.Text, name) {
		a.queueAlert(m.PeerID, m.ID)
	}
}
