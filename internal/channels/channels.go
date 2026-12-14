package channels

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"wisp/internal/secure"
)

const (
	MaxEditors   = 10
	MaxNameRunes = 64

	MaxFileBytes = 10 << 20

	MaxRecipients = 200

	RecentPosts  = 20
	RecentWindow = 30 * 24 * time.Hour

	ByAdmin = "admin"
	ByOwner = "owner"
)

var (
	ErrInvalid      = errors.New("invalid channel record")
	ErrBadSignature = errors.New("bad channel signature")
	ErrNotAllowed   = errors.New("channel change is not allowed for this signer")

	idRe = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)
)

func ValidID(s string) bool { return idRe.MatchString(s) }

func CleanName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxNameRunes {
		s = string(r[:MaxNameRunes])
	}
	return s
}

type Member struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Pub  string `json:"pub"`
}

type Grant struct {
	Epoch     int64  `json:"epoch"`
	OwnerID   string `json:"owner_id"`
	OwnerName string `json:"owner_name"`
	OwnerPub  string `json:"owner_pub"`
	Sig       string `json:"sig"`
}

type Record struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Grant     Grant    `json:"grant"`
	Editors   []Member `json:"editors,omitempty"`
	Version   int64    `json:"version"`
	Disbanded bool     `json:"disbanded,omitempty"`
	Signer    string   `json:"signer"`
	Sig       string   `json:"sig"`
}

func decodePub(s string) (ed25519.PublicKey, bool) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, false
	}
	return ed25519.PublicKey(b), true
}

func grantInput(channelID string, g Grant) []byte {
	return []byte(fmt.Sprintf("WISP-CHAN-GRANT-v2\n%s|%d|%s|%s", channelID, g.Epoch, g.OwnerID, g.OwnerPub))
}

func NewGrant(channelID string, epoch int64, owner Member, adminPriv ed25519.PrivateKey) Grant {
	g := Grant{Epoch: epoch, OwnerID: owner.ID, OwnerName: owner.Name, OwnerPub: owner.Pub}
	g.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(adminPriv, grantInput(channelID, g)))
	return g
}

func (r Record) signingInput() []byte {
	r.Sig = ""
	b, _ := json.Marshal(r)
	return append([]byte("WISP-CHAN-v1\n"), b...)
}

func (r *Record) Sign(signer string, priv ed25519.PrivateKey) {
	r.Signer = signer
	r.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, r.signingInput()))
}

func (r Record) Owner() Member {
	return Member{ID: r.Grant.OwnerID, Name: r.Grant.OwnerName, Pub: r.Grant.OwnerPub}
}

func (r Record) Epoch() int64 { return r.Grant.Epoch }

func (r Record) IsPublisher(id string) bool {
	if id == "" {
		return false
	}
	if r.Owner().ID == id {
		return true
	}
	for _, e := range r.Editors {
		if e.ID == id {
			return true
		}
	}
	return false
}

func (r Record) Publisher(id string) (Member, bool) {
	if o := r.Owner(); o.ID == id && id != "" {
		return o, true
	}
	for _, e := range r.Editors {
		if e.ID == id {
			return e, true
		}
	}
	return Member{}, false
}

func (r Record) Clone() Record {
	c := r
	c.Editors = append([]Member(nil), r.Editors...)
	return c
}

func (r Record) Verify(adminPub ed25519.PublicKey) error {
	if len(adminPub) != ed25519.PublicKeySize {
		return ErrInvalid
	}
	if !ValidID(r.ID) || r.Version < 1 {
		return ErrInvalid
	}
	if name := strings.TrimSpace(r.Name); name == "" || len([]rune(r.Name)) > MaxNameRunes {
		return ErrInvalid
	}
	if len(r.Editors) > MaxEditors {
		return ErrInvalid
	}

	g := r.Grant
	ownerPub, ok := decodePub(g.OwnerPub)
	if !ok || g.OwnerID == "" || len(g.OwnerID) > 64 || len([]rune(g.OwnerName)) > MaxNameRunes || g.Epoch < 1 {
		return ErrInvalid
	}
	gsig, err := base64.StdEncoding.DecodeString(g.Sig)
	if err != nil || !ed25519.Verify(adminPub, grantInput(r.ID, g), gsig) {
		return ErrBadSignature
	}

	seen := map[string]bool{g.OwnerID: true}
	for _, e := range r.Editors {
		if _, ok := decodePub(e.Pub); !ok || e.ID == "" || len(e.ID) > 64 || seen[e.ID] || len([]rune(e.Name)) > MaxNameRunes {
			return ErrInvalid
		}
		seen[e.ID] = true
	}

	var recKey ed25519.PublicKey
	switch r.Signer {
	case ByAdmin:
		recKey = adminPub
	case ByOwner:
		recKey = ownerPub
		if r.Disbanded {
			return ErrNotAllowed
		}
	default:
		return ErrInvalid
	}
	sig, err := base64.StdEncoding.DecodeString(r.Sig)
	if err != nil || !ed25519.Verify(recKey, r.signingInput(), sig) {
		return ErrBadSignature
	}
	return nil
}

