package main

import (
	"encoding/base64"
	"errors"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"wisp/internal/mailbox"
	"wisp/internal/store"
	"wisp/internal/transfer"
)

func validReaction(value string) bool {
	switch value {
	case "", "🔥", "👍", "❤️", "😂", "✅":
		return true
	}
	return false
}

func (a *App) reactionAllowed(m store.Message, id string) bool {
	if id == "" || id == a.myID || !a.canDeliver(m, id) {
		return false
	}
	switch {
	case isChannelPeer(m.PeerID):
		if !m.FromMe {
			return id == m.Author && a.channelCheck(channelIDOf(m.PeerID), id) == groupOK
		}
		e, ok := a.channels.Get(channelIDOf(m.PeerID))
		return ok && e.Active && e.Record.IsPublisher(a.myID) && m.RecipientKeys[id] != ""
	case isGroupPeer(m.PeerID):
		return (m.RecipientKeys != nil || !m.FromMe && id == m.Author) && a.groupAllowsDelivery(groupIDOf(m.PeerID), id)
	default:
		return id == m.PeerID
	}
}

func (a *App) SetReaction(id, emoji string) error {
	m, ok := a.store.GetMessage(id)
	if !ok || !validReaction(emoji) || m.Pending || (isChannelPeer(m.PeerID) && m.FromMe) {
		return errors.New("reaction unavailable")
	}
	ids := []string{m.PeerID}
	if isChannelPeer(m.PeerID) {
		ids = []string{m.Author}
	}
	if isGroupPeer(m.PeerID) {
		e, ok := a.groups.Get(groupIDOf(m.PeerID))
		if !ok {
			return errors.New("group unavailable")
		}
		ids = e.Record.OthersThan(a.myID)
	}
	keys := make(map[string]string)
	for _, recipient := range ids {
		if a.reactionAllowed(m, recipient) {
			kp, _ := a.knownPeers.Get(recipient)
			keys[recipient] = base64.StdEncoding.EncodeToString(kp.SignPub)
		}
	}
	if len(keys) == 0 {
		return errors.New("no eligible recipients")
	}
	if err := a.store.QueueReaction(id, a.myID, emoji, a.networkID(), keys); err != nil {
		return err
	}
	a.notifyMessageUpdate(id)
	go a.processPendingMessages()
	return nil
}

func (a *App) canSendReaction(m store.Message, id string) bool {
	if m.ReactionNetwork == "" || m.ReactionNetwork != a.networkID() || !a.reactionAllowed(m, id) {
		return false
	}
	kp, ok := a.knownPeers.Get(id)
	return ok && m.ReactionQueue[id] == base64.StdEncoding.EncodeToString(kp.SignPub)
}

func (a *App) deliverReaction(m store.Message) {
	scope := ""
	if isChannelPeer(m.PeerID) || isGroupPeer(m.PeerID) {
		scope = m.PeerID
	}
	r := m.Reactions[a.myID]
	remaining := make(map[string]string)
	for id, key := range m.ReactionQueue {
		current, ok := a.store.GetMessage(m.ID)
		if !ok || current.Reactions[a.myID].Version != r.Version {
			return
		}
		if !a.canSendReaction(current, id) {
			continue
		}
		a.mu.Lock()
		peer, online := a.peersByID[id]
		a.mu.Unlock()
		h := transfer.Header{Type: "reaction", GroupID: scope, MessageID: m.ID, Content: r.Emoji, ReactionVersion: r.Version}
		if online && transfer.Dialer(a.dialTunnel).SendHeader(peer.IP, peer.TCPPort, id, a.myID, h, a.e2eKeys, a.knownPeers) == nil {
			continue
		}
		if err := a.sendMailbox(id, mailbox.Header{Kind: "reaction", GroupID: scope, ReadIDs: []string{m.ID}, Text: r.Emoji, ReactionVersion: r.Version}, nil); err != nil {
			remaining[id] = key
		}
	}
	if len(remaining) != len(m.ReactionQueue) && a.store.FinishReaction(m.ID, a.myID, r.Version, remaining) == nil {
		a.notifyMessageUpdate(m.ID)
	}
}

func (a *App) receiveReaction(from, scope, id, value string, version uint64) bool {
	if !validReaction(value) || version == 0 || len(id) > 64 {
		return true
	}
	m, ok := a.store.GetMessage(id)
	if !ok || m.Reactions[from].Version >= version {
		return true
	}
	if isGroupPeer(m.PeerID) || isChannelPeer(m.PeerID) {
		if scope != m.PeerID || (isChannelPeer(scope) && !m.FromMe) {
			return true
		}
	} else if scope != "" {
		return true
	}
	if !a.reactionAllowed(m, from) {
		return true
	}
	if a.store.AcceptReaction(id, from, store.Reaction{Emoji: value, Version: version}) != nil {
		return false
	}
	a.notifyMessageUpdate(id)
	return true
}

func (a *App) SignalTyping(id string) {
	a.mu.Lock()
	p, online := a.peersByID[id]
	if !online || a.activeChat != id || time.Since(a.lastTyping) < 2500*time.Millisecond {
		a.mu.Unlock()
		return
	}
	a.lastTyping = time.Now()
	a.mu.Unlock()
	if a.windowHidden() || !a.GetAppSettings().ShareTyping || a.checkDirectRecipient(id) != nil {
		return
	}
	_ = transfer.Dialer(a.dialTunnel).SendHeader(p.IP, p.TCPPort, id, a.myID, transfer.Header{Type: "typing"}, a.e2eKeys, a.knownPeers)
}

func (a *App) receiveTyping(id string) {
	a.mu.Lock()
	active := a.activeChat == id
	a.mu.Unlock()
	if active && !a.windowHidden() && a.checkDirectRecipient(id) == nil {
		runtime.EventsEmit(a.ctx, "peer:typing", id)
	}
}
