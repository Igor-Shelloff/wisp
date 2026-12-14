package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wisp/internal/audit"
	"wisp/internal/channels"
	"wisp/internal/delqueue"
	"wisp/internal/e2e"
	"wisp/internal/groups"
	"wisp/internal/mailbox"
	"wisp/internal/peers"
	"wisp/internal/secure"
	"wisp/internal/ssh"
	"wisp/internal/store"

	"wisp/internal/transfer"
	"wisp/internal/tray"
	"wisp/internal/trust"
	"wisp/internal/vpn"
	"wisp/internal/wgconfig"
)

type App struct {
	alerts             notificationCenter
	unfocused          atomic.Bool
	diagnosticsEnabled atomic.Bool
	selection          fileSelection
	ctx                context.Context

	mu         sync.Mutex
	deviceMu   sync.Mutex
	connMu     sync.Mutex
	pendingMu  sync.Mutex
	stopLoop   chan struct{}
	myID       string
	myName     string
	myIP       string
	e2eKeys    *e2e.KeyPair
	knownPeers *e2e.KnownPeers
	clientConf *wgconfig.ClientConfig
	store      *store.Store
	audit      *audit.Log
	invites    *trust.Invites
	issued     *trust.Issued
	myAtt      *trust.Attestation
	dataError  string
	connected  bool
	activeChat string
	lastTyping time.Time

	wantConnected bool
	connectedAt   time.Time
	health        string
	lostSince     time.Time
	lastRx        uint64
	rxSeen        bool
	lastRxChange  time.Time
	nextRetry     time.Time
	retryDelay    time.Duration
	reconnecting  atomic.Bool
	tray          *tray.Tray
	trayOK        atomic.Bool
	hidden        atomic.Bool
	quitting      atomic.Bool
	startHidden   bool
	lang          string
	monitorStop   chan struct{}

	groups      *groups.Store
	groupMu     sync.Mutex
	groupBusyMu sync.Mutex
	groupBusy   map[string]bool

	delq *delqueue.Queue

	channels  *channels.Store
	channelMu sync.Mutex

	mb             *mailbox.Client
	mbAddr         string
	relayDownUntil time.Time
	nextProbe      time.Time
	mailboxBusy    atomic.Bool

	vpnClient *vpn.Client
	server    *transfer.Server
	discovery *peers.Discovery
	peersByID map[string]peers.Peer
}

func NewApp() *App {
	return &App{peersByID: make(map[string]peers.Peer), groupBusy: make(map[string]bool), lang: "ru", health: "off"}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.loadState()

	if stale, err := filepath.Glob(filepath.Join(configDir(), "incoming", ".incoming-*")); err == nil {
		for _, file := range stale {
			if info, statErr := os.Stat(file); statErr == nil && time.Since(info.ModTime()) > 24*time.Hour {
				_ = os.Remove(file)
			}
		}
	}
	a.hidden.Store(a.startHidden)
	a.startTray()
	a.startNotifications()
	a.monitorStop = make(chan struct{})
	go a.monitorLoop(a.monitorStop)
	a.refreshTray()
	a.log("Wisp started")
}

func (a *App) loadState() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.dataError = ""
	mark := func(err error) {
		if err != nil && a.dataError == "" {
			a.dataError = err.Error()
		}
	}
	markDecrypt := func(err error) {
		if err != nil && errors.Is(err, secure.ErrCannotDecrypt) {
			mark(err)
		}
	}

	a.myID = loadOrCreateID()
	a.myName = "User-" + shortID(a.myID)

	kp, err := e2e.LoadOrCreate(e2eKeysPath())
	if err != nil {
		mark(err)
		kp, _ = e2e.Generate()
	}
	a.e2eKeys = kp
	a.mb = nil
	a.relayDownUntil = time.Time{}

	kps, err := e2e.LoadKnownPeers(knownPeersPath())
	if err != nil {
		mark(err)
		kps, _ = e2e.LoadKnownPeers(filepath.Join(os.TempDir(), "wisp-known.json"))
	}
	a.knownPeers = kps

	a.store = store.New(storePath())
	mark(a.store.Load())

	gs, gerr := groups.Load(groupsPath())
	if gs == nil {
		markDecrypt(gerr)
		gs = groups.New(groupsPath())
	}
	a.groups = gs

	cs, cerr := channels.Load(channelsPath())
	if cs == nil {
		markDecrypt(cerr)
		cs = channels.New(channelsPath())
	}
	a.channels = cs

	dq, derr := delqueue.Load(deleteQueuePath())
	if dq == nil {
		markDecrypt(derr)
		dq = delqueue.New(deleteQueuePath())
	}
	a.delq = dq

	a.invites, err = trust.OpenInvites(invitesPath())
	mark(err)
	a.issued, err = trust.OpenIssued(issuedPath())
	markDecrypt(err)

	a.audit = audit.Open(auditPath())
	a.knownPeers.SetOnEvent(func(kind, peerID, peerName string) {
		if peerName == "" {
			if kp, ok := a.knownPeers.Get(peerID); ok {
				peerName = kp.Name
			}
		}
		a.audit.Add(audit.Event{Kind: kind, PeerID: peerID, PeerName: peerName})
		runtime.EventsEmit(a.ctx, "security:event", kind)
	})

	if data, err := secure.ReadFile(clientConfigPath()); err == nil {
		var cfg wgconfig.ClientConfig
		if json.Unmarshal(data, &cfg) == nil &&
			cfg.PrivateKey != "" && cfg.ServerPublicKey != "" && cfg.Endpoint != "" {
			a.clientConf = &cfg
			if a.isAdminLocked() && a.dataError == "" {
				mark(a.invites.BindLegacy(cfg.ServerPublicKey))
			}
			if cfg.PeerName != "" {
				a.myName = cfg.PeerName
			}
		}
	} else if !os.IsNotExist(err) {
		markDecrypt(err)
	}

	a.myAtt = nil
	if att, err := trust.LoadMine(myAttPath()); err == nil && att != nil && att.Covers(a.myID, a.e2eKeys.SignPublic) {
		a.myAtt = att
	} else {
		markDecrypt(err)
	}
}

func (a *App) dataProblem() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dataError != "" {
		return fmt.Errorf("data unreadable: %s", a.dataError)
	}
	return nil
}

