package main

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"wisp/internal/audit"
	"wisp/internal/mailbox"
	"wisp/internal/secure"
	"wisp/internal/ssh"
	"wisp/internal/token"
	"wisp/internal/trust"
	"wisp/internal/wgconfig"
)

const invitationPrefix = "WISP-INVITE-1:"
const requestPrefix = "WISP-REQUEST-1:"
const grantPrefix = "WISP-GRANT-1:"

type invitation struct {
	ID      string
	Admin   string
	Server  string
	Expires int64
}

func (a *App) startInvitation() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.isAdminLocked() {
		return "", errors.New("only the administrator can do this")
	}
	return packRegistration(invitationPrefix, invitation{
		ID: strings.ReplaceAll(newUUID(), "-", ""), Admin: a.clientConf.AdminSignPub, Server: a.clientConf.ServerPublicKey,
		Expires: time.Now().Add(24 * time.Hour).Unix(),
	}, a.e2eKeys.PrivateKey())
}

func parseInvitation(code string) (invitation, error) {
	var offer invitation
	env, err := unpackRegistration(code, invitationPrefix, &offer)
	pub, pubErr := base64.StdEncoding.DecodeString(offer.Admin)
	id, idErr := hex.DecodeString(offer.ID)
	if err != nil || pubErr != nil || idErr != nil || len(id) != 16 || offer.Server == "" || !env.valid(invitationPrefix, pub) {
		return invitation{}, errors.New("invalid invitation signature")
	}
	return offer, nil
}

func (r deviceRequest) checkInvitation(cfg *wgconfig.ClientConfig) error {
	if r.Invitation == "" {
		return nil
	}
	offer, err := parseInvitation(r.Invitation)
	if err != nil {
		return err
	}
	if offer.Admin != cfg.AdminSignPub || offer.Server != cfg.ServerPublicKey || r.ID != offer.ID || r.Expires > offer.Expires {
		return errors.New("invitation mismatch")
	}
	return nil
}

type deviceRequest struct {
	ID         string
	Peer       string
	Key        string
	Identity   []byte
	Expires    int64
	Invitation string `json:"invitation,omitempty"`
}
type pendingRegistration struct {
	Request deviceRequest
	Private string
}
type deviceGrant struct {
	Request deviceRequest
	Config  wgconfig.ClientConfig
}
type signedRegistration struct {
	Data      json.RawMessage
	Signature []byte
}

func packRegistration(prefix string, value any, priv ed25519.PrivateKey) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	env := signedRegistration{data, ed25519.Sign(priv, append([]byte(prefix), data...))}
	raw, err := json.Marshal(env)
	return prefix + base64.RawURLEncoding.EncodeToString(raw), err
}
func unpackRegistration(input, prefix string, value any) (signedRegistration, error) {
	input = strings.TrimSpace(input)
	if len(input) > 32768 || !strings.HasPrefix(input, prefix) {
		return signedRegistration{}, errors.New("invalid registration format")
	}
	raw, err := base64.RawURLEncoding.DecodeString(input[len(prefix):])
	if err != nil {
		return signedRegistration{}, err
	}
	var env signedRegistration
	if err = json.Unmarshal(raw, &env); err == nil {
		err = json.Unmarshal(env.Data, value)
	}
	return env, err
}
func (e signedRegistration) valid(prefix string, pub []byte) bool {
	return len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, append([]byte(prefix), e.Data...), e.Signature)
}
func registrationPath() string { return filepath.Join(configDir(), "pending-registration.json") }
func loadRegistration() (pendingRegistration, error) {
	var p pendingRegistration
	b, err := secure.ReadFile(registrationPath())
	if err == nil {
		err = json.Unmarshal(b, &p)
	}
	return p, err
}
func (a *App) NewDeviceRequest() (string, error) {
	return a.RequestWithInvitation("")
}

