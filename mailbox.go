package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wisp/internal/e2e"
	"wisp/internal/mailbox"
	"wisp/internal/relayassets"
	"wisp/internal/ssh"
	"wisp/internal/store"
	"wisp/internal/transfer"
)

const (
	mailboxPollEvery = 15 * time.Second
	relayCooldown    = 60 * time.Second
	relayProbeEvery  = 5 * time.Minute
)

type RelayStatus struct {
	UsingBackup bool   `json:"usingBackup"`
	HTTPS       string `json:"https"`
	Configured  bool   `json:"configured"`
	Addr        string `json:"addr"`
}

type RelayCheck struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

type RelayProgress struct {
	Step    string `json:"step"`
	Percent int    `json:"percent"`
}

var errRelayUnavailable = errors.New("mailbox relay is not available")

func (a *App) GetRelayStatus() RelayStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.clientConf == nil {
		return RelayStatus{}
	}
	return RelayStatus{UsingBackup: a.mb != nil && a.mb.UsingBackup(), HTTPS: a.clientConf.RelayHTTPS, Configured: a.clientConf.RelayAddr != "", Addr: a.clientConf.RelayAddr}
}

func (a *App) relayClient() *mailbox.Client {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.clientConf == nil || a.clientConf.RelayAddr == "" || !a.connected || a.e2eKeys == nil {
		return nil
	}
	if time.Now().Before(a.relayDownUntil) {
		return nil
	}
	if a.mb == nil || a.mbAddr != a.clientConf.RelayAddr {
		a.mb = mailbox.NewTunnelClient("http://"+a.clientConf.RelayAddr, a.e2eKeys.PrivateKey(), a.dialTunnel)
		if a.clientConf.RelayHTTPS != "" {
			if err := a.mb.SetFallback(a.clientConf.RelayHTTPS); err != nil {
				return nil
			}
		}
		a.mbAddr = a.clientConf.RelayAddr
	}
	return a.mb
}

func (a *App) relayFailed(err error) {
	if mailbox.IsUnavailable(err) {
		a.mu.Lock()
		a.relayDownUntil = time.Now().Add(relayCooldown)
		a.mu.Unlock()
	}
}

func (a *App) sendMailbox(peerID string, h mailbox.Header, body []byte) error {
	c := a.relayClient()
	if c == nil {
		return errRelayUnavailable
	}
	kp, ok := a.knownPeers.Get(peerID)
	if !ok || len(kp.PendingSignPub) > 0 {
		return errors.New("peer key is not trusted")
	}
	a.mu.Lock()
	h.From, h.FromName = a.myID, a.myName
	priv := a.e2eKeys.PrivateKey()
	a.mu.Unlock()
	if h.TS == 0 {
		h.TS = time.Now().Unix()
	}
	if h.ID == "" {
		h.ID = newUUID()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var env []byte
	var err error
	switch h.Kind {
	case "read", "stored":
		env, err = mailbox.Build(h, body, priv, kp.SignPub)
	default:
		var prekey mailbox.Prekey
		prekey, err = c.Claim(ctx, kp.SignPub, h.ID)
		if err == nil {
			env, err = mailbox.BuildForPrekey(h, body, priv, kp.SignPub, prekey)
		}
	}
	if err != nil {
		a.relayFailed(err)
		return err
	}
	if h.Kind == "chat" || h.Kind == "file" {
		if h.GroupID != "" && !isChannelPeer(h.GroupID) && !a.groupAllowsDelivery(h.GroupID, peerID) {
			return errors.New("group access ended")
		}
		current, ok := a.store.GetMessage(h.ID)
		if !ok || !current.FromMe || !a.canDeliver(current, peerID) {
			return errors.New("message no longer eligible for delivery")
		}
	}
	if h.Kind == "reaction" {
		if len(h.ReadIDs) != 1 {
			return errors.New("missing reaction target")
		}
		m, ok := a.store.GetMessage(h.ReadIDs[0])
		if !ok || m.Reactions[a.myID].Version != h.ReactionVersion || !a.canSendReaction(m, peerID) {
			return errors.New("reaction no longer eligible")
		}
	}
	if err := c.Put(ctx, mailbox.Addr(kp.SignPub), h.ID, env); err != nil {
		a.relayFailed(err)
		return err
	}
	return nil
}

func (a *App) mailboxSendChat(peerID string, m store.Message) error {
	return a.sendMailbox(peerID, mailbox.Header{
		ID: m.ID, TS: m.Timestamp.Unix(), Kind: "chat", Text: m.Text, ReplyToID: m.ReplyToID, ReplyToText: m.ReplyToText,
	}, nil)
}

func (a *App) mailboxSendFile(peerID, groupID string, m store.Message) error {
	f, size, err := a.store.OpenAttachment(m)
	if err != nil {
		return err
	}
	defer f.Close()
	if size > mailbox.MaxBody {
		return mailbox.ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, mailbox.MaxBody+1))
	if err != nil {
		return err
	}
	if int64(len(data)) != size {
		return errors.New("attachment size changed")
	}
	return a.sendMailbox(peerID, mailbox.Header{
		ID: m.ID, TS: m.Timestamp.Unix(), Kind: "file", GroupID: groupID, FileName: m.FileName, ReplyToID: m.ReplyToID, ReplyToText: m.ReplyToText,
	}, data)
}

