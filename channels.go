package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wisp/internal/channels"
	"wisp/internal/e2e"
	"wisp/internal/store"
	"wisp/internal/transfer"
)

const channelPrefix = "c:"

func isChannelPeer(id string) bool     { return strings.HasPrefix(id, channelPrefix) }
func channelKey(cid string) string     { return channelPrefix + cid }
func channelIDOf(peerID string) string { return strings.TrimPrefix(peerID, channelPrefix) }
func channelsPath() string             { return filepath.Join(configDir(), "channels.json") }

func (a *App) adminPub() ed25519.PublicKey {
	a.mu.Lock()
	s := ""
	if a.clientConf != nil {
		s = a.clientConf.AdminSignPub
	}
	a.mu.Unlock()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return ed25519.PublicKey(b)
}

type ChannelPersonView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
}

type ChannelDetail struct {
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	OwnerID   string              `json:"ownerId"`
	OwnerName string              `json:"ownerName"`
	Editors   []ChannelPersonView `json:"editors"`
	IsOwner   bool                `json:"isOwner"`
	IsAdmin   bool                `json:"isAdmin"`
	CanManage bool                `json:"canManage"`
	CanPost   bool                `json:"canPost"`
	Disbanded bool                `json:"disbanded"`
}

func (a *App) GetChannel(channelID string) (ChannelDetail, error) {
	cid := channelIDOf(channelID)
	e, ok := a.channels.Get(cid)
	if !ok {
		return ChannelDetail{}, errors.New("unknown channel")
	}
	a.mu.Lock()
	myID, myName := a.myID, a.myName
	online := make(map[string]bool, len(a.peersByID))
	for id := range a.peersByID {
		online[id] = true
	}
	a.mu.Unlock()
	known := a.knownPeers.List()
	nameOf := func(m channels.Member) string {
		if m.ID == myID {
			return myName
		}
		if kp, ok := known[m.ID]; ok && kp.Name != "" {
			return kp.Name
		}
		if m.Name != "" {
			return m.Name
		}
		return shortID(m.ID)
	}

	owner := e.Record.Owner()
	isAdmin := a.isAdmin()
	d := ChannelDetail{
		ID: channelKey(cid), Name: e.Record.Name, OwnerID: owner.ID, OwnerName: nameOf(owner),
		IsOwner: owner.ID == myID, IsAdmin: isAdmin, Disbanded: e.Record.Disbanded,
	}
	d.CanManage = e.Active && (d.IsOwner || isAdmin)
	d.CanPost = e.Active && e.Record.IsPublisher(myID)
	for _, m := range e.Record.Editors {
		d.Editors = append(d.Editors, ChannelPersonView{ID: m.ID, Name: nameOf(m), Online: online[m.ID] || m.ID == myID})
	}
	return d, nil
}

func (a *App) CreateChannel(name string) (string, error) {
	if err := a.dataProblem(); err != nil {
		return "", err
	}
	if !a.isAdmin() {
		return "", errors.New("only the administrator can do this")
	}
	adminPub := a.adminPub()
	if adminPub == nil {
		return "", errors.New("administrator key is missing")
	}
	name = channels.CleanName(name)
	if name == "" {
		return "", errors.New("channel name required")
	}
	a.mu.Lock()
	myID, myName := a.myID, a.myName
	a.mu.Unlock()

	cid := newUUID()
	priv := a.e2eKeys.PrivateKey()
	rec := channels.Record{ID: cid, Name: name, Version: 1}
	rec.Grant = channels.NewGrant(cid, 1, channels.Member{ID: myID, Name: myName, Pub: a.ownPubB64()}, priv)
	rec.Sign(channels.ByAdmin, priv)
	if err := rec.Verify(adminPub); err != nil {
		return "", err
	}
	if err := a.channels.Put(channels.Entry{Record: rec, Active: true}); err != nil {
		return "", err
	}
	go a.channelSync()
	runtime.EventsEmit(a.ctx, "channels:updated", cid)
	return channelKey(cid), nil
}

