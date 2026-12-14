package e2e

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"wisp/internal/secure"
)

var ErrCodeMismatch = errors.New("code mismatch")

const (
	EventNewContact = "new_contact"
	EventKeyChanged = "key_changed"
	EventVerified   = "verified"
	EventAttested   = "attested"
)

type EventFunc func(kind, peerID, peerName string)

const (
	TrustUnverified = "unverified"
	TrustVerified   = "verified"
	TrustChanged    = "changed"
	TrustAdmin      = "admin"
)

type KnownPeer struct {
	SignPub   []byte
	Name      string
	FirstSeen time.Time
	LastSeen  time.Time

	Verified bool

	PendingSignPub []byte

	PendingIP string

	AttestedBy string
}

func (p KnownPeer) TrustState() string {
	if len(p.PendingSignPub) > 0 {
		return TrustChanged
	}
	if p.Verified {
		return TrustVerified
	}
	if p.AttestedBy != "" {
		return TrustAdmin
	}
	return TrustUnverified
}

type knownPeerJSON struct {
	SignPub        string    `json:"sign_pub"`
	Name           string    `json:"name"`
	FirstSeen      time.Time `json:"first_seen"`
	LastSeen       time.Time `json:"last_seen"`
	Verified       bool      `json:"verified,omitempty"`
	PendingSignPub string    `json:"pending_sign_pub,omitempty"`
	AttestedBy     string    `json:"attested_by,omitempty"`
	PendingIP      string    `json:"pending_ip,omitempty"`
}

type KnownPeers struct {
	mu      sync.Mutex
	path    string
	peers   map[string]*KnownPeer
	onEvent EventFunc
}

func (kp *KnownPeers) SetOnEvent(fn EventFunc) { kp.onEvent = fn }

func (kp *KnownPeers) emit(kind, id, name string) {
	if kp.onEvent != nil {
		kp.onEvent(kind, id, name)
	}
}

func LoadKnownPeers(path string) (*KnownPeers, error) {
	kp := &KnownPeers{
		path:  path,
		peers: make(map[string]*KnownPeer),
	}
	data, err := secure.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return kp, nil
		}
		return nil, err
	}
	var raw map[string]knownPeerJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse known_peers: %w", err)
	}
	for id, r := range raw {
		pub, err := base64.StdEncoding.DecodeString(r.SignPub)
		if err != nil {
			continue
		}
		var pending []byte
		if r.PendingSignPub != "" {
			if pp, err := base64.StdEncoding.DecodeString(r.PendingSignPub); err == nil && len(pp) == SignKeyLen {
				pending = pp
			}
		}
		kp.peers[id] = &KnownPeer{
			SignPub:        pub,
			Name:           r.Name,
			FirstSeen:      r.FirstSeen,
			LastSeen:       r.LastSeen,
			Verified:       r.Verified,
			PendingSignPub: pending,
			AttestedBy:     r.AttestedBy,
			PendingIP:      r.PendingIP,
		}
	}
	return kp, nil
}

func (kp *KnownPeers) Get(id string) (KnownPeer, bool) {
	kp.mu.Lock()
	defer kp.mu.Unlock()
	p, ok := kp.peers[id]
	if !ok {
		return KnownPeer{}, false
	}
	return *p, true
}

func (kp *KnownPeers) List() map[string]KnownPeer {
	kp.mu.Lock()
	defer kp.mu.Unlock()
	out := make(map[string]KnownPeer, len(kp.peers))
	for id, p := range kp.peers {
		out[id] = *p
	}
	return out
}

func (kp *KnownPeers) NoteKeyChange(id string, newPub []byte) (bool, error) {
	return kp.NoteKeyChangeFrom(id, newPub, "")
}

func (kp *KnownPeers) NoteKeyChangeFrom(id string, newPub []byte, ip string) (bool, error) {
	isNew, name, err := kp.noteKeyChange(id, newPub, ip)
	if isNew {
		kp.emit(EventKeyChanged, id, name)
	}
	return isNew, err
}

func (kp *KnownPeers) noteKeyChange(id string, newPub []byte, ip string) (bool, string, error) {
	if len(newPub) != SignKeyLen {
		return false, "", nil
	}
	kp.mu.Lock()
	defer kp.mu.Unlock()
	existing, ok := kp.peers[id]
	if !ok || PubEquals(existing.SignPub, newPub) || PubEquals(existing.PendingSignPub, newPub) {
		return false, "", nil
	}
	existing.PendingSignPub = append([]byte(nil), newPub...)
	existing.PendingIP = ip
	return true, existing.Name, kp.saveLocked()
}