func (a *App) ownPubB64() string {
	return base64.StdEncoding.EncodeToString(a.e2eKeys.SignPublic)
}

func (a *App) isAdminLocked() bool {
	return a.clientConf != nil && a.clientConf.AdminSignPub != "" && a.clientConf.AdminSignPub == a.ownPubB64()
}

func (a *App) isAdmin() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.isAdminLocked()
}

func (a *App) shutdown(ctx context.Context) {
	a.quitting.Store(true)
	a.stopNotifications()
	if a.monitorStop != nil {
		close(a.monitorStop)
		a.monitorStop = nil
	}
	_ = a.Disconnect()
	if a.tray != nil {
		a.tray.Stop()
	}
}

func configDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "."
	}
	return filepath.Join(dir, "Wisp")
}

func e2eKeysPath() string      { return filepath.Join(configDir(), "e2e_keys.json") }
func knownPeersPath() string   { return filepath.Join(configDir(), "known_peers.json") }
func clientConfigPath() string { return filepath.Join(configDir(), "client.json") }
func storePath() string        { return filepath.Join(configDir(), "messages.json") }
func invitesPath() string      { return filepath.Join(configDir(), "invites.json") }
func issuedPath() string       { return filepath.Join(configDir(), "issued_attestations.json") }
func myAttPath() string        { return filepath.Join(configDir(), "my_attestation.json") }
func auditPath() string        { return filepath.Join(configDir(), "security_log.json") }
func idPath() string           { return filepath.Join(configDir(), "id.txt") }
func credsPath() string        { return filepath.Join(configDir(), "server_creds.json") }
func settingsPath() string     { return filepath.Join(configDir(), "settings.json") }

func loadOrCreateID() string {
	if data, err := os.ReadFile(idPath()); err == nil && len(data) > 0 {
		return strings.TrimSpace(string(data))
	}
	id := uuid.NewString()
	_ = os.MkdirAll(configDir(), 0o755)
	_ = os.WriteFile(idPath(), []byte(id), 0o644)
	return id
}

func shortID(id string) string {
	if len(id) >= 8 {
		return id[:8]
	}
	return id
}

func newUUID() string { return uuid.NewString() }

func (a *App) SetDiagnostics(enabled bool) { a.diagnosticsEnabled.Store(enabled) }
func (a *App) log(msg string) {
	if a.diagnosticsEnabled.Load() {
		runtime.EventsEmit(a.ctx, "log:line", msg)
	}
}

type StatusView struct {
	Hidden      bool   `json:"hidden"`
	Connected   bool   `json:"connected"`
	Configured  bool   `json:"configured"`
	IP          string `json:"ip"`
	Name        string `json:"name"`
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`

	MyCode string `json:"myCode"`

	IsAdmin bool `json:"isAdmin"`

	DataError string `json:"dataError"`

	Health string `json:"health"`

	Reconnecting bool `json:"reconnecting"`

	TrayActive bool `json:"trayActive"`

	RelayReady bool `json:"relayReady"`
}

func (a *App) GetStatus() StatusView {
	a.mu.Lock()
	defer a.mu.Unlock()
	return StatusView{
		Connected:    a.connected,
		Configured:   a.clientConf != nil,
		IP:           a.myIP,
		Name:         a.myName,
		ID:           a.myID,
		Fingerprint:  a.e2eKeys.Fingerprint(),
		MyCode:       a.e2eKeys.Code(),
		IsAdmin:      a.isAdminLocked(),
		DataError:    a.dataError,
		Health:       a.health,
		Reconnecting: (a.wantConnected && !a.connected) || a.reconnecting.Load(),
		TrayActive:   a.trayOK.Load(),
		Hidden:       a.hidden.Load(),
		RelayReady:   a.clientConf != nil && a.clientConf.RelayAddr != "",
	}
}

type ServerCreds struct {
	Host     string
	Port     string
	User     string
	Password string
	Name     string
}

type AppSettings struct {
	ShareTyping           bool
	DisableNotifications  bool
	NotificationPreview   bool
	SeparateNotifications bool
	RememberCreds         bool
	AutoConnect           bool
	CloseToTray           bool
}

func (a *App) GetServerCreds() ServerCreds {
	var c ServerCreds
	if data, err := os.ReadFile(credsPath()); err == nil {
		_ = json.Unmarshal(data, &c)
		if c.Password != "" {

			c.Password = ""
			if out, err := json.MarshalIndent(c, "", "  "); err == nil {
				_ = os.WriteFile(credsPath(), out, 0o600)
			}
		}
	}
	return c
}

func (a *App) SaveServerCreds(c ServerCreds) {
	settings := a.GetAppSettings()
	if !settings.RememberCreds {
		_ = os.Remove(credsPath())
		return
	}
	c.Password = ""
	data, _ := json.MarshalIndent(c, "", "  ")
	_ = os.MkdirAll(configDir(), 0o755)
	_ = os.WriteFile(credsPath(), data, 0o600)
}

func (a *App) GetAppSettings() AppSettings {
	var s AppSettings
	s.RememberCreds = true
	s.AutoConnect = true
	s.CloseToTray = true
	if data, err := os.ReadFile(settingsPath()); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func (a *App) SaveAppSettings(s AppSettings) error {
	data, _ := json.MarshalIndent(s, "", "  ")
	_ = os.MkdirAll(configDir(), 0o755)
	if err := os.WriteFile(settingsPath(), data, 0o600); err != nil {
		return err
	}
	if !s.RememberCreds {
		_ = os.Remove(credsPath())
	}
	return nil
}

type DeployProgress struct {
	Step    string `json:"step"`
	Percent int    `json:"percent"`
}

func (a *App) DeployServer(host, port, user, password, name string) error {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	if host == "" || password == "" {
		return fmt.Errorf("host and password required")
	}
	if err := a.dataProblem(); err != nil {
		return err
	}
	host = strings.TrimSpace(host)

	display := ssh.CleanDisplayName(name)
	if display == "" {
		display = "User-" + shortID(a.myID)
	}
	keyHash := sha256.Sum256(a.e2eKeys.SignPublic)
	clientName := fmt.Sprintf("%x", keyHash[:16])
	a.mu.Lock()
	var previous *wgconfig.ClientConfig
	if a.isAdminLocked() {
		copyCfg := *a.clientConf
		previous = &copyCfg
	}
	a.mu.Unlock()

	runtime.EventsEmit(a.ctx, "deploy:progress", DeployProgress{Step: "step_ssh", Percent: 5})

	d, err := ssh.NewDeployer(host, port, user, password, a.promptHostKey, a.log)
	if err != nil {
		runtime.EventsEmit(a.ctx, "deploy:error", err.Error())
		return err
	}
	defer d.Close()

	if !d.IsInstalled(context.Background()) {
		runtime.EventsEmit(a.ctx, "deploy:progress", DeployProgress{Step: "step_awg", Percent: 20})
		if err := d.InstallAmneziaWG(context.Background()); err != nil {
			runtime.EventsEmit(a.ctx, "deploy:error", err.Error())
			return err
		}
	}

	runtime.EventsEmit(a.ctx, "deploy:progress", DeployProgress{Step: "step_client", Percent: 90})

	var confText string
	if previous != nil && d.CheckNetwork(previous.ServerPublicKey) == nil {
		legacy, ok := d.ExistingClient(ssh.SafeClientName(previous.PeerName))
		if ok {
			if old, err := wgconfig.Parse(legacy); err == nil && old.PrivateKey == previous.PrivateKey && old.ServerPublicKey == previous.ServerPublicKey {
				confText = legacy
			}
		}
	}
	if confText == "" {
		confText, err = d.EnsureClient(context.Background(), clientName)
	}
	if err != nil {
		runtime.EventsEmit(a.ctx, "deploy:error", err.Error())
		return err
	}
	cfg, err := wgconfig.Parse(confText)
	if err != nil {
		runtime.EventsEmit(a.ctx, "deploy:error", err.Error())
		return err
	}
	if previous != nil && previous.ServerPublicKey == cfg.ServerPublicKey {
		cfg.RelayAddr = previous.RelayAddr
		cfg.RelayHTTPS = previous.RelayHTTPS
	}
	cfg.PeerName = display

	cfg.AdminID = a.myID
	cfg.AdminSignPub = a.ownPubB64()

	a.mu.Lock()
	a.clientConf = cfg
	a.myName = display
	a.mu.Unlock()

	if err := a.saveClientConfig(); err != nil {
		return err
	}
	a.SaveServerCreds(ServerCreds{Host: host, Port: port, User: user, Password: password, Name: display})

	runtime.EventsEmit(a.ctx, "deploy:progress", DeployProgress{Step: "step_done", Percent: 100})
	return nil
}

type InviteRequest struct {
	Name     string `json:"name"`
	Request  string `json:"request"`
	Employee string `json:"employee"`
	Host     string `json:"host"`
	Port     string `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
}