func (a *App) RequestWithInvitation(code string) (string, error) {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	if err := a.dataProblem(); err != nil {
		return "", err
	}
	a.mu.Lock()
	configured := a.clientConf != nil
	peer, identity := a.myID, a.e2eKeys
	a.mu.Unlock()
	if configured {
		return "", errors.New("device already configured")
	}
	p, err := loadRegistration()
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	code = strings.TrimSpace(code)
	now := time.Now()

	create := os.IsNotExist(err)
	if !create {
		if p.Request.Peer != peer || !ed25519.PublicKey(p.Request.Identity).Equal(ed25519.PublicKey(identity.SignPublic)) {
			return "", errors.New("device request identity mismatch")
		}
		if code == "" {
			code = p.Request.Invitation
		}
		if code != p.Request.Invitation {
			if p.Request.Expires > now.Unix() {
				return "", errors.New("device request already pending")
			}
			create = true
		}
	}
	var offer invitation
	if code != "" {
		offer, err = parseInvitation(code)
		if err != nil {
			return "", err
		}
		if offer.Expires <= now.Unix() {
			return "", errors.New("invitation expired")
		}
	}
	if create {
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return "", err
		}
		id := offer.ID
		if id == "" {
			id = strings.ReplaceAll(newUUID(), "-", "")
		}
		p = pendingRegistration{Request: deviceRequest{ID: id, Peer: peer, Key: base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), Identity: identity.SignPublic, Invitation: code}, Private: base64.StdEncoding.EncodeToString(key.Bytes())}
	}
	if create || now.Unix() >= p.Request.Expires {
		p.Request.Expires = now.Add(15 * time.Minute).Unix()
		if code != "" {
			p.Request.Expires = min(p.Request.Expires, offer.Expires)
		}
		b, err := json.Marshal(p)
		if err != nil {
			return "", err
		}
		if err = secure.WriteFile(registrationPath(), b, 0600); err != nil {
			return "", err
		}
	}
	return packRegistration(requestPrefix, p.Request, identity.PrivateKey())
}

func (a *App) CreateInvite(req InviteRequest) (string, error) {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	if err := a.dataProblem(); err != nil {
		return "", err
	}
	if strings.TrimSpace(req.Request) == "" {
		return a.startInvitation()
	}
	var r deviceRequest
	env, err := unpackRegistration(req.Request, requestPrefix, &r)
	if err != nil {
		return "", errors.New("invalid device request")
	}
	if !env.valid(requestPrefix, r.Identity) {
		return "", errors.New("invalid device signature")
	}
	if _, err := uuid.Parse(r.Peer); err != nil {
		return "", errors.New("invalid peer ID")
	}
	if id, err := hex.DecodeString(r.ID); err != nil || len(id) != 16 || r.ID != strings.ToLower(r.ID) {
		return "", errors.New("invalid registration ID")
	}
	key, err := base64.StdEncoding.DecodeString(r.Key)
	if err != nil || len(key) != 32 || base64.StdEncoding.EncodeToString(key) != r.Key {
		return "", errors.New("invalid device key")
	}
	pub, err := ecdh.X25519().NewPublicKey(key)
	if err != nil {
		return "", err
	}
	probe, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	if _, err = probe.ECDH(pub); err != nil {
		return "", errors.New("invalid device public key")
	}
	name := ssh.CleanDisplayName(req.Name)
	if name == "" {
		return "", errors.New("name required")
	}
	a.mu.Lock()
	if a.clientConf == nil || (!a.isAdminLocked() && a.clientConf.AdminSignPub != "") {
		a.mu.Unlock()
		return "", errors.New("only the administrator can do this")
	}
	cfg := *a.clientConf
	priv := a.e2eKeys.PrivateKey()
	a.mu.Unlock()
	if err := r.checkInvitation(&cfg); err != nil {
		return "", err
	}
	if r.Peer == a.myID || base64.StdEncoding.EncodeToString(r.Identity) == cfg.AdminSignPub {
		return "", errors.New("administrator device already registered")
	}
	employee := r.ID
	if req.Employee != "" {
		employee = req.Employee
	}
	record := trust.InviteRecord{DeviceID: r.ID, Name: name, ServerKey: cfg.ServerPublicKey, PublicKey: r.Key, Employee: employee, Peer: r.Peer, Identity: base64.StdEncoding.EncodeToString(r.Identity), Created: time.Now().Unix()}
	retry := false
	matched := req.Employee == ""
	for _, old := range a.invites.List() {
		if old.ServerKey != cfg.ServerPublicKey {
			continue
		}
		if old.Employee == employee && !old.Revoked {
			matched = true
		}
		if old.DeviceID != r.ID && (old.PublicKey == r.Key || old.Identity == record.Identity && old.IP != "" || old.Peer == r.Peer && old.IP != "") {
			return "", errors.New("device already registered")
		}
		if old.DeviceID == r.ID {
			if old.Revoked || old.PublicKey != r.Key || old.Employee != employee || old.Peer != r.Peer || old.Identity != record.Identity {
				return "", errors.New("registration no longer valid")
			}
			retry = true
			record = old
		}
	}
	if !matched {
		return "", errors.New("unknown employee")
	}
	if !retry && time.Now().Unix() >= r.Expires {
		return "", errors.New("registration request expired")
	}
	d, err := ssh.NewDeployer(req.Host, req.Port, req.User, req.Password, a.promptHostKey, a.log)
	if err != nil {
		return "", err
	}
	defer d.Close()
	if err = d.CheckNetwork(cfg.ServerPublicKey); err != nil {
		return "", err
	}
	if cfg.AdminSignPub == "" {
		cfg.AdminID = a.myID
		cfg.AdminSignPub = a.ownPubB64()
		b, err := json.Marshal(cfg)
		if err != nil {
			return "", err
		}
		if err = secure.WriteFile(clientConfigPath(), b, 0600); err != nil {
			return "", err
		}
		local := cfg
		a.mu.Lock()
		a.clientConf = &local
		a.mu.Unlock()
	}
	if err = a.invites.Save(record); err != nil {
		return "", err
	}
	ip, err := d.SetEnrolledDevice(r.ID, r.Key, cfg.ServerPublicKey, mailbox.Addr(r.Identity), mailbox.Addr(priv.Public().(ed25519.PublicKey)), r.Expires, false)
	if err != nil {
		return "", err
	}
	firstApproval := record.IP == ""
	record.IP = ip
	if err = a.invites.Save(record); err != nil {
		return "", err
	}
	if firstApproval {
		a.audit.Add(audit.Event{Kind: "device_enrolled", PeerID: r.ID, PeerName: record.Name})
	}
	cfg.PrivateKey = ""
	cfg.Raw = ""
	cfg.Address = ip + "/32"
	cfg.PeerName = record.Name
	return packRegistration(grantPrefix, deviceGrant{r, cfg}, priv)
}