func (a *App) mutateChannel(channelID string, adminOnly bool, mutate func(rec *channels.Record) error) error {
	if err := a.dataProblem(); err != nil {
		return err
	}
	cid := channelIDOf(channelID)
	a.channelMu.Lock()
	defer a.channelMu.Unlock()

	e, ok := a.channels.Get(cid)
	if !ok {
		return errors.New("unknown channel")
	}
	if !e.Active {
		return errors.New("channel is not active")
	}
	adminPub := a.adminPub()
	if adminPub == nil {
		return errors.New("administrator key is missing")
	}
	a.mu.Lock()
	myID := a.myID
	a.mu.Unlock()
	isAdmin := a.isAdmin()
	if adminOnly && !isAdmin {
		return errors.New("only the administrator can do this")
	}
	if !isAdmin && e.Record.Owner().ID != myID {
		return errors.New("only the channel owner can do this")
	}
	signer := channels.ByOwner
	if isAdmin {
		signer = channels.ByAdmin
	}

	rec := e.Record.Clone()
	if err := mutate(&rec); err != nil {
		return err
	}
	rec.Version = e.Record.Version + 1
	rec.Sign(signer, a.e2eKeys.PrivateKey())
	if err := rec.Verify(adminPub); err != nil {
		return err
	}

	unsent := append([]string(nil), e.Seen...)
	if err := a.channels.Put(channels.Entry{Record: rec, Active: !rec.Disbanded, Unsent: unsent, Seen: e.Seen}); err != nil {
		return err
	}
	go a.deliverChannelUpdates(cid)
	runtime.EventsEmit(a.ctx, "channels:updated", cid)
	return nil
}

func (a *App) RenameChannel(channelID, name string) error {
	name = channels.CleanName(name)
	if name == "" {
		return errors.New("channel name required")
	}
	return a.mutateChannel(channelID, false, func(rec *channels.Record) error {
		rec.Name = name
		return nil
	})
}

func (a *App) SetChannelEditors(channelID string, editorIDs []string) error {
	return a.mutateChannel(channelID, false, func(rec *channels.Record) error {
		var editors []channels.Member
		seen := map[string]bool{rec.Owner().ID: true}
		for _, id := range editorIDs {
			if seen[id] || isGroupPeer(id) || isChannelPeer(id) {
				continue
			}
			seen[id] = true
			m, err := a.groupMember(id)
			if err != nil {
				return err
			}
			editors = append(editors, channels.Member{ID: m.ID, Name: m.Name, Pub: m.Pub})
		}
		if len(editors) > channels.MaxEditors {
			return errors.New("too many editors")
		}
		rec.Editors = editors
		return nil
	})
}

func (a *App) TransferChannel(channelID, newOwnerID string) error {
	return a.mutateChannel(channelID, true, func(rec *channels.Record) error {
		a.mu.Lock()
		myID, myName := a.myID, a.myName
		a.mu.Unlock()
		var owner channels.Member
		if newOwnerID == myID {
			owner = channels.Member{ID: myID, Name: myName, Pub: a.ownPubB64()}
		} else {
			m, err := a.groupMember(newOwnerID)
			if err != nil {
				return err
			}
			owner = channels.Member{ID: m.ID, Name: m.Name, Pub: m.Pub}
		}
		if owner.ID == rec.Owner().ID {
			return nil
		}
		rec.Grant = channels.NewGrant(rec.ID, rec.Epoch()+1, owner, a.e2eKeys.PrivateKey())
		kept := rec.Editors[:0:0]
		for _, m := range rec.Editors {
			if m.ID != owner.ID {
				kept = append(kept, m)
			}
		}
		rec.Editors = kept
		return nil
	})
}

func (a *App) DisbandChannel(channelID string) error {
	return a.mutateChannel(channelID, true, func(rec *channels.Record) error {
		rec.Disbanded = true
		return nil
	})
}