func (a *App) saveClientConfig() error {
	a.mu.Lock()
	cfg := a.clientConf
	a.mu.Unlock()
	if cfg == nil {
		return fmt.Errorf("no config")
	}
	data, _ := json.MarshalIndent(cfg, "", "  ")
	return secure.WriteFile(clientConfigPath(), data, 0o600)
}

func (a *App) ResetConfig() error {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	a.mu.Lock()
	a.clientConf = nil
	a.myName = "User-" + shortID(a.myID)
	a.mu.Unlock()
	_ = os.Remove(clientConfigPath())
	_ = os.Remove(registrationPath())
	_ = os.Remove(credsPath())

	_ = os.Remove(myAttPath())
	a.mu.Lock()
	a.myAtt = nil
	a.mu.Unlock()

	if a.issued != nil {
		_ = a.issued.Clear()
	}
	if a.knownPeers != nil {
		_ = a.knownPeers.ClearAttestations()
	}
	return a.Disconnect()
}

func (a *App) WipeAllData(deleteFiles bool) error {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	_ = a.Disconnect()

	dir := configDir()
	if !filepath.IsAbs(dir) || filepath.Base(dir) != "Wisp" {
		return fmt.Errorf("refusing to wipe unexpected directory %q", dir)
	}

	if deleteFiles && a.store != nil {
		for _, p := range a.store.ReceivedFilePaths() {
			if transfer.IsInSaveDir(p) {
				_ = os.Remove(p)
			}
		}
		_ = os.Remove(transfer.DefaultSaveDir())
	}

	if a.store != nil {
		if err := a.store.Close(); err != nil {
			return err
		}
	}
	wipeErr := os.RemoveAll(dir)

	a.mu.Lock()
	a.clientConf = nil
	a.activeChat = ""
	a.alerts.reset()
	a.diagnosticsEnabled.Store(false)
	a.peersByID = make(map[string]peers.Peer)
	a.myIP = ""
	a.mu.Unlock()
	a.loadState()

	runtime.EventsEmit(a.ctx, "peers:updated", []PeerView{})
	if wipeErr != nil {
		return fmt.Errorf("could not delete all data: %w", wipeErr)
	}
	return nil
}

func (a *App) Connect() error { return a.connect(false, false) }

func (a *App) connect(force, auto bool) error {
	a.connMu.Lock()
	defer a.connMu.Unlock()
	if auto {
		a.mu.Lock()
		want := a.wantConnected
		a.mu.Unlock()
		if !want {
			return nil
		}
	}

	a.mu.Lock()
	if a.clientConf == nil {
		a.mu.Unlock()
		return fmt.Errorf("not configured")
	}
	if a.connected && !force {
		a.mu.Unlock()
		return nil
	}
	cfg := a.clientConf
	a.mu.Unlock()

	if err := a.dataProblem(); err != nil {
		return err
	}

	_ = a.disconnect()

	c := &vpn.Client{Cfg: cfg}
	if err := c.Start(); err != nil {
		runtime.EventsEmit(a.ctx, "vpn:status", map[string]interface{}{"connected": false})
		return err
	}

	ip := cfg.ClientIP()
	srv, err := transfer.NewServer(c.Network, ip, a.myID, filepath.Join(configDir(), "incoming"), a.e2eKeys, a.knownPeers, a.log, a.onFileReceived, a.onChatReceived, a.onDeleteChat, a.onReadReceipt, a.onAttestReceived)
	if err != nil {
		_ = c.Stop()
		return err
	}
	srv.SetGroupHandler(a.onGroupControl)

	disc, err := peers.NewDiscovery(c.Network, a.myID, a.myName, srv.Port(), ip, cfg.SubnetPrefix(), a.e2eKeys, a.knownPeers, a.onPeersUpdated)
	if err != nil {
		_ = srv.Close()
		_ = c.Stop()
		return err
	}

	if cfg.AdminSignPub != "" {
		if pub, err := base64.StdEncoding.DecodeString(cfg.AdminSignPub); err == nil {
			disc.SetAnchor(cfg.AdminID, pub)
		}
	}
	a.mu.Lock()
	myAtt := a.myAtt
	a.mu.Unlock()
	if myAtt != nil {
		disc.SetAttestation(myAtt)
	}

	stop := make(chan struct{})
	disc.SetLogger(a.log)

	a.mu.Lock()
	a.vpnClient = c
	a.server = srv
	a.discovery = disc
	a.myIP = ip
	a.connected = true
	a.stopLoop = stop
	a.wantConnected = true
	a.connectedAt = time.Now()
	a.rxSeen = false
	a.lastRxChange = time.Time{}
	a.health = "connecting"
	a.lostSince = time.Time{}
	a.retryDelay = 0
	a.nextRetry = time.Time{}
	name := a.myName
	a.mu.Unlock()

	runtime.EventsEmit(a.ctx, "vpn:status", map[string]interface{}{"connected": true, "ip": ip, "name": name})
	a.refreshTray()

	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				a.processPendingMessages()
			}
		}
	}()
	go a.mailboxLoop(stop)
	go a.watchHandshake(c, cfg.Endpoint, stop)
	return nil
}

