package main

import (
	"errors"
	"io"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wisp/internal/delqueue"
	"wisp/internal/e2e"
	"wisp/internal/mailbox"
	"wisp/internal/store"
	"wisp/internal/transfer"
)

const (
	replyDeletedMarker = "@deleted"
	deleteRequestTTL   = 30 * 24 * time.Hour
	maxDeleteBatch     = 200
)

func deleteQueuePath() string { return filepath.Join(configDir(), "delete_queue.json") }

type DeleteResult struct {
	Deleted int `json:"deleted"`
	Skipped int `json:"skipped"`
}

func (a *App) isAdminKey(id string) bool {
	pub := a.adminPub()
	if pub == nil {
		return false
	}
	kp, ok := a.knownPeers.Get(id)
	return ok && e2e.PubEquals(kp.SignPub, pub)
}

func (a *App) deleteAuthorized(by string, m store.Message) bool {
	switch {
	case isChannelPeer(m.PeerID):
		e, ok := a.channels.Get(channelIDOf(m.PeerID))
		if !ok {
			return false
		}
		return (by != "" && by == m.Author) || by == e.Record.Owner().ID || a.isAdminKey(by)
	case isGroupPeer(m.PeerID):
		e, ok := a.groups.Get(groupIDOf(m.PeerID))
		if !ok {
			return false
		}
		return (by != "" && by == m.Author) || by == e.Record.Creator
	default:
		return by == m.PeerID
	}
}

func (a *App) canDeleteForAll(m store.Message) bool {
	a.mu.Lock()
	myID := a.myID
	a.mu.Unlock()
	switch {
	case isChannelPeer(m.PeerID):
		e, ok := a.channels.Get(channelIDOf(m.PeerID))
		if !ok || !e.Active {
			return false
		}
		return (m.Author == myID && e.Record.IsPublisher(myID)) || e.Record.Owner().ID == myID || a.isAdmin()
	case isGroupPeer(m.PeerID):
		e, ok := a.groups.Get(groupIDOf(m.PeerID))
		if !ok || !e.Active {
			return false
		}
		return m.Author == myID || e.Record.Creator == myID
	default:
		return true
	}
}

func (a *App) CanDeleteForAll(peerID string, ids []string) bool {
	if len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		m, ok := a.store.GetMessage(id)
		if !ok || m.PeerID != peerID || !a.canDeleteForAll(m) {
			return false
		}
	}
	return true
}

func (a *App) DeleteMessages(peerID string, ids []string, forEveryone bool) (DeleteResult, error) {
	if len(ids) == 0 || len(ids) > 500 {
		return DeleteResult{}, errors.New("nothing to delete")
	}
	var del []string
	skipped := 0
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		m, ok := a.store.GetMessage(id)
		if !ok || m.PeerID != peerID || (forEveryone && !a.canDeleteForAll(m)) {
			skipped++
			continue
		}
		del = append(del, id)
	}
	if len(del) == 0 {
		return DeleteResult{Skipped: skipped}, nil
	}
	if _, err := a.store.DeleteMessages(del, ""); err != nil {
		return DeleteResult{}, err
	}
	a.afterDelete(peerID, del)
	if forEveryone {
		a.queueDeleteRequests(peerID, del)
	}
	return DeleteResult{Deleted: len(del), Skipped: skipped}, nil
}

func (a *App) afterDelete(convKey string, ids []string) {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	for _, m := range a.store.ScrubReplies(convKey, set, replyDeletedMarker) {
		runtime.EventsEmit(a.ctx, "message:updated", toMessageView(m))
	}
	runtime.EventsEmit(a.ctx, "message:deleted", map[string]interface{}{"peerId": convKey, "ids": ids})
	go a.refreshTray()
}

func (a *App) addIncomingBody(msg store.Message, body io.Reader, size int64) (bool, error) {
	if t, ok := a.store.Tombstone(msg.ID); ok {
		if t.By == "" || a.deleteAuthorized(t.By, msg) {
			return false, nil
		}
	}
	if body != nil {
		return a.store.AddAttachment(msg, body, size)
	}
	return a.store.AddIfNew(msg)
}