func (a *App) deliverChannelUpdates(cid string) {
	if !a.beginGroupWork("cu:" + cid) {
		return
	}
	defer a.endGroupWork("cu:" + cid)

	e, ok := a.channels.Get(cid)
	if !ok || len(e.Unsent) == 0 {
		return
	}
	recJSON, err := json.Marshal(e.Record)
	if err != nil {
		return
	}
	var remaining []string
	for _, id := range e.Unsent {
		if a.sendGroupControl(id, "channel_update", channelKey(cid), string(recJSON)) != nil {
			remaining = append(remaining, id)
		}
	}
	if len(remaining) == len(e.Unsent) {
		return
	}
	if cur, ok := a.channels.Get(cid); ok && cur.Record.Version == e.Record.Version {
		_ = a.channels.SetUnsent(cid, remaining)
	}
}

func (a *App) retryChannelUpdates() {
	for _, e := range a.channels.List() {
		if len(e.Unsent) > 0 {
			go a.deliverChannelUpdates(e.Record.ID)
		}
	}
}

func (a *App) channelSync() {
	if a.channels == nil {
		return
	}
	a.mu.Lock()
	myID, connected := a.myID, a.connected
	a.mu.Unlock()
	if !connected {
		return
	}
	isAdmin := a.isAdmin()
	known := a.knownPeers.List()
	for _, e := range a.channels.List() {
		if !e.Active || !(e.Record.IsPublisher(myID) || isAdmin) {
			continue
		}
		seen := make(map[string]bool, len(e.Seen))
		for _, id := range e.Seen {
			seen[id] = true
		}
		var fresh []string
		for id, kp := range known {
			if id == myID || seen[id] || len(kp.SignPub) == 0 || len(kp.PendingSignPub) > 0 || a.checkDirectRecipient(id) != nil {
				continue
			}
			if len(e.Seen)+len(fresh) >= channels.MaxRecipients {
				break
			}
			fresh = append(fresh, id)
		}
		if len(fresh) == 0 {
			continue
		}
		sort.Strings(fresh)
		_ = a.channels.AddRecipients(e.Record.ID, fresh)
		a.queueRecentChannelPosts(e.Record.ID, fresh)
		go a.deliverChannelUpdates(e.Record.ID)
	}
}

func (a *App) queueRecentChannelPosts(cid string, fresh []string) {
	cutoff := time.Now().Add(-channels.RecentWindow)
	var mine []store.Message
	for _, m := range a.store.Messages(channelKey(cid)) {
		if m.FromMe && m.RecipientKeys == nil && m.Timestamp.After(cutoff) {
			mine = append(mine, m)
		}
	}
	if len(mine) > channels.RecentPosts {
		mine = mine[len(mine)-channels.RecentPosts:]
	}
	for _, m := range mine {
		cur, ok := a.store.GetMessage(m.ID)
		if !ok {
			continue
		}
		have := make(map[string]bool, len(cur.Undelivered))
		list := append([]string(nil), cur.Undelivered...)
		for _, id := range list {
			have[id] = true
		}
		for _, id := range fresh {
			if !have[id] {
				list = append(list, id)
			}
		}
		_ = a.store.SetUndelivered(m.ID, list)
		go a.deliverChannelMessage(m.ID)
	}
}

func (a *App) sendChannelMessage(peerID, text, replyToID, replyToText string) error {
	return a.queueChannelPost(store.Message{PeerID: peerID, Text: text, ReplyToID: replyToID, ReplyToText: replyToText})
}