func (a *App) dialTunnel(ctx context.Context, network, address string) (net.Conn, error) {
	a.mu.Lock()
	client := a.vpnClient
	a.mu.Unlock()
	if client == nil {
		return nil, fmt.Errorf("not connected")
	}
	return client.Network.DialContext(ctx, network, address)
}

func (a *App) Disconnect() error {
	a.connMu.Lock()
	defer a.connMu.Unlock()
	a.mu.Lock()
	a.wantConnected = false
	a.mu.Unlock()
	return a.disconnect()
}

func (a *App) disconnect() error {
	a.mu.Lock()
	if a.stopLoop != nil {
		close(a.stopLoop)
		a.stopLoop = nil
	}
	disc := a.discovery
	srv := a.server
	vc := a.vpnClient
	a.discovery = nil
	a.server = nil
	a.vpnClient = nil
	if a.mb != nil {
		a.mb.HTTP.CloseIdleConnections()
		a.mb = nil
	}
	a.relayDownUntil = time.Time{}
	a.connected = false
	a.myIP = ""
	a.peersByID = make(map[string]peers.Peer)
	a.mu.Unlock()

	if disc != nil {
		disc.BroadcastBye()
		disc.Stop()
	}
	if srv != nil {
		_ = srv.Close()
	}
	if vc != nil {
		_ = vc.Stop()
	}

	a.mu.Lock()
	a.health = "off"
	a.lostSince = time.Time{}
	a.mu.Unlock()

	runtime.EventsEmit(a.ctx, "vpn:status", map[string]interface{}{"connected": false})
	runtime.EventsEmit(a.ctx, "peers:updated", []PeerView{})
	go a.refreshTray()
	return nil
}

func (a *App) promptHostKey(host, fp string) bool {
	result, _ := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type:    runtime.QuestionDialog,
		Title:   "SSH Host Key",
		Message: fmt.Sprintf("Server: %s\nFingerprint: %s\n\nDo you trust this server?", host, fp),
		Buttons: []string{"Accept", "Reject"},
	})
	return result == "Accept" || result == "Yes" || result == "Да"
}

type PeerView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	IP      string `json:"ip"`
	TCPPort int    `json:"tcpPort"`
	Online  bool   `json:"online"`
}

func (a *App) processPendingMessages() {

	if !a.pendingMu.TryLock() {
		return
	}
	defer a.pendingMu.Unlock()

	a.deliverAttestations()

	a.mu.Lock()
	if !a.connected {
		a.mu.Unlock()
		return
	}
	peersMap := make(map[string]peers.Peer, len(a.peersByID))
	for k, v := range a.peersByID {
		peersMap[k] = v
	}
	myName := a.myName
	a.mu.Unlock()

	a.retryGroupUpdates()
	a.channelSync()
	a.retryChannelUpdates()
	go a.runDeleteQueue()

	pending := a.store.GetPending()
	for _, msg := range pending {
		if len(msg.ReactionQueue) > 0 && !msg.Pending {
			a.deliverReaction(msg)
		}
		if msg.AckState == "queued" {
			a.deliverNoticeAck(msg)
			continue
		}
		if !msg.FromMe || !msg.Pending {
			continue
		}
		if isGroupPeer(msg.PeerID) {
			go a.deliverGroupMessage(msg.ID)
			continue
		}
		if isChannelPeer(msg.PeerID) {
			go a.deliverChannelMessage(msg.ID)
			continue
		}
		if !a.canDeliver(msg, msg.PeerID) {
			continue
		}
		p, online := peersMap[msg.PeerID]
		delivered := false

		if online {
			var err error
			if msg.IsFile {
				err = a.sendStoredFile(p, myName, "", msg, func(sent, total int64) {
					runtime.EventsEmit(a.ctx, "file:progress", map[string]interface{}{"peerId": msg.PeerID, "sent": sent, "total": total})
				})
			} else {
				err = transfer.Dialer(a.dialTunnel).SendMessage(p.IP, p.TCPPort, p.ID, a.myID, myName, msg.ID, msg.Timestamp.Unix(), msg.Text, msg.ReplyToID, msg.ReplyToText, a.e2eKeys, a.knownPeers)
			}
			delivered = err == nil
		}
		stage := "device"

		if !delivered && a.canDeliver(msg, msg.PeerID) {
			stage = "relay"
			if msg.IsFile {
				delivered = a.mailboxSendFile(msg.PeerID, "", msg) == nil
			} else {
				delivered = a.mailboxSendChat(msg.PeerID, msg) == nil
			}
		}
		if delivered {
			msg.Pending = false
			if err := a.store.MarkDelivered(msg.ID, stage); err != nil {
				a.log("Outbox: " + err.Error())
				continue
			}
			if updated, ok := a.store.GetMessage(msg.ID); ok {
				runtime.EventsEmit(a.ctx, "message:updated", toMessageView(updated))
			}
		}
	}
}

