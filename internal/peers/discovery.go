package peers

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/tun/netstack"
	"wisp/internal/e2e"
	"wisp/internal/trust"
)

const (
	BroadcastPort    = 51821
	AnnounceInterval = 1 * time.Second
	PeerTimeout      = 5 * time.Second
	ProtocolVersion  = 1

	WarmupSweeps        = 5
	WarmupSweepInterval = 3 * time.Second
	SweepInterval       = 20 * time.Second

	RecentTTL = 15 * time.Minute

	maxNameRunes = 64
)

type Peer struct {
	ID       string
	Name     string
	IP       string
	TCPPort  int
	SignPub  []byte
	LastSeen time.Time
}

type discoveryMsg struct {
	V       int    `json:"v"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	TCPPort int    `json:"tcp_port"`
	SignPub string `json:"sign_pub"`
	TS      int64  `json:"ts"`
	Bye     bool   `json:"bye,omitempty"`
	Sig     string `json:"sig"`

	Att *trust.Attestation `json:"att,omitempty"`
}

func (m *discoveryMsg) canonical() []byte {
	return []byte(fmt.Sprintf("WISP-DISC-v%d|%s|%s|%d|%s|%d|%t",
		m.V, m.ID, m.Name, m.TCPPort, m.SignPub, m.TS, m.Bye))
}

type Discovery struct {
	id           string
	name         string
	tcpPort      int
	bindIP       string
	subnetPrefix string
	keys         *e2e.KeyPair
	knownPeers   *e2e.KnownPeers
	peers        map[string]*Peer
	recent       map[string]time.Time
	sweepsDone   int
	lastSweep    time.Time
	mu           sync.RWMutex
	onUpdate     func([]Peer)
	anchorID     string
	anchorPub    []byte
	myAtt        *trust.Attestation
	stopCh       chan struct{}
	conn         net.PacketConn

	sent       atomic.Uint64
	received   atomic.Uint64
	readErrors atomic.Uint64
	lastHeard  atomic.Int64
	logf       func(string)
	heard      map[string]bool
}

func NewDiscovery(
	network *netstack.Net,
	id, name string, tcpPort int, bindIP, subnetPrefix string,
	keys *e2e.KeyPair,
	knownPeers *e2e.KnownPeers,
	onUpdate func([]Peer),
) (*Discovery, error) {
	if subnetPrefix == "" {
		subnetPrefix = "10.10.0."
	}
	listenIP := net.ParseIP(bindIP)
	if listenIP == nil {
		return nil, fmt.Errorf("invalid discovery address")
	}
	conn, err := network.ListenUDP(&net.UDPAddr{IP: listenIP, Port: BroadcastPort})
	if err != nil {
		return nil, fmt.Errorf("listen udp %d: %w (application already running?)", BroadcastPort, err)
	}
	d := &Discovery{
		id:           id,
		name:         name,
		tcpPort:      tcpPort,
		bindIP:       bindIP,
		subnetPrefix: subnetPrefix,
		keys:         keys,
		knownPeers:   knownPeers,
		peers:        make(map[string]*Peer),
		recent:       make(map[string]time.Time),
		heard:        make(map[string]bool),
		onUpdate:     onUpdate,
		stopCh:       make(chan struct{}),
		conn:         conn,
	}
	go d.listenLoop()
	go d.announceLoop()
	go d.cleanupLoop()
	return d, nil
}

func (d *Discovery) SetLogger(fn func(string)) {
	d.mu.Lock()
	d.logf = fn
	d.mu.Unlock()
}

func (d *Discovery) logline(msg string) {
	d.mu.RLock()
	fn := d.logf
	d.mu.RUnlock()
	if fn != nil {
		fn(msg)
	}
}

func (d *Discovery) noteHeard(id, name, ip string) {
	d.mu.Lock()
	first := !d.heard[id]
	d.heard[id] = true
	d.mu.Unlock()
	if first {
		d.logline("Discovery: heard " + name + " at " + ip)
	}
}

type Stats struct {
	Sent       uint64
	Received   uint64
	ReadErrors uint64
	LastHeard  time.Time
	Peers      int
}

func (d *Discovery) Stats() Stats {
	st := Stats{Sent: d.sent.Load(), Received: d.received.Load(), ReadErrors: d.readErrors.Load()}
	if ns := d.lastHeard.Load(); ns > 0 {
		st.LastHeard = time.Unix(0, ns)
	}
	d.mu.RLock()
	st.Peers = len(d.peers)
	d.mu.RUnlock()
	return st
}

func fatalReadError(err error) bool {
	return errors.Is(err, net.ErrClosed)
}

func (d *Discovery) Stop() {
	select {
	case <-d.stopCh:
		return
	default:
		close(d.stopCh)
	}
	_ = d.conn.Close()
}

func (d *Discovery) SetAnchor(adminID string, adminPub []byte) {
	d.mu.Lock()
	d.anchorID = adminID
	d.anchorPub = append([]byte(nil), adminPub...)
	d.mu.Unlock()
}

func (d *Discovery) SetAttestation(att *trust.Attestation) {
	d.mu.Lock()
	d.myAtt = att
	d.mu.Unlock()
}

func (d *Discovery) anchorIDValue() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.anchorID
}

func (d *Discovery) attestationValid(msg *discoveryMsg, signPub []byte) bool {
	d.mu.RLock()
	id, pub := d.anchorID, d.anchorPub
	d.mu.RUnlock()
	if id == "" || len(pub) != ed25519.PublicKeySize {
		return false
	}
	if msg.ID == id {
		return e2e.PubEquals(pub, signPub)
	}
	att := msg.Att
	if att == nil || att.By != id || !att.Covers(msg.ID, signPub) {
		return false
	}
	return att.Verify(pub)
}

func (d *Discovery) buildAnnounce(bye bool) []byte {
	msg := discoveryMsg{
		V:       ProtocolVersion,
		ID:      d.id,
		Name:    d.name,
		TCPPort: d.tcpPort,
		SignPub: base64.StdEncoding.EncodeToString(d.keys.SignPublic),
		TS:      time.Now().Unix(),
		Bye:     bye,
	}
	msg.Sig = base64.StdEncoding.EncodeToString(
		ed25519.Sign(d.keys.PrivateKey(), msg.canonical()),
	)
	d.mu.RLock()
	if d.myAtt != nil {
		att := *d.myAtt
		msg.Att = &att
	}
	d.mu.RUnlock()
	data, _ := json.Marshal(msg)
	return data
}

func (d *Discovery) BroadcastBye() {
	d.sendTargets(d.buildAnnounce(true))
}

func (d *Discovery) List() []Peer {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]Peer, 0, len(d.peers))
	for _, p := range d.peers {
		out = append(out, *p)
	}
	return out
}

func (d *Discovery) listenLoop() {
	buf := make([]byte, 4096)
	for {
		select {
		case <-d.stopCh:
			return
		default:
		}
		_ = d.conn.SetReadDeadline(time.Now().Add(1 * time.Second))
		n, source, err := d.conn.ReadFrom(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			if fatalReadError(err) {
				return
			}

			if d.readErrors.Add(1) == 1 {
				d.logline("Discovery: ignoring a transient receive error (" + err.Error() + ")")
			}
			time.Sleep(20 * time.Millisecond)
			continue
		}
		addr, ok := source.(*net.UDPAddr)
		if !ok {
			continue
		}
		var msg discoveryMsg
		if err := json.Unmarshal(buf[:n], &msg); err != nil {
			continue
		}
		if msg.ID == d.id {
			continue
		}
		if msg.V != ProtocolVersion {
			continue
		}
		signPub, err := base64.StdEncoding.DecodeString(msg.SignPub)
		if err != nil || len(signPub) != ed25519.PublicKeySize {
			continue
		}
		sig, err := base64.StdEncoding.DecodeString(msg.Sig)
		if err != nil || !ed25519.Verify(ed25519.PublicKey(signPub), msg.canonical(), sig) {
			continue
		}

		if msg.Bye {
			d.mu.Lock()
			if _, ok := d.peers[msg.ID]; ok {
				delete(d.peers, msg.ID)
				d.mu.Unlock()
				if d.onUpdate != nil {
					d.onUpdate(d.List())
				}
			} else {
				d.mu.Unlock()
			}
			continue
		}

		d.received.Add(1)
		d.lastHeard.Store(time.Now().UnixNano())
		d.noteHeard(msg.ID, msg.Name, addr.IP.String())

		known, matches := d.knownPeers.Verify(msg.ID, signPub)
		attested := d.attestationValid(&msg, signPub)
		if known && !matches && attested {

			if ok, _ := d.knownPeers.AcceptAttestedKey(msg.ID, signPub, d.anchorIDValue()); ok {
				known, matches = true, true
				if d.onUpdate != nil {
					d.onUpdate(d.List())
				}
			}
		}
		if known && !matches {

			if isNew, _ := d.knownPeers.NoteKeyChangeFrom(msg.ID, signPub, addr.IP.String()); isNew && d.onUpdate != nil {
				d.onUpdate(d.List())
			}
			continue
		}
		if !known {
			if _, _, err := d.knownPeers.Update(msg.ID, msg.Name, signPub); err != nil {
				continue
			}
		}
		if attested {
			if ok, _ := d.knownPeers.SetAttested(msg.ID, signPub, d.anchorIDValue()); ok && d.onUpdate != nil {
				d.onUpdate(d.List())
			}
		}

		name := msg.Name
		if r := []rune(name); len(r) > maxNameRunes {
			name = string(r[:maxNameRunes])
		}

		ip := addr.IP.String()
		now := time.Now()
		d.mu.Lock()
		p, exists := d.peers[msg.ID]
		changed := !exists || p.IP != ip || p.TCPPort != msg.TCPPort || p.Name != name
		if exists {
			p.LastSeen = now
			p.IP = ip
			p.TCPPort = msg.TCPPort
			p.Name = name
			p.SignPub = signPub
		} else {
			d.peers[msg.ID] = &Peer{
				ID: msg.ID, Name: name, IP: ip,
				TCPPort: msg.TCPPort, SignPub: signPub,
				LastSeen: now,
			}
		}
		d.recent[ip] = now
		d.mu.Unlock()

		if !exists {
			d.sendTo(d.buildAnnounce(false), ip)
		}

		if changed && d.onUpdate != nil {
			d.onUpdate(d.List())
		}
	}
}

func (d *Discovery) announceLoop() {
	ticker := time.NewTicker(AnnounceInterval)
	defer ticker.Stop()
	d.announceOnce()
	for {
		select {
		case <-d.stopCh:
			return
		case <-ticker.C:
			d.announceOnce()
		}
	}
}

func (d *Discovery) announceOnce() {
	data := d.buildAnnounce(false)
	d.sendTargets(data)
	if d.sweepDue() {
		d.sweep(data)
	}
}

func (d *Discovery) sweepDue() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	interval := SweepInterval
	if d.sweepsDone < WarmupSweeps {
		interval = WarmupSweepInterval
	}
	if d.lastSweep.IsZero() || time.Since(d.lastSweep) >= interval {
		d.lastSweep = time.Now()
		d.sweepsDone++
		return true
	}
	return false
}

func (d *Discovery) targetIPs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	out := make([]string, 0, len(d.recent))
	for ip, seen := range d.recent {
		if now.Sub(seen) > RecentTTL {
			delete(d.recent, ip)
			continue
		}
		out = append(out, ip)
	}
	return out
}

func (d *Discovery) sendTo(data []byte, ip string) {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return
	}
	if _, err := d.conn.WriteTo(data, &net.UDPAddr{IP: parsed, Port: BroadcastPort}); err == nil {
		d.sent.Add(1)
	}
}

func (d *Discovery) sendTargets(data []byte) {
	for _, ip := range d.targetIPs() {
		d.sendTo(data, ip)
	}
}

func (d *Discovery) sweep(data []byte) {
	d.sendTo(data, d.subnetPrefix+"255")
	for i := 2; i <= 254; i++ {
		ip := fmt.Sprintf("%s%d", d.subnetPrefix, i)
		if ip == d.bindIP {
			continue
		}
		d.sendTo(data, ip)
	}
}

func (d *Discovery) cleanupLoop() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-d.stopCh:
			return
		case <-ticker.C:
			now := time.Now()
			changed := false
			d.mu.Lock()
			for id, p := range d.peers {
				if now.Sub(p.LastSeen) > PeerTimeout {
					delete(d.peers, id)
					changed = true
				}
			}
			d.mu.Unlock()
			if changed && d.onUpdate != nil {
				d.onUpdate(d.List())
			}
		}
	}
}
