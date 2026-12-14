package groups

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
	MaxMembers   = 50
	MaxNameRunes = 64

	MaxFileBytes = 10 << 20
)

var (
	ErrInvalid         = errors.New("invalid group record")
	ErrBadSignature    = errors.New("bad group signature")
	ErrCreatorMismatch = errors.New("group creator does not match")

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
	ID    string `json:"id"`
	Name  string `json:"name"`
	Pub   string `json:"pub"`
	Until int64  `json:"until,omitempty"`
}

type Record struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Creator    string   `json:"creator"`
	CreatorPub string   `json:"creator_pub"`
	Version    int64    `json:"version"`
	Disbanded  bool     `json:"disbanded,omitempty"`
	Members    []Member `json:"members"`
	Sig        string   `json:"sig"`
}

func (r Record) signingInput() []byte {
	r.Sig = ""
	b, _ := json.Marshal(r)
	return append([]byte("WISP-GROUP-v1\n"), b...)
}

func (r *Record) Sign(priv ed25519.PrivateKey) {
	r.CreatorPub = base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
	r.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, r.signingInput()))
}

func decodePub(s string) (ed25519.PublicKey, bool) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, false
	}
	return ed25519.PublicKey(b), true
}

func (r Record) Verify() error {
	if !ValidID(r.ID) || r.Version < 1 {
		return ErrInvalid
	}
	if name := strings.TrimSpace(r.Name); name == "" || len([]rune(r.Name)) > MaxNameRunes {
		return ErrInvalid
	}
	if r.Creator == "" || len(r.Creator) > 64 || len(r.Members) < 1 || len(r.Members) > MaxMembers {
		return ErrInvalid
	}
	creatorPub, ok := decodePub(r.CreatorPub)
	if !ok {
		return ErrInvalid
	}
	seen := make(map[string]bool, len(r.Members))
	creatorListed := false
	for _, m := range r.Members {
		if m.Until < 0 || (m.ID == r.Creator && m.Until != 0) {
			return ErrInvalid
		}
		if m.ID == "" || len(m.ID) > 64 || seen[m.ID] || len([]rune(m.Name)) > MaxNameRunes {
			return ErrInvalid
		}
		seen[m.ID] = true
		pub, ok := decodePub(m.Pub)
		if !ok {
			return ErrInvalid
		}
		if m.ID == r.Creator {
			if !pub.Equal(creatorPub) {
				return ErrInvalid
			}
			creatorListed = true
		}
	}
	if !creatorListed {
		return ErrInvalid
	}
	sig, err := base64.StdEncoding.DecodeString(r.Sig)
	if err != nil || !ed25519.Verify(creatorPub, r.signingInput(), sig) {
		return ErrBadSignature
	}
	return nil
}

func (r Record) Allows(id string, at time.Time) bool {
	m, ok := r.Member(id)
	return !r.Disbanded && ok && (m.Until == 0 || at.Unix() < m.Until)
}

func (r Record) HasMember(id string) bool {
	for _, m := range r.Members {
		if m.ID == id {
			return true
		}
	}
	return false
}

func (r Record) Member(id string) (Member, bool) {
	for _, m := range r.Members {
		if m.ID == id {
			return m, true
		}
	}
	return Member{}, false
}

func (r Record) OthersThan(id string) []string {
	out := make([]string, 0, len(r.Members))
	for _, m := range r.Members {
		if m.ID != id {
			out = append(out, m.ID)
		}
	}
	return out
}

func (r Record) Clone() Record {
	c := r
	c.Members = append([]Member(nil), r.Members...)
	return c
}

type Entry struct {
	Record Record `json:"record"`

	Active bool `json:"active"`

	Unsent []string `json:"unsent,omitempty"`
}

func (e Entry) clone() Entry {
	e.Record = e.Record.Clone()
	e.Unsent = append([]string(nil), e.Unsent...)
	return e
}

type Outcome int

const (
	Ignored Outcome = iota
	Created
	Updated
	Deactivated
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
		return s, fmt.Errorf("groups file is corrupt (a copy was kept): %w", err)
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
	e, ok := s.entries[id]
	if !ok {
		return nil
	}
	e.Unsent = append([]string(nil), ids...)
	return s.saveLocked()
}

func (s *Store) Deactivate(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[id]
	if !ok {
		return nil
	}
	e.Active = false
	e.Unsent = nil
	return s.saveLocked()
}

func (s *Store) Apply(rec Record, myID string) (Outcome, error) {
	if err := rec.Verify(); err != nil {
		return Ignored, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	existing, exists := s.entries[rec.ID]
	if exists {
		if existing.Record.Creator != rec.Creator || existing.Record.CreatorPub != rec.CreatorPub {
			return Ignored, ErrCreatorMismatch
		}
		if rec.Version <= existing.Record.Version {
			return Ignored, nil
		}
	}

	member := rec.HasMember(myID) && !rec.Disbanded
	switch {
	case !member && !exists:
		return Ignored, nil
	case !member:
		existing.Record = rec.Clone()
		existing.Active = false
		existing.Unsent = nil
		return Deactivated, s.saveLocked()
	case !exists:
		s.entries[rec.ID] = &Entry{Record: rec.Clone(), Active: true}
		return Created, s.saveLocked()
	default:
		wasActive := existing.Active
		existing.Record = rec.Clone()
		existing.Active = true
		if err := s.saveLocked(); err != nil {
			return Ignored, err
		}
		if !wasActive {
			return Created, nil
		}
		return Updated, nil
	}
}