type Entry struct {
	Record Record `json:"record"`
	Active bool   `json:"active"`

	Unsent []string `json:"unsent,omitempty"`

	Seen []string `json:"seen,omitempty"`
}

func (e Entry) clone() Entry {
	e.Record = e.Record.Clone()
	e.Unsent = append([]string(nil), e.Unsent...)
	e.Seen = append([]string(nil), e.Seen...)
	return e
}

type Outcome int

const (
	Ignored Outcome = iota
	Created
	Updated
	Disbanded
)

type Store struct {
	mu      sync.Mutex
	path    string
	entries map[string]*Entry
}

func New(path string) *Store { return &Store{path: path, entries: make(map[string]*Entry)} }

func Load(path string) (*Store, error) {
	s := New(path)
	data, err := secure.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, &s.entries); err != nil {
		_ = os.WriteFile(fmt.Sprintf("%s.corrupt-%d", path, time.Now().Unix()), data, 0o600)
		s.entries = make(map[string]*Entry)
		return s, fmt.Errorf("channels file is corrupt (a copy was kept): %w", err)
	}
	for id, e := range s.entries {
		if e == nil || e.Record.ID != id {
			delete(s.entries, id)
		}
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return err
	}
	return secure.WriteFile(s.path, data, 0o600)
}

func (s *Store) Get(id string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[id]
	if !ok {
		return Entry{}, false
	}
	return e.clone(), true
}

func (s *Store) List() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e.clone())
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Record.Name), strings.ToLower(out[j].Record.Name)
		if a != b {
			return a < b
		}
		return out[i].Record.ID < out[j].Record.ID
	})
	return out
}

func (s *Store) Put(e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := e.clone()
	s.entries[e.Record.ID] = &c
	return s.saveLocked()
}

func (s *Store) SetUnsent(id string, ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.entries[id]; ok {
		e.Unsent = append([]string(nil), ids...)
		return s.saveLocked()
	}
	return nil
}

func (s *Store) AddRecipients(id string, ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[id]
	if !ok || len(ids) == 0 {
		return nil
	}
	have := make(map[string]bool, len(e.Seen))
	for _, x := range e.Seen {
		have[x] = true
	}
	unsent := make(map[string]bool, len(e.Unsent))
	for _, x := range e.Unsent {
		unsent[x] = true
	}
	for _, x := range ids {
		if !have[x] {
			e.Seen = append(e.Seen, x)
			have[x] = true
		}
		if !unsent[x] {
			e.Unsent = append(e.Unsent, x)
			unsent[x] = true
		}
	}
	return s.saveLocked()
}

func (s *Store) Apply(rec Record, adminPub ed25519.PublicKey) (Outcome, error) {
	if err := rec.Verify(adminPub); err != nil {
		return Ignored, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	ex, exists := s.entries[rec.ID]
	if !exists {
		s.entries[rec.ID] = &Entry{Record: rec.Clone(), Active: !rec.Disbanded}
		if rec.Disbanded {
			return Disbanded, s.saveLocked()
		}
		return Created, s.saveLocked()
	}
	old := ex.Record
	switch {
	case rec.Epoch() < old.Epoch():
		return Ignored, nil
	case rec.Epoch() == old.Epoch():
		if rec.Owner().ID != old.Owner().ID || rec.Owner().Pub != old.Owner().Pub {
			return Ignored, nil
		}
		if rec.Version <= old.Version {
			return Ignored, nil
		}
		if old.Disbanded && !rec.Disbanded && rec.Signer != ByAdmin {
			return Ignored, nil
		}
	}
	ex.Record = rec.Clone()
	ex.Active = !rec.Disbanded
	if err := s.saveLocked(); err != nil {
		return Ignored, err
	}
	if rec.Disbanded {
		return Disbanded, nil
	}
	return Updated, nil
}