func (a *App) onPeersUpdated(list []peers.Peer) {
	a.mu.Lock()
	a.peersByID = make(map[string]peers.Peer, len(list))
	for _, p := range list {
		a.peersByID[p.ID] = p
	}
	a.mu.Unlock()

	views := make([]PeerView, len(list))
	for i, p := range list {
		views[i] = PeerView{ID: p.ID, Name: p.Name, IP: p.IP, TCPPort: p.TCPPort, Online: true}
	}
	runtime.EventsEmit(a.ctx, "peers:updated", views)
	go a.processPendingMessages()
	go a.refreshTray()
}

func (a *App) GetPeers() []PeerView {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]PeerView, 0, len(a.peersByID))
	for _, p := range a.peersByID {
		out = append(out, PeerView{ID: p.ID, Name: p.Name, IP: p.IP, TCPPort: p.TCPPort, Online: true})
	}
	return out
}

type MessageView struct {
	Reactions       map[string]string `json:"reactions,omitempty"`
	ReactionPending bool              `json:"reactionPending,omitempty"`
	RequireAck      bool              `json:"requireAck"`
	AckState        string            `json:"ackState"`
	Acknowledged    []string          `json:"acknowledged"`
	Recipients      int               `json:"recipients"`
	Delivery        string            `json:"delivery,omitempty"`
	ID              string            `json:"id"`
	PeerID          string            `json:"peerId"`
	FromMe          bool              `json:"fromMe"`
	Text            string            `json:"text,omitempty"`
	FileName        string            `json:"fileName,omitempty"`

	IsFile      bool   `json:"isFile"`
	Timestamp   int64  `json:"timestamp"`
	Pending     bool   `json:"pending"`
	Read        bool   `json:"read"`
	ReplyToID   string `json:"replyToId,omitempty"`
	ReplyToText string `json:"replyToText,omitempty"`

	Author     string `json:"author,omitempty"`
	AuthorName string `json:"authorName,omitempty"`
}

func toMessageView(m store.Message) MessageView {
	reactions := map[string]string{}
	for id, r := range m.Reactions {
		if r.Emoji != "" {
			reactions[id] = r.Emoji
		}
	}
	return MessageView{
		Reactions: reactions, ReactionPending: len(m.ReactionQueue) > 0,
		RequireAck: m.RequireAck, AckState: m.AckState, Acknowledged: m.Acknowledged, Recipients: len(m.RecipientKeys),
		Delivery: m.Delivery,
		ID:       m.ID,
		PeerID:   m.PeerID,
		FromMe:   m.FromMe,
		Text:     m.Text,
		FileName: m.FileName,

		IsFile:      m.IsFile,
		Timestamp:   m.Timestamp.Unix(),
		Pending:     m.Pending,
		Read:        m.Read,
		ReplyToID:   m.ReplyToID,
		ReplyToText: m.ReplyToText,
		Author:      m.Author,
		AuthorName:  m.AuthorName,
	}
}

type ConversationView struct {
	PeerID   string `json:"peerId"`
	PeerName string `json:"peerName"`
	LastText string `json:"lastText"`
	LastTS   int64  `json:"lastTs"`
	Unread   int    `json:"unread"`
	Online   bool   `json:"online"`
	IP       string `json:"ip"`

	Fingerprint string `json:"fingerprint"`

	Trust string `json:"trust"`

	InviteName string `json:"inviteName"`

	CanAttest bool `json:"canAttest"`

	Code string `json:"code"`

	Participants []string `json:"participants,omitempty"`
	IsGroup      bool     `json:"isGroup"`
	Members      int      `json:"members"`
	Inactive     bool     `json:"inactive"`

	IsChannel bool `json:"isChannel"`
	CanPost   bool `json:"canPost"`
}

func shownCode(kp e2e.KnownPeer) string {
	pub := kp.SignPub
	if len(kp.PendingSignPub) > 0 {
		pub = kp.PendingSignPub
	}
	return e2e.CodeFor(pub)
}

func shownFingerprint(kp e2e.KnownPeer) string {
	pub := kp.SignPub
	if len(kp.PendingSignPub) > 0 {
		pub = kp.PendingSignPub
	}
	if len(pub) == 0 {
		return ""
	}
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}