func (a *App) queueDeleteRequests(convKey string, ids []string) {
	a.mu.Lock()
	myID := a.myID
	a.mu.Unlock()

	var scope string
	var targets []string
	switch {
	case isChannelPeer(convKey):
		e, ok := a.channels.Get(channelIDOf(convKey))
		if !ok {
			return
		}
		scope, targets = convKey, e.Seen
	case isGroupPeer(convKey):
		e, ok := a.groups.Get(groupIDOf(convKey))
		if !ok {
			return
		}
		scope, targets = groupIDOf(convKey), e.Record.OthersThan(myID)
	default:
		scope, targets = "", []string{convKey}
	}
	a.queueDeleteItems(scope, ids, targets)
}

func (a *App) queueDeleteItems(scope string, ids, targets []string) {
	if len(targets) == 0 || len(ids) == 0 {
		return
	}
	for len(ids) > 0 {
		n := len(ids)
		if n > maxDeleteBatch {
			n = maxDeleteBatch
		}
		_ = a.delq.Add(delqueue.Item{ID: newUUID(), Scope: scope, IDs: ids[:n], Targets: targets})
		ids = ids[n:]
	}
	go a.runDeleteQueue()
}

func (a *App) runDeleteQueue() {
	if a.delq == nil || !a.beginGroupWork("dq") {
		return
	}
	defer a.endGroupWork("dq")
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	if !connected {
		return
	}
	_ = a.delq.Prune(time.Now(), deleteRequestTTL)
	for _, it := range a.delq.Pending() {
		for _, t := range it.Targets {
			if a.sendDelete(t, it) == nil {
				_ = a.delq.Done(it.ID, t)
			}
		}
	}
}

func (a *App) sendDelete(peerID string, it delqueue.Item) error {
	a.mu.Lock()
	p, online := a.peersByID[peerID]
	a.mu.Unlock()
	if online {
		hdr := transfer.Header{Type: "delete", GroupID: it.Scope, ReadMsgIDs: it.IDs, MessageID: newUUID(), Timestamp: time.Now().Unix()}
		if transfer.Dialer(a.dialTunnel).SendHeader(p.IP, p.TCPPort, p.ID, a.myID, hdr, a.e2eKeys, a.knownPeers) == nil {
			return nil
		}
	}
	return a.sendMailbox(peerID, mailbox.Header{Kind: "delete", GroupID: it.Scope, ReadIDs: it.IDs}, nil)
}

func (a *App) onDeleteRequest(from, scope string, ids []string) {
	if len(ids) == 0 {
		return
	}
	if len(ids) > maxDeleteBatch {
		ids = ids[:maxDeleteBatch]
	}
	var convKey string
	switch {
	case scope == "":
		if _, ok := a.knownPeers.Get(from); !ok {
			return
		}
		convKey = from
	case isChannelPeer(scope):
		if a.channelCheck(channelIDOf(scope), from) != groupOK && !a.isAdminKey(from) {
			return
		}
		convKey = scope
	default:
		if a.groupCheck(scope, from) != groupOK {
			return
		}
		convKey = groupKey(scope)
	}

	a.mu.Lock()
	myID := a.myID
	a.mu.Unlock()

	var deleted, mine []string
	var unknown []store.Tombstone
	for _, id := range ids {
		if !mailbox.ValidID(id) {
			continue
		}
		m, ok := a.store.GetMessage(id)
		if !ok {

			unknown = append(unknown, store.Tombstone{ID: id, By: from})
			continue
		}
		if m.PeerID != convKey || !a.deleteAuthorized(from, m) {
			continue
		}
		deleted = append(deleted, id)
		if m.Author != "" && m.Author == myID {
			mine = append(mine, id)
		}
	}
	if len(unknown) > 0 {
		_ = a.store.AddTombstones(unknown)
	}
	if len(deleted) > 0 {
		if _, err := a.store.DeleteMessages(deleted, from); err == nil {
			a.afterDelete(convKey, deleted)
		}
	}

	if isChannelPeer(scope) && len(mine) > 0 && from != myID {
		if e, ok := a.channels.Get(channelIDOf(scope)); ok {
			var targets []string
			for _, id := range e.Seen {
				if id != from {
					targets = append(targets, id)
				}
			}
			a.queueDeleteItems(scope, mine, targets)
		}
	}
}
