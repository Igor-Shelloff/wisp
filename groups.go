package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wisp/internal/e2e"
	"wisp/internal/groups"
	"wisp/internal/mailbox"
	"wisp/internal/store"
	"wisp/internal/transfer"
)

const groupPrefix = "g:"

func isGroupPeer(id string) bool     { return strings.HasPrefix(id, groupPrefix) }
func groupKey(gid string) string     { return groupPrefix + gid }
func groupIDOf(peerID string) string { return strings.TrimPrefix(peerID, groupPrefix) }
func groupsPath() string             { return filepath.Join(configDir(), "groups.json") }

type GroupMemberView struct {
	Until     int64  `json:"until,omitempty"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Online    bool   `json:"online"`
	Trust     string `json:"trust"`
	IsCreator bool   `json:"isCreator"`
	IsMe      bool   `json:"isMe"`
}

type GroupDetail struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	IsCreator bool              `json:"isCreator"`
	Active    bool              `json:"active"`
	Disbanded bool              `json:"disbanded"`
	Members   []GroupMemberView `json:"members"`
}

func (a *App) GetGroup(groupID string) (GroupDetail, error) {
	gid := groupIDOf(groupID)
	e, ok := a.groups.Get(gid)
	if !ok {
		return GroupDetail{}, errors.New("unknown group")
	}
	a.mu.Lock()
	myID, myName := a.myID, a.myName
	online := make(map[string]bool, len(a.peersByID))
	for id := range a.peersByID {
		online[id] = true
	}
	a.mu.Unlock()
	known := a.knownPeers.List()

	d := GroupDetail{ID: groupKey(gid), Name: e.Record.Name, IsCreator: e.Record.Creator == myID, Active: e.Active && e.Record.Allows(myID, time.Now()), Disbanded: e.Record.Disbanded}
	for _, m := range e.Record.Members {
		v := GroupMemberView{ID: m.ID, Name: m.Name, Until: m.Until, IsCreator: m.ID == e.Record.Creator, IsMe: m.ID == myID, Online: online[m.ID]}
		if kp, ok := known[m.ID]; ok {
			v.Trust = kp.TrustState()
			if kp.Name != "" {
				v.Name = kp.Name
			}
		}
		if v.IsMe {
			v.Name, v.Online = myName, true
		}
		if v.Name == "" {
			v.Name = shortID(m.ID)
		}
		d.Members = append(d.Members, v)
	}
	return d, nil
}

func (a *App) groupMember(id string) (groups.Member, error) {
	kp, ok := a.knownPeers.Get(id)
	if !ok || len(kp.SignPub) == 0 {
		return groups.Member{}, errors.New("unknown contact")
	}
	if len(kp.PendingSignPub) > 0 {
		return groups.Member{}, errors.New("peer key is not trusted")
	}
	name := kp.Name
	if name == "" {
		name = shortID(id)
	}
	return groups.Member{ID: id, Name: name, Pub: base64.StdEncoding.EncodeToString(kp.SignPub)}, nil
}

func (a *App) CreateGroup(name string, memberIDs []string) (string, error) {
	if err := a.dataProblem(); err != nil {
		return "", err
	}
	name = groups.CleanName(name)
	if name == "" {
		return "", errors.New("group name required")
	}
	a.mu.Lock()
	myID, myName := a.myID, a.myName
	a.mu.Unlock()

	rec := groups.Record{ID: newUUID(), Name: name, Creator: myID, Version: 1}
	rec.Members = append(rec.Members, groups.Member{ID: myID, Name: myName, Pub: a.ownPubB64()})
	seen := map[string]bool{myID: true}
	for _, id := range memberIDs {
		if seen[id] || isGroupPeer(id) {
			continue
		}
		seen[id] = true
		m, err := a.groupMember(id)
		if err != nil {
			return "", err
		}
		rec.Members = append(rec.Members, m)
	}
	if len(rec.Members) < 2 {
		return "", errors.New("add at least one member")
	}
	if len(rec.Members) > groups.MaxMembers {
		return "", errors.New("too many members")
	}
	rec.Sign(a.e2eKeys.PrivateKey())
	if err := rec.Verify(); err != nil {
		return "", err
	}
	if err := a.groups.Put(groups.Entry{Record: rec, Active: true, Unsent: rec.OthersThan(myID)}); err != nil {
		return "", err
	}
	go a.deliverGroupUpdates(rec.ID)
	runtime.EventsEmit(a.ctx, "groups:updated", rec.ID)
	return groupKey(rec.ID), nil
}

func (a *App) mutateGroup(groupID string, mutate func(rec *groups.Record) ([]string, error)) error {
	if err := a.dataProblem(); err != nil {
		return err
	}
	gid := groupIDOf(groupID)
	a.groupMu.Lock()
	defer a.groupMu.Unlock()

	e, ok := a.groups.Get(gid)
	if !ok {
		return errors.New("unknown group")
	}
	a.mu.Lock()
	myID := a.myID
	a.mu.Unlock()
	if e.Record.Creator != myID {
		return errors.New("only the group creator can do this")
	}
	if !e.Active {
		return errors.New("group is not active")
	}

	rec := e.Record.Clone()
	extra, err := mutate(&rec)
	if err != nil {
		return err
	}
	rec.Version = e.Record.Version + 1
	rec.Sign(a.e2eKeys.PrivateKey())
	if err := rec.Verify(); err != nil {
		return err
	}

	targets := rec.OthersThan(myID)
	have := make(map[string]bool, len(targets))
	for _, id := range targets {
		have[id] = true
	}
	for _, id := range extra {
		if !have[id] && id != myID {
			targets = append(targets, id)
		}
	}
	if err := a.groups.Put(groups.Entry{Record: rec, Active: !rec.Disbanded, Unsent: targets}); err != nil {
		return err
	}
	go a.deliverGroupUpdates(gid)
	runtime.EventsEmit(a.ctx, "groups:updated", gid)
	return nil
}

func (a *App) AddGroupMembers(groupID string, memberIDs []string) error {
	return a.AddGroupMembersUntil(groupID, memberIDs, 0)
}

func (a *App) AddGroupMembersUntil(groupID string, memberIDs []string, until int64) error {
	if until != 0 && until <= time.Now().Unix() {
		return errors.New("access deadline must be in the future")
	}
	return a.mutateGroup(groupID, func(rec *groups.Record) ([]string, error) {
		for _, id := range memberIDs {
			if rec.HasMember(id) || isGroupPeer(id) || isChannelPeer(id) {
				continue
			}
			m, err := a.groupMember(id)
			if err != nil {
				return nil, err
			}
			m.Until = until
			rec.Members = append(rec.Members, m)
		}
		if len(rec.Members) > groups.MaxMembers {
			return nil, errors.New("too many members")
		}
		return nil, nil
	})
}

func (a *App) RemoveGroupMember(groupID, memberID string) error {
	return a.mutateGroup(groupID, func(rec *groups.Record) ([]string, error) {
		if memberID == rec.Creator {
			return nil, errors.New("the creator cannot be removed")
		}
		if !rec.HasMember(memberID) {
			return nil, errors.New("not a member")
		}
		kept := make([]groups.Member, 0, len(rec.Members))
		for _, m := range rec.Members {
			if m.ID != memberID {
				kept = append(kept, m)
			}
		}
		rec.Members = kept
		return []string{memberID}, nil
	})
}

func (a *App) RenameGroup(groupID, name string) error {
	name = groups.CleanName(name)
	if name == "" {
		return errors.New("group name required")
	}
	return a.mutateGroup(groupID, func(rec *groups.Record) ([]string, error) {
		rec.Name = name
		return nil, nil
	})
}

func (a *App) DisbandGroup(groupID string) error {
	return a.mutateGroup(groupID, func(rec *groups.Record) ([]string, error) {
		rec.Disbanded = true
		return nil, nil
	})
}

func (a *App) LeaveGroup(groupID string) error {
	gid := groupIDOf(groupID)
	e, ok := a.groups.Get(gid)
	if !ok {
		return errors.New("unknown group")
	}
	a.mu.Lock()
	myID := a.myID
	a.mu.Unlock()
	if e.Record.Creator == myID {
		return errors.New("the creator cannot leave: delete the group instead")
	}
	if err := a.groups.Deactivate(gid); err != nil {
		return err
	}
	creator := e.Record.Creator
	go func() { _ = a.sendGroupControl(creator, "group_leave", gid, "") }()
	runtime.EventsEmit(a.ctx, "groups:updated", gid)
	return nil
}

func (a *App) sendGroupControl(peerID, typ, gid, content string) error {
	a.mu.Lock()
	p, online := a.peersByID[peerID]
	myName := a.myName
	a.mu.Unlock()
	if online {
		hdr := transfer.Header{Type: typ, GroupID: gid, Content: content, MessageID: newUUID(), Timestamp: time.Now().Unix(), SenderName: myName}
		if transfer.Dialer(a.dialTunnel).SendHeader(p.IP, p.TCPPort, p.ID, a.myID, hdr, a.e2eKeys, a.knownPeers) == nil {
			return nil
		}
	}
	return a.sendMailbox(peerID, mailbox.Header{Kind: typ, GroupID: gid, GroupRec: content}, nil)
}

func (a *App) deliverGroupUpdates(gid string) {
	if !a.beginGroupWork("u:" + gid) {
		return
	}
	defer a.endGroupWork("u:" + gid)

	e, ok := a.groups.Get(gid)
	if !ok || len(e.Unsent) == 0 {
		return
	}
	recJSON, err := json.Marshal(e.Record)
	if err != nil {
		return
	}
	var remaining []string
	for _, id := range e.Unsent {
		if member, exists := e.Record.Member(id); exists && member.Until > 0 && member.Until <= time.Now().Unix() {
			continue
		}
		if a.sendGroupControl(id, "group_update", gid, string(recJSON)) != nil {
			remaining = append(remaining, id)
		}
	}
	if len(remaining) == len(e.Unsent) {
		return
	}

	if cur, ok := a.groups.Get(gid); ok && cur.Record.Version == e.Record.Version {
		_ = a.groups.SetUnsent(gid, remaining)
	}
}

func (a *App) retryGroupUpdates() {
	for _, e := range a.groups.List() {
		if len(e.Unsent) > 0 {
			go a.deliverGroupUpdates(e.Record.ID)
		}
	}
}

func (a *App) beginGroupWork(key string) bool {
	a.groupBusyMu.Lock()
	defer a.groupBusyMu.Unlock()
	if a.groupBusy[key] {
		return false
	}
	a.groupBusy[key] = true
	return true
}

func (a *App) endGroupWork(key string) {
	a.groupBusyMu.Lock()
	delete(a.groupBusy, key)
	a.groupBusyMu.Unlock()
}

func (a *App) sendGroupMessage(peerID, text, replyToID, replyToText string) error {
	return a.queueGroupMessage(store.Message{
		PeerID: peerID, Text: text, ReplyToID: replyToID, ReplyToText: replyToText,
	})
}

func (a *App) queueGroupMessage(msg store.Message) error {
	gid := groupIDOf(msg.PeerID)
	e, ok := a.groups.Get(gid)
	if !ok || !e.Active || !e.Record.Allows(a.myID, time.Now()) {
		return errors.New("group is not active")
	}
	a.mu.Lock()
	configured, myID, myName := a.clientConf != nil, a.myID, a.myName
	a.mu.Unlock()
	if !configured {
		return errors.New("no config")
	}

	if msg.RecipientKeys == nil {
		msg.RecipientKeys = make(map[string]string)
		for _, member := range e.Record.Members {
			if member.ID != myID && e.Record.Allows(member.ID, time.Now()) {
				msg.RecipientKeys[member.ID] = member.Pub
			}
		}
	}
	msg.ID = newUUID()
	msg.FromMe = true
	msg.Author, msg.AuthorName = myID, myName
	msg.Timestamp = time.Now()
	if msg.Network == "" {
		msg.Network = a.networkID()
	}
	for _, member := range e.Record.Members {
		if member.ID != myID && e.Record.Allows(member.ID, msg.Timestamp) && msg.RecipientKeys[member.ID] == member.Pub {
			msg.Undelivered = append(msg.Undelivered, member.ID)
		}
	}
	if msg.IsFile && len(msg.Undelivered) != len(msg.RecipientKeys) {
		return errors.New("recipient list changed; review recipients again")
	}
	msg.Pending = len(msg.Undelivered) > 0

	var saveErr error
	if msg.IsFile {
		saveErr = a.store.QueueFile(msg, groups.MaxFileBytes)
	} else {
		saveErr = a.store.Add(msg)
	}
	if err := saveErr; err != nil {
		return err
	}
	runtime.EventsEmit(a.ctx, "message:sent", toMessageView(msg))
	go a.deliverGroupMessage(msg.ID)
	return nil
}

func (a *App) deliverGroupMessage(msgID string) {
	if !a.beginGroupWork("m:" + msgID) {
		return
	}
	defer a.endGroupWork("m:" + msgID)

	m, ok := a.store.GetMessage(msgID)
	if !ok || len(m.Undelivered) == 0 {
		return
	}
	gid := groupIDOf(m.PeerID)
	e, ok := a.groups.Get(gid)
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
	if e.Active {
		for _, id := range m.Undelivered {
			if !a.groupAllowsDelivery(gid, id) {
				continue
			}
			if a.deliverGroupItem(id, gid, m) != nil {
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

func (a *App) groupAllowsDelivery(gid, id string) bool {
	e, ok := a.groups.Get(gid)
	now := time.Now()
	if !ok || !e.Active || !e.Record.Allows(a.myID, now) || !e.Record.Allows(id, now) {
		return false
	}
	member, _ := e.Record.Member(id)
	kp, known := a.knownPeers.Get(id)
	return known && member.Pub == base64.StdEncoding.EncodeToString(kp.SignPub)
}

func (a *App) deliverGroupItem(memberID, gid string, m store.Message) error {
	a.mu.Lock()
	p, online := a.peersByID[memberID]
	myName := a.myName
	a.mu.Unlock()
	if !a.canDeliver(m, memberID) {
		return errors.New("recipient key or network changed")
	}
	ts := m.Timestamp.Unix()

	if m.IsFile {
		if online && a.sendStoredFile(p, myName, gid, m, nil) == nil {
			return nil
		}
		return a.mailboxSendFile(memberID, gid, m)
	}

	if online {
		hdr := transfer.Header{
			Type: "chat", RequireAck: m.RequireAck, GroupID: gid, Content: m.Text, MessageID: m.ID, Timestamp: ts, SenderName: myName,
			ReplyToID: m.ReplyToID, ReplyToText: m.ReplyToText,
		}
		if transfer.Dialer(a.dialTunnel).SendHeader(p.IP, p.TCPPort, p.ID, a.myID, hdr, a.e2eKeys, a.knownPeers) == nil {
			return nil
		}
	}
	return a.sendMailbox(memberID, mailbox.Header{
		ID: m.ID, TS: ts, Kind: "chat", RequireAck: m.RequireAck, GroupID: gid, Text: m.Text, ReplyToID: m.ReplyToID, ReplyToText: m.ReplyToText,
	}, nil)
}

type groupStatus int

const (
	groupOK groupStatus = iota
	groupUnknown
	groupStorageError
	groupRejected
)

func (a *App) groupCheck(gid, from string) groupStatus {
	e, ok := a.groups.Get(gid)
	if !ok {
		return groupUnknown
	}
	m, isMember := e.Record.Member(from)
	if !e.Active || !isMember || !e.Record.Allows(a.myID, time.Now()) || !e.Record.Allows(from, time.Now()) {
		return groupRejected
	}

	pub, err := base64.StdEncoding.DecodeString(m.Pub)
	kp, known := a.knownPeers.Get(from)
	if err != nil || !known || !e2e.PubEquals(kp.SignPub, pub) {
		return groupRejected
	}
	return groupOK
}

func groupMailboxDone(st groupStatus, ts int64) bool {
	if st == groupStorageError {
		return false
	}
	if st == groupUnknown {
		return time.Since(time.Unix(ts, 0)) > 10*time.Minute
	}
	return true
}

func (a *App) groupInbound(from string, hdr transfer.Header, body io.Reader) groupStatus {
	st := a.groupCheck(hdr.GroupID, from)
	if st != groupOK || hdr.MessageID == "" || len(hdr.MessageID) > 64 {
		if st == groupOK {
			return groupRejected
		}
		return st
	}
	e, _ := a.groups.Get(hdr.GroupID)

	author := hdr.SenderName
	if m, ok := e.Record.Member(from); ok && m.Name != "" {
		author = m.Name
	}
	if kp, ok := a.knownPeers.Get(from); ok && kp.Name != "" {
		author = kp.Name
	}
	ts := hdr.Timestamp
	if ts <= 0 || ts > time.Now().Add(24*time.Hour).Unix() {
		ts = time.Now().Unix()
	}
	key := groupKey(hdr.GroupID)
	msg := store.Message{
		ID: hdr.MessageID, PeerID: key, Author: from, AuthorName: author, Timestamp: time.Unix(ts, 0),
		ReplyToID: hdr.ReplyToID, ReplyToText: hdr.ReplyToText,
	}
	if body != nil {
		msg.IsFile, msg.FileName, msg.FileSHA256 = true, transfer.SafeFileName(hdr.Name), hdr.SHA256
	} else {
		msg.Text = hdr.Content
	}
	msg.Network = a.networkID()
	msg.RecipientKeys = map[string]string{}
	for _, member := range e.Record.Members {
		if member.ID != a.myID && e.Record.Allows(member.ID, time.Now()) {
			msg.RecipientKeys[member.ID] = member.Pub
		}
	}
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

func (a *App) onGroupControl(peerID string, hdr transfer.Header) bool {
	switch hdr.Type {
	case "typing":
		a.receiveTyping(peerID)
	case "reaction":
		return a.receiveReaction(peerID, hdr.GroupID, hdr.MessageID, hdr.Content, hdr.ReactionVersion)
	case "notice_ack":
		return a.receiveNoticeAck(peerID, hdr.GroupID, hdr.MessageID)
	case "group_update":
		a.onGroupUpdate(peerID, hdr.Content)
	case "group_leave":
		a.onGroupLeave(peerID, hdr.GroupID)
	case "channel_update":
		a.onChannelUpdate(peerID, hdr.Content)
	case "delete":
		a.onDeleteRequest(peerID, hdr.GroupID, hdr.ReadMsgIDs)
	}
	return true
}

func (a *App) onGroupUpdate(sender, recJSON string) {
	if len(recJSON) == 0 || len(recJSON) > 200_000 {
		return
	}
	var rec groups.Record
	if json.Unmarshal([]byte(recJSON), &rec) != nil || sender != rec.Creator {
		return
	}
	if err := rec.Verify(); err != nil {
		a.log("Group update rejected: " + err.Error())
		return
	}
	creatorPub, err := base64.StdEncoding.DecodeString(rec.CreatorPub)
	if err != nil {
		return
	}
	kp, known := a.knownPeers.Get(rec.Creator)
	if !known || !e2e.PubEquals(kp.SignPub, creatorPub) {
		a.log("Group update rejected: the creator's key does not match")
		return
	}
	a.mu.Lock()
	myID := a.myID
	a.mu.Unlock()

	if rec.HasMember(myID) && !rec.Disbanded {
		for _, m := range rec.Members {
			if m.ID == myID {
				continue
			}
			if _, ok := a.knownPeers.Get(m.ID); ok {
				continue
			}
			if pub, err := base64.StdEncoding.DecodeString(m.Pub); err == nil && len(pub) == 32 {
				_, _, _ = a.knownPeers.Update(m.ID, m.Name, pub)
			}
		}
	}

	out, err := a.groups.Apply(rec, myID)
	if err != nil {
		a.log("Group update rejected: " + err.Error())
		return
	}
	switch out {
	case groups.Created:
		a.log("Added to group: " + rec.Name)
		a.notifyPrivate(groupKey(rec.ID))
	case groups.Deactivated:
		a.log("No longer a member of group: " + rec.Name)
	}
	if out != groups.Ignored {
		runtime.EventsEmit(a.ctx, "groups:updated", rec.ID)
	}
}

func (a *App) onGroupLeave(from, gid string) {
	a.mu.Lock()
	myID := a.myID
	a.mu.Unlock()
	e, ok := a.groups.Get(gid)
	if !ok || !e.Active || e.Record.Creator != myID || from == myID || !e.Record.HasMember(from) {
		return
	}
	_ = a.mutateGroup(groupKey(gid), func(rec *groups.Record) ([]string, error) {
		kept := make([]groups.Member, 0, len(rec.Members))
		for _, m := range rec.Members {
			if m.ID != from {
				kept = append(kept, m)
			}
		}
		rec.Members = kept
		return []string{from}, nil
	})
}
