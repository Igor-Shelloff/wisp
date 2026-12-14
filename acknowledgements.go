package main

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"wisp/internal/mailbox"
	"wisp/internal/store"
	"wisp/internal/transfer"
)

func (a *App) PublishNotice(peer, text, replyID, replyText string) error {
	if !isChannelPeer(peer) || strings.TrimSpace(text) == "" || len(text) > maxMessageBytes {
		return errors.New("invalid notice")
	}
	return a.queueChannelPost(store.Message{PeerID: peer, Text: text, ReplyToID: replyID, ReplyToText: replyText, RequireAck: true})
}

func (a *App) AcknowledgeNotice(id string) error {
	m, ok := a.store.GetMessage(id)
	if !ok || !m.RequireAck || m.FromMe || !isChannelPeer(m.PeerID) || a.channelCheck(channelIDOf(m.PeerID), m.Author) != groupOK {
		return errors.New("notice unavailable")
	}
	if m.AckState != "" {
		return nil
	}
	if err := a.store.SetAckState(id, "queued"); err != nil {
		return err
	}
	a.notifyMessageUpdate(id)
	go a.processPendingMessages()
	return nil
}

func (a *App) notifyMessageUpdate(id string) {
	if a.ctx == nil {
		return
	}
	if m, ok := a.store.GetMessage(id); ok {
		runtime.EventsEmit(a.ctx, "message:updated", toMessageView(m))
	}
}

func (a *App) deliverNoticeAck(m store.Message) {
	if !a.canDeliver(m, m.Author) || a.channelCheck(channelIDOf(m.PeerID), m.Author) != groupOK {
		return
	}
	a.mu.Lock()
	p, online := a.peersByID[m.Author]
	a.mu.Unlock()
	h := transfer.Header{Type: "notice_ack", GroupID: m.PeerID, MessageID: m.ID, Timestamp: time.Now().Unix()}
	if !online || transfer.Dialer(a.dialTunnel).SendHeader(p.IP, p.TCPPort, p.ID, a.myID, h, a.e2eKeys, a.knownPeers) != nil {
		if err := a.sendMailbox(m.Author, mailbox.Header{Kind: "notice_ack", GroupID: m.PeerID, ReadIDs: []string{m.ID}}, nil); err != nil {
			return
		}
	}
	if a.store.SetAckState(m.ID, "sent") == nil {
		a.notifyMessageUpdate(m.ID)
	}
}

func (a *App) receiveNoticeAck(from, peer, id string) bool {
	m, ok := a.store.GetMessage(id)
	if !ok || m.PeerID != peer || !isChannelPeer(peer) || !m.FromMe || !m.RequireAck {
		return true
	}
	kp, ok := a.knownPeers.Get(from)
	if !ok || len(kp.PendingSignPub) > 0 || m.RecipientKeys[from] != base64.StdEncoding.EncodeToString(kp.SignPub) {
		return true
	}
	if err := a.store.AddAcknowledgement(id, from); err != nil {
		return false
	}
	a.notifyMessageUpdate(id)
	return true
}