func (a *App) mailboxSendRead(peerID string, ids []string) error {
	if len(ids) > 500 {
		ids = ids[:500]
	}
	return a.sendMailbox(peerID, mailbox.Header{ID: newUUID(), Kind: "read", ReadIDs: ids}, nil)
}

func (a *App) mailboxLoop(stop <-chan struct{}) {
	first := time.NewTimer(3 * time.Second)
	defer first.Stop()
	ticker := time.NewTicker(mailboxPollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-first.C:
			a.syncMailbox()
		case <-ticker.C:
			a.syncMailbox()
		}
	}
}

func (a *App) probeRelay() {
	a.mu.Lock()
	if a.clientConf == nil || a.clientConf.RelayAddr != "" || !a.connected || time.Now().Before(a.nextProbe) || a.e2eKeys == nil {
		a.mu.Unlock()
		return
	}
	a.nextProbe = time.Now().Add(relayProbeEvery)
	guess := net.JoinHostPort(a.clientConf.SubnetPrefix()+"1", strconv.Itoa(ssh.DefaultRelayPort))
	priv := a.e2eKeys.PrivateKey()
	a.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := mailbox.NewTunnelClient("http://"+guess, priv, a.dialTunnel).ServerTime(ctx); err != nil {
		return
	}
	a.mu.Lock()
	if a.clientConf != nil && a.clientConf.RelayAddr == "" {
		a.clientConf.RelayAddr = guess
	}
	a.mu.Unlock()
	_ = a.saveClientConfig()
	a.log("Mailbox found on the server: " + guess)
}

func (a *App) syncMailbox() {
	if !a.mailboxBusy.CompareAndSwap(false, true) {
		return
	}
	defer a.mailboxBusy.Store(false)

	a.probeRelay()
	c := a.relayClient()
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	ring, keyErr := readPrekeys(keyRingPath())
	if keyErr != nil {
		a.log("Offline key store unavailable")
	} else {
		if err := ring.replenish(ctx, c); err != nil {
			a.log("Offline key publication unavailable")
		}
	}
	list, err := c.List(ctx)
	if err != nil {
		a.relayFailed(err)
		return
	}
	for _, e := range list {
		blob, err := c.Get(ctx, e.ID)
		if err != nil {
			a.relayFailed(err)
			if mailbox.IsUnavailable(err) {
				return
			}
			continue
		}
		if a.handleStoredEnvelope(blob, ring) {
			if err := c.Delete(ctx, e.ID); err != nil {
				a.relayFailed(err)
			}
		}
	}
}

func (a *App) handleStoredEnvelope(blob []byte, ring *prekeyRing) bool {
	a.mu.Lock()
	keys := a.e2eKeys
	a.mu.Unlock()
	if keys == nil {
		return false
	}
	addr := mailbox.Addr(keys.SignPublic)
	id := mailbox.PrekeyID(blob)
	if id != "" {
		if ring == nil {
			return false
		}
		k, ok := ring.keys[id]
		if !ok {
			return false
		}
		if len(k.Private) == 0 {
			return true
		}
		msg, err := mailbox.OpenPrekey(k.Private, addr, blob)
		if err != nil {
			return true
		}
		if !a.handleMail(msg) {
			return false
		}
		consumed := k
		consumed.Private = nil
		consumed.Published = true
		ring.keys[id] = consumed
		if err := ring.save(); err != nil {
			ring.keys[id] = k
			return false
		}
		return true
	}
	msg, err := mailbox.Parse(keys.SignPrivate, addr, blob)
	if err != nil {
		return true
	}
	return a.handleMail(msg)
}
func (a *App) handleMail(msg *mailbox.Message) bool {
	h := msg.Header
	if !mailbox.ValidID(h.ID) || h.From == "" || len(h.From) > 64 {
		return true
	}

	name := h.FromName
	if r := []rune(name); len(r) > 64 {
		name = string(r[:64])
	}
	kp, known := a.knownPeers.Get(h.From)
	switch {
	case known && !e2e.PubEquals(kp.SignPub, msg.SenderPub):
		_, _ = a.knownPeers.NoteKeyChange(h.From, msg.SenderPub)
		return true
	case !known:
		if _, _, err := a.knownPeers.Update(h.From, name, msg.SenderPub); err != nil {
			return false
		}
	}

	ts := h.TS
	if ts <= 0 || ts > time.Now().Add(24*time.Hour).Unix() {
		ts = time.Now().Unix()
	}
	switch h.Kind {
	case "reaction":
		if len(h.ReadIDs) != 1 {
			return true
		}
		return a.receiveReaction(h.From, h.GroupID, h.ReadIDs[0], h.Text, h.ReactionVersion)
	case "notice_ack":
		if len(h.ReadIDs) == 1 {
			return a.receiveNoticeAck(h.From, h.GroupID, h.ReadIDs[0])
		}
		return true
	case "chat":
		hdr := transfer.Header{
			Type: "chat", RequireAck: h.RequireAck, Content: h.Text, MessageID: h.ID, Timestamp: ts, SenderName: name,
			ReplyToID: h.ReplyToID, ReplyToText: h.ReplyToText, GroupID: h.GroupID,
		}
		if h.GroupID != "" {
			return groupMailboxDone(a.scopeInbound(h.From, hdr, nil), ts)
		}
		return a.confirmMailboxStorage(h, a.onChatReceived(h.From, hdr))
	case "file":
		hdr := transfer.Header{
			Type: "file", Name: h.FileName, Size: int64(len(msg.Body)), MessageID: h.ID, Timestamp: ts, SenderName: name,
			ReplyToID: h.ReplyToID, ReplyToText: h.ReplyToText, GroupID: h.GroupID,
		}
		if h.GroupID != "" {

			if st := a.scopeCheck(h.GroupID, h.From); st != groupOK {
				return groupMailboxDone(st, ts)
			}
		}
		body := bytes.NewReader(msg.Body)
		if h.GroupID != "" {
			return groupMailboxDone(a.scopeInbound(h.From, hdr, body), ts)
		}
		return a.confirmMailboxStorage(h, a.onFileReceived(h.From, hdr, body))
	case "stored":
		if len(h.ReadIDs) != 1 {
			return true
		}
		id := h.ReadIDs[0]
		m, ok := a.store.GetMessage(id)
		if !ok || !m.FromMe || m.PeerID != h.From {
			return true
		}
		if err := a.store.MarkDelivered(id, "device"); err != nil {
			return false
		}
		if a.ctx != nil {
			if current, ok := a.store.GetMessage(id); ok {
				runtime.EventsEmit(a.ctx, "message:updated", toMessageView(current))
			}
		}
	case "read":
		ids := h.ReadIDs
		if len(ids) > 500 {
			ids = ids[:500]
		}
		a.onReadReceipt(h.From, ids)
	case "group_update":
		a.onGroupUpdate(h.From, h.GroupRec)
	case "group_leave":
		a.onGroupLeave(h.From, h.GroupID)
	case "channel_update":
		a.onChannelUpdate(h.From, h.GroupRec)
	case "delete":
		a.onDeleteRequest(h.From, h.GroupID, h.ReadIDs)
	}
	return true
}