func (a *App) GetConversations() []ConversationView {
	convs := a.store.Conversations()
	a.mu.Lock()
	peersMap := make(map[string]peers.Peer, len(a.peersByID))
	onlineAll := make(map[string]bool, len(a.peersByID))
	for k, v := range a.peersByID {
		peersMap[k] = v
		onlineAll[k] = true
	}
	myID := a.myID
	a.mu.Unlock()

	known := a.knownPeers.List()
	isAdmin := a.isAdmin()

	attestInfo := func(ip, trust string) (string, bool) {
		if !isAdmin || ip == "" || a.invites == nil {
			return "", false
		}
		rec, ok := a.invites.ByNetworkIP(a.networkID(), ip)
		if !ok {
			return "", false
		}
		return rec.Name, trust != e2e.TrustAdmin
	}
	trustAndFP := func(id string) (string, string, string) {
		if kp, ok := known[id]; ok {
			return kp.TrustState(), shownFingerprint(kp), shownCode(kp)
		}
		return e2e.TrustUnverified, "", ""
	}

	outMap := make(map[string]ConversationView)
	groupConv := make(map[string]store.Conversation)
	chanConv := make(map[string]store.Conversation)

	for _, c := range convs {
		if isGroupPeer(c.PeerID) {
			groupConv[c.PeerID] = c
			continue
		}
		if isChannelPeer(c.PeerID) {
			chanConv[c.PeerID] = c
			continue
		}
		name := shortID(c.PeerID)
		ip := ""
		online := false
		if p, ok := peersMap[c.PeerID]; ok {
			name = p.Name
			ip = p.IP
			online = true
			delete(peersMap, c.PeerID)
		} else if kp, ok := known[c.PeerID]; ok && kp.Name != "" {
			name = kp.Name
		}

		trust, fp, code := trustAndFP(c.PeerID)
		attIP := ip
		if kp, ok := known[c.PeerID]; ok && trust == e2e.TrustChanged && kp.PendingIP != "" {
			attIP = kp.PendingIP
		}
		invName, canAttest := attestInfo(attIP, trust)
		outMap[c.PeerID] = ConversationView{
			InviteName:  invName,
			CanAttest:   canAttest,
			PeerID:      c.PeerID,
			PeerName:    name,
			LastText:    c.LastText,
			LastTS:      c.LastTS.Unix(),
			Unread:      c.Unread,
			Online:      online,
			IP:          ip,
			Fingerprint: fp,
			Trust:       trust,
			Code:        code,
		}
	}

	for id, p := range peersMap {
		trust, fp, code := trustAndFP(id)
		invName, canAttest := attestInfo(p.IP, trust)
		outMap[id] = ConversationView{
			InviteName:  invName,
			CanAttest:   canAttest,
			PeerID:      id,
			PeerName:    p.Name,
			LastText:    "@new_contact",
			LastTS:      0,
			Unread:      0,
			Online:      true,
			IP:          p.IP,
			Fingerprint: fp,
			Trust:       trust,
			Code:        code,
		}
	}

	for id, kp := range known {
		if _, exists := outMap[id]; exists || len(kp.PendingSignPub) == 0 {
			continue
		}
		name := kp.Name
		if name == "" {
			name = shortID(id)
		}
		invName, canAttest := attestInfo(kp.PendingIP, e2e.TrustChanged)
		outMap[id] = ConversationView{
			InviteName:  invName,
			CanAttest:   canAttest,
			PeerID:      id,
			PeerName:    name,
			Online:      false,
			Fingerprint: shownFingerprint(kp),
			Trust:       e2e.TrustChanged,
			Code:        shownCode(kp),
		}
	}

	for _, e := range a.groups.List() {
		key := groupKey(e.Record.ID)
		v := ConversationView{PeerID: key, PeerName: e.Record.Name, IsGroup: true, Members: len(e.Record.Members), Inactive: !e.Active || !e.Record.Allows(myID, time.Now())}
		for _, m := range e.Record.Members {
			if !v.Inactive && e.Record.Allows(m.ID, time.Now()) {
				if len(v.Participants) < 2 {
					v.Participants = append(v.Participants, m.ID)
				}
				v.Online = v.Online || m.ID != myID && onlineAll[m.ID]
			}
		}
		if c, ok := groupConv[key]; ok {
			v.LastText, v.LastTS, v.Unread = c.LastText, c.LastTS.Unix(), c.Unread
			delete(groupConv, key)
		} else {
			v.LastText = "@new_group"
		}
		outMap[key] = v
	}
	for key, c := range groupConv {
		outMap[key] = ConversationView{PeerID: key, PeerName: "Группа", IsGroup: true, Inactive: true, LastText: c.LastText, LastTS: c.LastTS.Unix(), Unread: c.Unread}
	}

	for _, e := range a.channels.List() {
		key := channelKey(e.Record.ID)
		v := ConversationView{PeerID: key, PeerName: e.Record.Name, IsChannel: true, Inactive: !e.Active, CanPost: e.Active && e.Record.IsPublisher(myID)}
		if !v.Inactive {
			v.Participants = []string{e.Record.Owner().ID}
			for _, editor := range e.Record.Editors {
				if editor.ID != v.Participants[0] {
					v.Participants = append(v.Participants, editor.ID)
					break
				}
			}
		}
		if c, ok := chanConv[key]; ok {
			v.LastText, v.LastTS, v.Unread = c.LastText, c.LastTS.Unix(), c.Unread
			delete(chanConv, key)
		} else {
			v.LastText = "@new_channel"
		}
		outMap[key] = v
	}
	for key, c := range chanConv {
		outMap[key] = ConversationView{PeerID: key, PeerName: "Канал", IsChannel: true, Inactive: true, LastText: c.LastText, LastTS: c.LastTS.Unix(), Unread: c.Unread}
	}

	out := make([]ConversationView, 0, len(outMap))
	for _, v := range outMap {
		out = append(out, v)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		return out[i].LastTS > out[j].LastTS
	})
	return out
}

type SecurityEvent struct {
	Kind      string `json:"kind"`
	PeerID    string `json:"peerId"`
	PeerName  string `json:"peerName"`
	Timestamp int64  `json:"timestamp"`
}

func (a *App) GetSecurityLog() []SecurityEvent {
	list := a.audit.List()
	out := make([]SecurityEvent, 0, len(list))
	for _, e := range list {
		name := e.PeerName
		if name == "" {
			name = shortID(e.PeerID)
		}
		out = append(out, SecurityEvent{Kind: e.Kind, PeerID: e.PeerID, PeerName: name, Timestamp: e.Time.Unix()})
	}
	return out
}

func (a *App) ReportCodeMismatch(peerID string) {
	name := shortID(peerID)
	if kp, ok := a.knownPeers.Get(peerID); ok && kp.Name != "" {
		name = kp.Name
	}
	a.audit.Add(audit.Event{Kind: "mismatch", PeerID: peerID, PeerName: name})
	runtime.EventsEmit(a.ctx, "security:event", "mismatch")
}

func (a *App) AttestPeer(peerID, code string) error {
	if err := a.dataProblem(); err != nil {
		return err
	}
	if !a.isAdmin() {
		return errors.New("not an administrator")
	}
	kp, ok := a.knownPeers.Get(peerID)
	if !ok {
		return errors.New("unknown peer")
	}
	shown := kp.SignPub
	changed := len(kp.PendingSignPub) > 0
	if changed {
		shown = kp.PendingSignPub
	}
	if !e2e.CodesEqual(e2e.CodeFor(shown), code) {
		return e2e.ErrCodeMismatch
	}

	ip := ""
	if changed {
		ip = kp.PendingIP
	} else {
		a.mu.Lock()
		if p, ok := a.peersByID[peerID]; ok {
			ip = p.IP
		}
		a.mu.Unlock()
	}
	if ip == "" {
		return errors.New("peer address unknown: the peer must be online")
	}
	record, ok := a.invites.ByNetworkIP(a.networkID(), ip)
	if !ok || record.ServerKey != "" && record.ServerKey != a.networkID() {
		return errors.New("no invite was issued for this address")
	}

	if record.Peer != "" && (record.Peer != peerID || record.Identity != base64.StdEncoding.EncodeToString(shown)) {
		return errors.New("identity differs from the approved device request")
	}
	att := trust.Issue(a.e2eKeys.PrivateKey(), a.myID, peerID, shown)
	if err := a.issued.Put(att); err != nil {
		return err
	}
	var err error
	if changed {
		_, err = a.knownPeers.AcceptAttestedKey(peerID, shown, a.myID)
	} else {
		_, err = a.knownPeers.SetAttested(peerID, shown, a.myID)
	}
	if err != nil {
		return err
	}
	runtime.EventsEmit(a.ctx, "peers:updated", a.GetPeers())
	go a.deliverAttestations()
	return nil
}