func decodeGrant(input string, p pendingRegistration) (*wgconfig.ClientConfig, error) {
	var g deviceGrant
	env, err := unpackRegistration(input, grantPrefix, &g)
	if err != nil {
		return nil, err
	}
	admin, err := base64.StdEncoding.DecodeString(g.Config.AdminSignPub)
	if err != nil || !env.valid(grantPrefix, admin) {
		return nil, errors.New("invalid administrator signature")
	}
	req, _ := json.Marshal(g.Request)
	own, _ := json.Marshal(p.Request)
	if string(req) != string(own) || g.Config.PrivateKey != "" || g.Config.Endpoint == "" || g.Config.ServerPublicKey == "" {
		return nil, errors.New("grant is for another device")
	}
	if err := p.Request.checkInvitation(&g.Config); err != nil {
		return nil, err
	}
	g.Config.PrivateKey = p.Private
	key, err := g.Config.DevicePublicKey()
	if err != nil || key != p.Request.Key {
		return nil, errors.New("device key mismatch")
	}
	return &g.Config, nil
}

func (a *App) ApplyToken(input, pin string) error {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	if err := a.dataProblem(); err != nil {
		return err
	}
	a.mu.Lock()
	configured := a.clientConf != nil
	a.mu.Unlock()
	if configured {
		return errors.New("device already configured")
	}
	p, err := loadRegistration()
	var cfg *wgconfig.ClientConfig
	if strings.HasPrefix(strings.TrimSpace(input), grantPrefix) {
		if err != nil {
			return fmt.Errorf("local device request unavailable: %w", err)
		}
		if p.Request.Peer != a.myID || base64.StdEncoding.EncodeToString(p.Request.Identity) != a.ownPubB64() {
			return errors.New("device request identity mismatch")
		}
		cfg, err = decodeGrant(input, p)
	} else {
		if err == nil {
			return errors.New("expected a signed device grant")
		}
		if !os.IsNotExist(err) {
			return err
		}
		cfg, err = token.Decode(input, pin)
	}
	if err != nil {
		return err
	}
	if cfg.RelayHTTPS != "" {
		if err := mailbox.ValidateHTTPS(cfg.RelayHTTPS); err != nil {
			return err
		}
	}
	if cfg.PeerName == "" {
		cfg.PeerName = "Client-" + shortID(a.myID)
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err = secure.WriteFile(clientConfigPath(), b, 0600); err != nil {
		return err
	}
	a.mu.Lock()
	a.clientConf = cfg
	a.myName = cfg.PeerName
	a.mu.Unlock()
	_ = os.Remove(registrationPath())
	return nil
}
