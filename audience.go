package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"os"
	"path/filepath"
	"sort"
	"time"
	"wisp/internal/channels"
	"wisp/internal/groups"
	"wisp/internal/store"
	"wisp/internal/transfer"
)

type AudienceMember struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Trust string `json:"trust"`
	Key   string `json:"key"`
}
type FileAudience struct {
	Members []AudienceMember `json:"members"`
	Stamp   string           `json:"stamp"`
}

func (a *App) networkID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.clientConf == nil {
		return ""
	}
	return a.clientConf.ServerPublicKey
}
func (a *App) FileRecipients(peer string) (FileAudience, error) {
	view := FileAudience{Members: []AudienceMember{}}
	network := a.networkID()
	if network == "" {
		return view, errors.New("no config")
	}
	var ids []string
	groupKeys := map[string]string{}
	switch {
	case isGroupPeer(peer):
		e, ok := a.groups.Get(groupIDOf(peer))
		if !ok || !e.Active || !e.Record.Allows(a.myID, time.Now()) {
			return view, errors.New("group is not active")
		}
		for _, m := range e.Record.Members {
			if m.ID != a.myID && e.Record.Allows(m.ID, time.Now()) {
				ids = append(ids, m.ID)
				groupKeys[m.ID] = m.Pub
			}
		}
	case isChannelPeer(peer):
		a.channelSync()
		e, ok := a.channels.Get(channelIDOf(peer))
		if !ok || !e.Active || !e.Record.IsPublisher(a.myID) {
			return view, errors.New("only channel publishers can post")
		}
		ids = append(ids, e.Seen...)
	default:
		ids = []string{peer}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := a.checkDirectRecipient(id); err != nil {
			if isChannelPeer(peer) && errors.Is(err, errRevoked) {
				continue
			}
			return view, err
		}
		kp, _ := a.knownPeers.Get(id)
		key := base64.StdEncoding.EncodeToString(kp.SignPub)
		if expected, ok := groupKeys[id]; ok && expected != key {
			return view, errors.New("group member key changed")
		}
		name := kp.Name
		if name == "" {
			name = shortID(id)
		}
		view.Members = append(view.Members, AudienceMember{id, name, kp.TrustState(), key})
	}
	data, _ := json.Marshal([]any{network, peer, view.Members})
	hash := sha256.Sum256(data)
	view.Stamp = hex.EncodeToString(hash[:])
	return view, nil
}

type fileSelection struct {
	token, peer, path, stamp string
	info                     os.FileInfo
	expires                  time.Time
}
type FileReview struct {
	Token    string       `json:"token"`
	Name     string       `json:"name"`
	Audience FileAudience `json:"audience"`
}

func (a *App) PickFile(peer string) (FileReview, error) {
	a.mu.Lock()
	a.selection = fileSelection{}
	a.mu.Unlock()
	var review FileReview
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: a.dt("Выберите файл", "Choose file")})
	if err != nil || path == "" {
		return review, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return review, err
	}
	if !info.Mode().IsRegular() {
		return review, errors.New("invalid file")
	}
	audience, err := a.FileRecipients(peer)
	if err != nil {
		return review, err
	}
	review = FileReview{Token: newUUID(), Name: filepath.Base(path), Audience: audience}
	a.mu.Lock()
	a.selection = fileSelection{review.Token, peer, path, audience.Stamp, info, time.Now().Add(10 * time.Minute)}
	a.mu.Unlock()
	return review, nil
}

func (a *App) SendReviewedFile(peer, token, replyID, replyText string) error {
	a.mu.Lock()
	selected := a.selection
	if selected.peer != peer || token == "" || selected.token != token || !time.Now().Before(selected.expires) {
		a.mu.Unlock()
		return errors.New("select the file again")
	}
	a.selection = fileSelection{}
	a.mu.Unlock()
	path, stamp := selected.path, selected.stamp
	view, err := a.FileRecipients(peer)
	if err != nil {
		return err
	}
	if view.Stamp != stamp {
		return errors.New("recipient list changed; review recipients again")
	}
	if len(view.Members) == 0 {
		return errors.New("no recipients")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(info, selected.info) || !info.ModTime().Equal(selected.info.ModTime()) || info.Size() != selected.info.Size() {
		return errors.New("attachment changed; select the file again")
	}
	m := store.Message{ID: newUUID(), PeerID: peer, FromMe: true, IsFile: true, FileName: info.Name(), FilePath: path, ReplyToID: replyID, ReplyToText: replyText, Pending: true, Timestamp: time.Now(), Network: a.networkID(), RecipientKeys: map[string]string{}}
	for _, member := range view.Members {
		m.RecipientKeys[member.ID] = member.Key
	}
	switch {
	case isGroupPeer(peer):
		if info.Size() > groups.MaxFileBytes {
			return errors.New("file is too large for a group")
		}
		return a.queueGroupMessage(m)
	case isChannelPeer(peer):
		if info.Size() > channels.MaxFileBytes {
			return errors.New("file is too large for a channel")
		}
		return a.queueChannelPost(m)
	}
	if err = a.store.QueueFile(m, transfer.MaxFileSize); err != nil {
		return err
	}
	runtime.EventsEmit(a.ctx, "message:sent", toMessageView(m))
	go a.processPendingMessages()
	return nil
}

func (a *App) canDeliver(m store.Message, id string) bool {
	if m.Network != "" && m.Network != a.networkID() {
		return false
	}
	if err := a.checkDirectRecipient(id); err != nil {
		return false
	}
	if m.RecipientKeys == nil {
		return true
	}
	kp, ok := a.knownPeers.Get(id)
	return ok && m.RecipientKeys[id] == base64.StdEncoding.EncodeToString(kp.SignPub)
}