func (a *App) deliverAttestations() {
	if a.issued == nil {
		return
	}
	list := a.issued.Undelivered()
	if len(list) == 0 {
		return
	}
	a.mu.Lock()
	online := make(map[string]peers.Peer, len(a.peersByID))
	for k, v := range a.peersByID {
		online[k] = v
	}
	a.mu.Unlock()
	for _, att := range list {
		p, ok := online[att.PeerID]
		if !ok {
			continue
		}
		if err := transfer.Dialer(a.dialTunnel).SendAttestation(p.IP, p.TCPPort, p.ID, a.myID, att, a.e2eKeys, a.knownPeers); err == nil {
			_ = a.issued.MarkDelivered(att.PeerID, att.Sig)
		}
	}
}

func (a *App) onAttestReceived(senderID string, att *trust.Attestation) {
	a.mu.Lock()
	cfg := a.clientConf
	myID := a.myID
	own := a.e2eKeys.SignPublic
	disc := a.discovery
	a.mu.Unlock()
	if cfg == nil || cfg.AdminSignPub == "" || att == nil {
		return
	}
	adminPub, err := base64.StdEncoding.DecodeString(cfg.AdminSignPub)
	if err != nil {
		return
	}
	if senderID != cfg.AdminID || att.By != cfg.AdminID || !att.Covers(myID, own) || !att.Verify(adminPub) {
		return
	}
	if err := trust.SaveMine(myAttPath(), *att); err != nil {
		a.log("could not save administrator confirmation: " + err.Error())
		return
	}
	a.mu.Lock()
	a.myAtt = att
	a.mu.Unlock()
	if disc != nil {
		disc.SetAttestation(att)
	}
	a.log("Administrator confirmed your identity")
}

func (a *App) ConfirmPeer(peerID, code string) error {
	if err := a.knownPeers.Confirm(peerID, code); err != nil {
		return err
	}
	runtime.EventsEmit(a.ctx, "peers:updated", a.GetPeers())
	return nil
}

type SearchHit struct {
	MessageID string `json:"messageId"`
	PeerID    string `json:"peerId"`
	PeerName  string `json:"peerName"`
	Text      string `json:"text"`
	IsFile    bool   `json:"isFile"`
	FromMe    bool   `json:"fromMe"`
	Timestamp int64  `json:"timestamp"`
}

func (a *App) SearchMessages(query string) []SearchHit {
	query = strings.TrimSpace(query)
	if len([]rune(query)) < 2 {
		return []SearchHit{}
	}
	return a.SearchHistory(query, false, "", 0, 0)
}

func (a *App) SearchHistory(query string, files bool, author string, since, until int64) []SearchHit {
	msgs := a.store.SearchFiltered(store.Filter{Query: query, Files: files, Author: author, Since: since, Until: until}, 30)
	known := a.knownPeers.List()
	a.mu.Lock()
	online := make(map[string]peers.Peer, len(a.peersByID))
	for k, v := range a.peersByID {
		online[k] = v
	}
	a.mu.Unlock()

	out := make([]SearchHit, 0, len(msgs))
	for _, m := range msgs {
		name := shortID(m.PeerID)
		if isChannelPeer(m.PeerID) {
			name = "Канал"
			if e, ok := a.channels.Get(channelIDOf(m.PeerID)); ok {
				name = e.Record.Name
			}
		} else if isGroupPeer(m.PeerID) {
			name = "Группа"
			if e, ok := a.groups.Get(groupIDOf(m.PeerID)); ok {
				name = e.Record.Name
			}
		} else if p, ok := online[m.PeerID]; ok {
			name = p.Name
		} else if kp, ok := known[m.PeerID]; ok && kp.Name != "" {
			name = kp.Name
		}
		text := m.Text
		if m.IsFile {
			text = m.FileName
		}
		out = append(out, SearchHit{
			MessageID: m.ID, PeerID: m.PeerID, PeerName: name, Text: text,
			IsFile: m.IsFile, FromMe: m.FromMe, Timestamp: m.Timestamp.Unix(),
		})
	}
	return out
}

const appVersion = "1.0.0-beta"

func (a *App) GetVersion() string { return appVersion }

func (a *App) SetWindowTheme(theme string) {
	switch theme {
	case "light":
		runtime.WindowSetLightTheme(a.ctx)
	case "dark":
		runtime.WindowSetDarkTheme(a.ctx)
	default:
		runtime.WindowSetSystemDefaultTheme(a.ctx)
	}
}

func (a *App) ForgetServerHostKey(host, port string) error {
	return ssh.ForgetHostKey(strings.TrimSpace(host), strings.TrimSpace(port))
}

type MessagePage struct {
	FirstUnread string        `json:"firstUnread,omitempty"`
	Messages    []MessageView `json:"messages"`
	More        bool          `json:"more"`
}

func (a *App) GetMessagesPage(peerID, before string) (MessagePage, error) {
	items, more, err := a.store.Page(peerID, before, 80)
	if err != nil {
		return MessagePage{}, err
	}
	page := MessagePage{Messages: make([]MessageView, len(items)), More: more}
	if before == "" {
		page.FirstUnread = a.store.FirstUnread(peerID)
	}
	for i, m := range items {
		page.Messages[i] = toMessageView(m)
	}
	return page, nil
}

func (a *App) GetMessages(peerID string) []MessageView {
	msgs := a.store.Messages(peerID)
	out := make([]MessageView, len(msgs))
	for i, m := range msgs {
		out[i] = toMessageView(m)
	}
	return out
}

func (a *App) SetActiveChat(peerID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.activeChat = peerID
}

const maxMessageBytes = 200_000