func (a *App) queueChannelPost(msg store.Message) error {
	cid := channelIDOf(msg.PeerID)
	e, ok := a.channels.Get(cid)
	if !ok || !e.Active {
		return errors.New("channel is not active")
	}
	a.mu.Lock()
	configured, myID, myName := a.clientConf != nil, a.myID, a.myName
	a.mu.Unlock()
	if !configured {
		return errors.New("no config")
	}
	if !e.Record.IsPublisher(myID) {
		return errors.New("only channel publishers can post")
	}
	a.channelSync()
	if cur, ok := a.channels.Get(cid); ok {
		e = cur
	}

	if !e.Active || !e.Record.IsPublisher(myID) {
		return errors.New("only channel publishers can post")
	}
	if msg.RequireAck {
		msg.RecipientKeys = make(map[string]string)
		for _, id := range e.Seen {
			if err := a.checkDirectRecipient(id); err != nil {
				if errors.Is(err, errRevoked) {
					continue
				}
				return err
			}
			kp, _ := a.knownPeers.Get(id)
			msg.RecipientKeys[id] = base64.StdEncoding.EncodeToString(kp.SignPub)
		}
		if len(msg.RecipientKeys) == 0 {
			return errors.New("no recipients")
		}
	}
	msg.ID = newUUID()
	msg.FromMe = true
	msg.Author, msg.AuthorName = myID, myName
	msg.Timestamp = time.Now()
	msg.Undelivered = append([]string(nil), e.Seen...)
	if msg.Network == "" {
		msg.Network = a.networkID()
	}
	if msg.RecipientKeys != nil {
		ids := msg.Undelivered[:0]
		for _, id := range msg.Undelivered {
			if _, approved := msg.RecipientKeys[id]; approved {
				ids = append(ids, id)
			}
		}
		msg.Undelivered = ids
		if len(ids) != len(msg.RecipientKeys) {
			return errors.New("recipient list changed; review recipients again")
		}
	}
	msg.Pending = len(msg.Undelivered) > 0

	var saveErr error
	if msg.IsFile {
		saveErr = a.store.QueueFile(msg, channels.MaxFileBytes)
	} else {
		saveErr = a.store.Add(msg)
	}
	if err := saveErr; err != nil {
		return err
	}
	runtime.EventsEmit(a.ctx, "message:sent", toMessageView(msg))
	go a.deliverChannelMessage(msg.ID)
	return nil
}

func (a *App) deliverChannelMessage(msgID string) {
	if !a.beginGroupWork("m:" + msgID) {
		return
	}
	defer a.endGroupWork("m:" + msgID)

	m, ok := a.store.GetMessage(msgID)
	if !ok || len(m.Undelivered) == 0 {
		return
	}
	cid := channelIDOf(m.PeerID)
	e, ok := a.channels.Get(cid)
	if !ok {
		return
	}
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	if !connected {
		return
	}

	var remaining []string
	if e.Active && e.Record.IsPublisher(a.myID) && time.Since(m.Timestamp) < channels.RecentWindow {
		for _, id := range m.Undelivered {
			if a.deliverGroupItem(id, channelKey(cid), m) != nil {
				remaining = append(remaining, id)
			}
		}
	}
	if len(remaining) == len(m.Undelivered) {
		return
	}
	if err := a.store.SetUndelivered(msgID, remaining); err != nil {
		a.log("Outbox: " + err.Error())
		return
	}
	if upd, ok := a.store.GetMessage(msgID); ok {
		runtime.EventsEmit(a.ctx, "message:updated", toMessageView(upd))
	}
}

func (a *App) channelCheck(cid, from string) groupStatus {
	e, ok := a.channels.Get(cid)
	if !ok {
		return groupUnknown
	}
	if !e.Active {
		return groupRejected
	}
	m, ok := e.Record.Publisher(from)
	if !ok {
		return groupRejected
	}
	pub, err := base64.StdEncoding.DecodeString(m.Pub)
	kp, known := a.knownPeers.Get(from)
	if err != nil || !known || !e2e.PubEquals(kp.SignPub, pub) {
		return groupRejected
	}
	return groupOK
}