func (a *App) confirmMailboxStorage(h mailbox.Header, stored bool) bool {
	if !stored {
		return false
	}
	m, ok := a.store.GetMessage(h.ID)
	if !ok || m.FromMe || m.PeerID != h.From {
		return true
	}
	sum := sha256.Sum256([]byte("Wisp stored " + h.From + " " + h.ID))
	return a.sendMailbox(h.From, mailbox.Header{ID: hex.EncodeToString(sum[:]), Kind: "stored", ReadIDs: []string{h.ID}}, nil) == nil
}

func (a *App) InstallRelay(host, port, user, password string) error {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	if !a.isAdmin() {
		return errors.New("only the administrator can install the mailbox")
	}
	if err := a.dataProblem(); err != nil {
		return err
	}
	host = strings.TrimSpace(host)
	if host == "" || password == "" {
		return fmt.Errorf("host and password required")
	}
	a.mu.Lock()
	configured := a.clientConf != nil
	a.mu.Unlock()
	if !configured {
		return fmt.Errorf("server is not configured yet: deploy the server first")
	}

	emit := func(step string, pct int) {
		runtime.EventsEmit(a.ctx, "relay:progress", RelayProgress{Step: step, Percent: pct})
	}
	emit("relay_step_ssh", 2)
	d, err := ssh.NewDeployer(host, port, user, password, a.promptHostKey, a.log)
	if err != nil {
		return err
	}
	defer d.Close()

	ctx := context.Background()
	if err := d.CheckNetwork(a.networkID()); err != nil {
		return err
	}
	arch, err := d.Arch(ctx)
	if err != nil {
		return err
	}
	gz, err := relayassets.Binary(arch)
	if err != nil {
		return err
	}
	addr, err := d.InstallRelay(ctx, gz, ssh.DefaultRelayPort, emit)
	if err != nil {
		return err
	}

	a.mu.Lock()
	if a.clientConf != nil {
		a.clientConf.RelayAddr = addr
	}
	a.mu.Unlock()
	if err := a.saveClientConfig(); err != nil {
		return err
	}
	a.log("Mailbox installed on the server: " + addr)
	go a.syncMailbox()
	return nil
}

func (a *App) CheckRelay() RelayCheck {
	a.mu.Lock()
	connected := a.connected
	addr := ""
	if a.clientConf != nil {
		addr = a.clientConf.RelayAddr
	}
	a.mu.Unlock()
	if !connected {
		return RelayCheck{Error: "not connected"}
	}
	if addr == "" {
		return RelayCheck{Error: "mailbox is not installed"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	client := a.relayClient()
	if client == nil {
		return RelayCheck{Error: errRelayUnavailable.Error()}
	}
	if _, err := client.Publish(ctx, nil); err != nil {
		return RelayCheck{Error: err.Error()}
	}
	return RelayCheck{OK: true}
}