func (a *App) SendMessage(peerID, text, replyToID, replyToText string) error {
	if len(text) > maxMessageBytes {
		return fmt.Errorf("message too long")
	}
	if isGroupPeer(peerID) {
		return a.sendGroupMessage(peerID, text, replyToID, replyToText)
	}
	if isChannelPeer(peerID) {
		return a.sendChannelMessage(peerID, text, replyToID, replyToText)
	}
	if err := a.checkDirectRecipient(peerID); err != nil {
		return err
	}

	msg := store.Message{
		ID: newUUID(), PeerID: peerID, FromMe: true, Text: text,
		Timestamp: time.Now(), Pending: true, Read: false, ReplyToID: replyToID, ReplyToText: replyToText,
	}
	kp, _ := a.knownPeers.Get(peerID)
	msg.Network = a.networkID()
	msg.RecipientKeys = map[string]string{peerID: base64.StdEncoding.EncodeToString(kp.SignPub)}
	if err := a.store.Add(msg); err != nil {
		return err
	}
	runtime.EventsEmit(a.ctx, "message:sent", toMessageView(msg))
	go a.processPendingMessages()
	return nil
}

func (a *App) sendStoredFile(p peers.Peer, myName, groupID string, m store.Message, progress func(int64, int64)) error {
	f, size, err := a.store.OpenAttachment(m)
	if err != nil {
		return err
	}
	defer f.Close()
	hdr := transfer.Header{Type: "file", SHA256: m.FileSHA256, GroupID: groupID, Name: m.FileName, Size: size, MessageID: m.ID, Timestamp: m.Timestamp.Unix(), SenderName: myName, ReplyToID: m.ReplyToID, ReplyToText: m.ReplyToText}
	return transfer.Dialer(a.dialTunnel).SendFile(p.IP, p.TCPPort, p.ID, a.myID, hdr, f, a.e2eKeys, a.knownPeers, progress)
}

func (a *App) DeleteChat(peerID string) {
	if isGroupPeer(peerID) || isChannelPeer(peerID) {
		_ = a.store.DeleteConversation(peerID)
		runtime.EventsEmit(a.ctx, "chat:deleted", peerID)
		return
	}
	_ = a.store.DeleteConversation(peerID)
	runtime.EventsEmit(a.ctx, "chat:deleted", peerID)

	a.mu.Lock()
	p, online := a.peersByID[peerID]
	a.mu.Unlock()

	if online {
		go func() {
			_ = transfer.Dialer(a.dialTunnel).SendDeleteChat(p.IP, p.TCPPort, p.ID, a.myID, a.e2eKeys, a.knownPeers)
		}()
	}
}

func (a *App) onDeleteChat(peerID string) {
	_ = a.store.DeleteConversation(peerID)
	runtime.EventsEmit(a.ctx, "chat:deleted", peerID)
}

func (a *App) onChatReceived(peerID string, hdr transfer.Header) bool {
	if hdr.GroupID != "" {
		return a.scopeInbound(peerID, hdr, nil) == groupOK
	}
	msg := store.Message{
		ID: hdr.MessageID, PeerID: peerID, FromMe: false, Text: hdr.Content,
		Timestamp: time.Unix(hdr.Timestamp, 0), Read: false, ReplyToID: hdr.ReplyToID, ReplyToText: hdr.ReplyToText,
	}
	if kp, ok := a.knownPeers.Get(peerID); ok {
		msg.Network = a.networkID()
		msg.RecipientKeys = map[string]string{peerID: base64.StdEncoding.EncodeToString(kp.SignPub)}
	}
	added, err := a.addIncomingBody(msg, nil, 0)
	if !added || err != nil {
		return err == nil
	}
	runtime.EventsEmit(a.ctx, "message:received", toMessageView(msg))
	go a.refreshTray()

	a.mu.Lock()
	isActive := a.activeChat == peerID
	a.mu.Unlock()

	if !isActive || a.windowHidden() {
		a.notifyMessage(msg)
	}
	return true
}

func (a *App) onFileReceived(peerID string, hdr transfer.Header, body io.Reader) bool {
	if hdr.GroupID != "" {
		return a.scopeInbound(peerID, hdr, body) == groupOK
	}
	msg := store.Message{
		ID: hdr.MessageID, PeerID: peerID, FromMe: false, FileName: transfer.SafeFileName(hdr.Name), FileSHA256: hdr.SHA256, IsFile: true,
		Timestamp: time.Unix(hdr.Timestamp, 0), Read: false, ReplyToID: hdr.ReplyToID, ReplyToText: hdr.ReplyToText,
	}
	if kp, ok := a.knownPeers.Get(peerID); ok {
		msg.Network = a.networkID()
		msg.RecipientKeys = map[string]string{peerID: base64.StdEncoding.EncodeToString(kp.SignPub)}
	}
	added, err := a.addIncomingBody(msg, body, hdr.Size)
	if !added || err != nil {
		return err == nil
	}
	runtime.EventsEmit(a.ctx, "message:received", toMessageView(msg))
	go a.refreshTray()

	a.mu.Lock()
	isActive := a.activeChat == peerID
	a.mu.Unlock()

	if !isActive || a.windowHidden() {
		a.notifyMessage(msg)
	}
	return true
}

func (a *App) MarkRead(peerID string) {
	if a.windowHidden() {
		return
	}
	if isGroupPeer(peerID) || isChannelPeer(peerID) {
		_, _ = a.store.MarkMessagesRead(peerID)
		go a.refreshTray()
		return
	}
	ids, _ := a.store.MarkMessagesRead(peerID)
	if len(ids) == 0 {
		return
	}
	go a.refreshTray()

	a.mu.Lock()
	p, ok := a.peersByID[peerID]
	a.mu.Unlock()

	go func() {
		if ok && transfer.Dialer(a.dialTunnel).SendReadReceipt(p.IP, p.TCPPort, p.ID, a.myID, ids, a.e2eKeys, a.knownPeers) == nil {
			return
		}
		_ = a.mailboxSendRead(peerID, ids)
	}()
}

func (a *App) onReadReceipt(peerID string, msgIDs []string) {
	for _, id := range msgIDs {
		m, ok := a.store.GetMessage(id)
		if !ok || !m.FromMe || m.PeerID != peerID || m.Read {
			continue
		}
		if err := a.store.UpdateMessage(id, false, true); err != nil {
			continue
		}
		m.Read = true
		m.Pending = false
		runtime.EventsEmit(a.ctx, "message:updated", toMessageView(m))
	}
}

func (a *App) ForgetPeer(peerID string) error { return a.knownPeers.Delete(peerID) }