func (a *App) channelInbound(from string, hdr transfer.Header, body io.Reader) groupStatus {
	cid := channelIDOf(hdr.GroupID)
	st := a.channelCheck(cid, from)
	if st != groupOK || hdr.MessageID == "" || len(hdr.MessageID) > 64 {
		if st == groupOK {
			return groupRejected
		}
		return st
	}
	e, _ := a.channels.Get(cid)

	author := hdr.SenderName
	if m, ok := e.Record.Publisher(from); ok && m.Name != "" {
		author = m.Name
	}
	if kp, ok := a.knownPeers.Get(from); ok && kp.Name != "" {
		author = kp.Name
	}
	ts := hdr.Timestamp
	if ts <= 0 || ts > time.Now().Add(24*time.Hour).Unix() {
		ts = time.Now().Unix()
	}
	key := channelKey(cid)
	msg := store.Message{
		ID: hdr.MessageID, PeerID: key, Author: from, AuthorName: author, Timestamp: time.Unix(ts, 0),
		ReplyToID: hdr.ReplyToID, ReplyToText: hdr.ReplyToText,
	}
	if body != nil {
		msg.IsFile, msg.FileName, msg.FileSHA256 = true, transfer.SafeFileName(hdr.Name), hdr.SHA256
	} else {
		msg.Text = hdr.Content
		if hdr.RequireAck {
			msg.RequireAck = true
		}
	}
	publisher, _ := e.Record.Publisher(from)
	msg.Network = a.networkID()
	msg.RecipientKeys = map[string]string{from: publisher.Pub}
	added, err := a.addIncomingBody(msg, body, hdr.Size)
	if err != nil {
		return groupStorageError
	}
	if !added {
		return groupOK
	}
	runtime.EventsEmit(a.ctx, "message:received", toMessageView(msg))
	go a.refreshTray()

	a.mu.Lock()
	isActive := a.activeChat == key
	a.mu.Unlock()
	if !isActive || a.windowHidden() {
		a.notifyMessage(msg)
	}
	return groupOK
}

func (a *App) scopeCheck(scope, from string) groupStatus {
	if isChannelPeer(scope) {
		return a.channelCheck(channelIDOf(scope), from)
	}
	return a.groupCheck(scope, from)
}

func (a *App) scopeInbound(from string, hdr transfer.Header, body io.Reader) groupStatus {
	if isChannelPeer(hdr.GroupID) {
		return a.channelInbound(from, hdr, body)
	}
	return a.groupInbound(from, hdr, body)
}

func (a *App) rememberMember(myID, id, name, pubB64 string) {
	if id == "" || id == myID {
		return
	}
	if _, ok := a.knownPeers.Get(id); ok {
		return
	}
	if pub, err := base64.StdEncoding.DecodeString(pubB64); err == nil && len(pub) == ed25519.PublicKeySize {
		_, _, _ = a.knownPeers.Update(id, name, pub)
	}
}

func (a *App) onChannelUpdate(sender, recJSON string) {
	if len(recJSON) == 0 || len(recJSON) > 200_000 {
		return
	}
	adminPub := a.adminPub()
	if adminPub == nil {
		return
	}
	var rec channels.Record
	if json.Unmarshal([]byte(recJSON), &rec) != nil {
		return
	}
	if err := rec.Verify(adminPub); err != nil {
		a.log("Channel update rejected: " + err.Error())
		return
	}
	a.mu.Lock()
	myID := a.myID
	a.mu.Unlock()

	o := rec.Owner()
	a.rememberMember(myID, o.ID, o.Name, o.Pub)
	for _, m := range rec.Editors {
		a.rememberMember(myID, m.ID, m.Name, m.Pub)
	}

	out, err := a.channels.Apply(rec, adminPub)
	if err != nil {
		a.log("Channel update rejected: " + err.Error())
		return
	}
	switch out {
	case channels.Created:
		a.log("New channel: " + rec.Name)
		a.notifyPrivate(channelKey(rec.ID))
	case channels.Disbanded:
		a.log("Channel deleted by the administrator: " + rec.Name)
	}
	if out != channels.Ignored {
		runtime.EventsEmit(a.ctx, "channels:updated", rec.ID)
	}
}