func (kp *KnownPeers) ClearAttestations() error {
	kp.mu.Lock()
	defer kp.mu.Unlock()
	changed := false
	for _, p := range kp.peers {
		if p.AttestedBy != "" {
			p.AttestedBy = ""
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return kp.saveLocked()
}

func CodesEqual(a, b string) bool {
	return normalizeCode(a) != "" && normalizeCode(a) == normalizeCode(b)
}

func (kp *KnownPeers) SetAttested(id string, pub []byte, by string) (bool, error) {
	changed, name, err := kp.setAttested(id, pub, by)
	if changed {
		kp.emit(EventAttested, id, name)
	}
	return changed, err
}

func (kp *KnownPeers) setAttested(id string, pub []byte, by string) (bool, string, error) {
	kp.mu.Lock()
	defer kp.mu.Unlock()
	p, ok := kp.peers[id]
	if !ok || !PubEquals(p.SignPub, pub) || p.AttestedBy == by {
		return false, "", nil
	}
	p.AttestedBy = by
	return true, p.Name, kp.saveLocked()
}

func (kp *KnownPeers) AcceptAttestedKey(id string, pub []byte, by string) (bool, error) {
	changed, name, err := kp.acceptAttestedKey(id, pub, by)
	if changed {
		kp.emit(EventAttested, id, name)
	}
	return changed, err
}

func (kp *KnownPeers) acceptAttestedKey(id string, pub []byte, by string) (bool, string, error) {
	if len(pub) != SignKeyLen {
		return false, "", nil
	}
	kp.mu.Lock()
	defer kp.mu.Unlock()
	p, ok := kp.peers[id]
	if !ok || PubEquals(p.SignPub, pub) {
		return false, "", nil
	}
	p.SignPub = append([]byte(nil), pub...)
	p.PendingSignPub = nil
	p.PendingIP = ""
	p.Verified = false
	p.AttestedBy = by
	return true, p.Name, kp.saveLocked()
}

func normalizeCode(c string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(c), " ", ""))
}

func (kp *KnownPeers) Confirm(id, code string) error {
	name, err := kp.confirm(id, code)
	if err == nil {
		kp.emit(EventVerified, id, name)
	}
	return err
}

func (kp *KnownPeers) confirm(id, code string) (string, error) {
	kp.mu.Lock()
	defer kp.mu.Unlock()
	p, ok := kp.peers[id]
	if !ok {
		return "", errors.New("unknown peer")
	}
	shown := p.SignPub
	if len(p.PendingSignPub) > 0 {
		shown = p.PendingSignPub
	}
	if normalizeCode(code) == "" || normalizeCode(code) != normalizeCode(CodeFor(shown)) {
		return "", ErrCodeMismatch
	}
	if len(p.PendingSignPub) > 0 {
		p.SignPub = p.PendingSignPub
		p.PendingSignPub = nil
		p.PendingIP = ""
		p.AttestedBy = ""
	}
	p.Verified = true
	return p.Name, kp.saveLocked()
}

func (kp *KnownPeers) Update(id, name string, signPub []byte) (firstContact, keyChanged bool, err error) {
	firstContact, keyChanged, err = kp.update(id, name, signPub)
	if firstContact {
		kp.emit(EventNewContact, id, name)
	}
	return
}

func (kp *KnownPeers) update(id, name string, signPub []byte) (firstContact, keyChanged bool, err error) {
	kp.mu.Lock()
	defer kp.mu.Unlock()

	now := time.Now()
	if existing, ok := kp.peers[id]; ok {
		if !PubEquals(existing.SignPub, signPub) {
			return false, true, nil
		}
		existing.LastSeen = now
		if name != "" {
			existing.Name = name
		}
		return false, false, kp.saveLocked()
	}
	kp.peers[id] = &KnownPeer{
		SignPub:   append([]byte(nil), signPub...),
		Name:      name,
		FirstSeen: now,
		LastSeen:  now,
	}
	return true, false, kp.saveLocked()
}

func (kp *KnownPeers) Verify(id string, signPub []byte) (known bool, matches bool) {
	kp.mu.Lock()
	defer kp.mu.Unlock()
	existing, ok := kp.peers[id]
	if !ok {
		return false, false
	}
	return true, PubEquals(existing.SignPub, signPub)
}

func (kp *KnownPeers) Delete(id string) error {
	kp.mu.Lock()
	defer kp.mu.Unlock()
	delete(kp.peers, id)
	return kp.saveLocked()
}

func (kp *KnownPeers) saveLocked() error {
	raw := make(map[string]knownPeerJSON, len(kp.peers))
	for id, p := range kp.peers {
		pending := ""
		if len(p.PendingSignPub) > 0 {
			pending = base64.StdEncoding.EncodeToString(p.PendingSignPub)
		}
		raw[id] = knownPeerJSON{
			SignPub:        base64.StdEncoding.EncodeToString(p.SignPub),
			Name:           p.Name,
			FirstSeen:      p.FirstSeen,
			LastSeen:       p.LastSeen,
			Verified:       p.Verified,
			PendingSignPub: pending,
			AttestedBy:     p.AttestedBy,
			PendingIP:      p.PendingIP,
		}
	}
	data, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	return secure.WriteFile(kp.path, data, 0o600)
}
