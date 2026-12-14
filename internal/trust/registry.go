package trust

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"wisp/internal/secure"
)

func readJSON(path string, v interface{}) error {
	data, err := secure.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return json.Unmarshal(data, v)
}

func writeJSON(path string, v interface{}) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return secure.WriteFile(path, data, 0o600)
}

type InviteRecord struct {
	Employee  string `json:"employee,omitempty"`
	Peer      string `json:"peer,omitempty"`
	Identity  string `json:"identity,omitempty"`
	DeviceID  string `json:"deviceId,omitempty"`
	PublicKey string `json:"publicKey,omitempty"`
	ServerKey string `json:"serverKey,omitempty"`
	Revoked   bool   `json:"revoked,omitempty"`
	Name      string `json:"name"`
	IP        string `json:"ip"`
	Created   int64  `json:"created"`
}

type Invites struct {
	mu   sync.Mutex
	path string
	list []InviteRecord
}

func OpenInvites(path string) (*Invites, error) {
	v := &Invites{path: path}
	return v, readJSON(path, &v.list)
}

func (v *Invites) Add(name, ip string) error {
	return v.Save(InviteRecord{Name: name, IP: ip, Created: time.Now().Unix()})
}

func (v *Invites) List() []InviteRecord {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]InviteRecord{}, v.list...)
}

func (v *Invites) Save(rec InviteRecord) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	next := append([]InviteRecord{}, v.list...)
	index := -1
	for i, old := range next {
		if old.ServerKey == rec.ServerKey && (rec.DeviceID != "" && old.DeviceID == rec.DeviceID || rec.DeviceID == "" && old.DeviceID == "" && old.IP == rec.IP) {
			index = i
			break
		}
	}
	if index < 0 {
		next = append(next, rec)
	} else {
		next[index] = rec
	}
	if err := writeJSON(v.path, next); err != nil {
		return err
	}
	v.list = next
	return nil
}

func (v *Invites) Clear() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.list = nil
	return writeJSON(v.path, v.list)
}

func (v *Invites) BindLegacy(server string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	next := append([]InviteRecord(nil), v.list...)
	dirty := false
	for i := range next {
		if next[i].ServerKey == "" {
			next[i].ServerKey = server
			dirty = true
		}
	}
	if !dirty {
		return nil
	}
	if err := writeJSON(v.path, next); err != nil {
		return err
	}
	v.list = next
	return nil
}

func (v *Invites) ByIP(ip string) (InviteRecord, bool) { return v.ByNetworkIP("", ip) }

func (v *Invites) ByNetworkIP(network, ip string) (InviteRecord, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for i := len(v.list) - 1; i >= 0; i-- {
		r := v.list[i]
		if r.IP == ip && (network == "" || r.ServerKey == network) {
			if r.Revoked {
				return InviteRecord{}, false
			}
			return r, true
		}
	}
	return InviteRecord{}, false
}

type IssuedRecord struct {
	Attestation
	Delivered bool `json:"delivered"`
}

type Issued struct {
	mu     sync.Mutex
	path   string
	byPeer map[string]IssuedRecord
}

func OpenIssued(path string) (*Issued, error) {
	s := &Issued{path: path, byPeer: make(map[string]IssuedRecord)}
	return s, readJSON(path, &s.byPeer)
}

func (s *Issued) Put(att Attestation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byPeer[att.PeerID] = IssuedRecord{Attestation: att}
	return writeJSON(s.path, s.byPeer)
}

func (s *Issued) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byPeer = make(map[string]IssuedRecord)
	return writeJSON(s.path, s.byPeer)
}

func (s *Issued) Undelivered() []Attestation {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Attestation
	for _, r := range s.byPeer {
		if !r.Delivered {
			out = append(out, r.Attestation)
		}
	}
	return out
}

func (s *Issued) MarkDelivered(peerID, sig string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.byPeer[peerID]
	if !ok || r.Sig != sig {
		return nil
	}
	r.Delivered = true
	s.byPeer[peerID] = r
	return writeJSON(s.path, s.byPeer)
}

func LoadMine(path string) (*Attestation, error) {
	var a Attestation
	if err := readJSON(path, &a); err != nil {
		return nil, err
	}
	if a.Sig == "" {
		return nil, nil
	}
	return &a, nil
}

func SaveMine(path string, a Attestation) error { return writeJSON(path, a) }
