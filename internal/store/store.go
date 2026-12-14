package store

import (
	"database/sql"
	"errors"
	"path/filepath"

	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type Reaction struct {
	Emoji   string `json:"emoji"`
	Version uint64 `json:"version"`
}

type Message struct {
	Reactions       map[string]Reaction `json:"reactions,omitempty"`
	ReactionQueue   map[string]string   `json:"reaction_queue,omitempty"`
	ReactionNetwork string              `json:"reaction_network,omitempty"`
	RequireAck      bool                `json:"require_ack,omitempty"`
	AckState        string              `json:"ack_state,omitempty"`
	Acknowledged    []string            `json:"acknowledged,omitempty"`
	FileSHA256      string              `json:"file_sha256,omitempty"`
	Network         string              `json:"network,omitempty"`
	RecipientKeys   map[string]string   `json:"recipient_keys,omitempty"`
	Delivery        string              `json:"delivery,omitempty"`
	SnapshotSize    *int64              `json:"snapshot_size,omitempty"`
	ID              string              `json:"id"`
	PeerID          string              `json:"peer_id"`
	FromMe          bool                `json:"from_me"`
	Text            string              `json:"text,omitempty"`
	FileName        string              `json:"file_name,omitempty"`
	FilePath        string              `json:"file_path,omitempty"`
	IsFile          bool                `json:"is_file,omitempty"`
	Timestamp       time.Time           `json:"ts"`
	Pending         bool                `json:"pending"`
	Read            bool                `json:"read"`
	ReplyToID       string              `json:"reply_to_id,omitempty"`
	ReplyToText     string              `json:"reply_to_text,omitempty"`

	Author      string   `json:"author,omitempty"`
	AuthorName  string   `json:"author_name,omitempty"`
	Undelivered []string `json:"undelivered,omitempty"`
}

type Conversation struct {
	PeerID   string    `json:"peer_id"`
	LastText string    `json:"last_text"`
	LastTS   time.Time `json:"last_ts"`
	Unread   int       `json:"unread"`
}

type Store struct {
	mu       sync.Mutex
	path     string
	tombPath string
	db       *sql.DB
	closed   bool
}

type Tombstone struct {
	ID string `json:"id"`
	By string `json:"by,omitempty"`
	At int64  `json:"at"`
}

const (
	tombstoneTTL  = 35 * 24 * time.Hour
	maxTombstones = 20000
)

func New(path string) *Store {
	return &Store{path: path, tombPath: filepath.Join(filepath.Dir(path), "tombstones.json")}
}

func (s *Store) HasMessage(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.openLocked() != nil {
		return false
	}
	var exists bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM messages WHERE id=?)", digest(id)).Scan(&exists)
	return err == nil && exists
}

func (s *Store) Add(m Message) error {
	added, err := s.AddIfNew(m)
	if !added && err == nil {
		return errors.New("duplicate message ID")
	}
	return err
}
func (s *Store) AddIfNew(m Message) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.openLocked(); err != nil {
		return false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	result, err := writeMessage(tx, m, " ON CONFLICT(id) DO NOTHING")
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return count == 1, nil
}

func (s *Store) messageLocked(id string) (Message, error) {
	var m Message
	if err := s.openLocked(); err != nil {
		return m, err
	}
	var data []byte
	if err := s.db.QueryRow("SELECT body FROM messages WHERE id=?", digest(id)).Scan(&data); err != nil {
		return m, err
	}
	err := decodeRow(data, &m)
	return m, err
}
func (s *Store) GetMessage(id string) (Message, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.messageLocked(id)
	return m, err == nil
}

func (s *Store) update(id string, change func(*Message)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.messageLocked(id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	change(&m)
	return s.commitLocked([]Message{m}, nil, nil)
}

func (s *Store) QueueReaction(id, author, emoji, network string, keys map[string]string) error {
	return s.update(id, func(m *Message) {
		if m.Reactions == nil {
			m.Reactions = make(map[string]Reaction)
		}
		m.Reactions[author] = Reaction{Emoji: emoji, Version: m.Reactions[author].Version + 1}
		m.ReactionNetwork, m.ReactionQueue = network, keys
	})
}

func (s *Store) AcceptReaction(id, author string, next Reaction) error {
	return s.update(id, func(m *Message) {
		if next.Version <= m.Reactions[author].Version {
			return
		}
		if m.Reactions == nil {
			m.Reactions = make(map[string]Reaction)
		}
		m.Reactions[author] = next
	})
}

func (s *Store) FinishReaction(id, author string, version uint64, remaining map[string]string) error {
	return s.update(id, func(m *Message) {
		if m.Reactions[author].Version == version {
			m.ReactionQueue = remaining
		}
	})
}

func (s *Store) MarkDelivered(id, stage string) error {
	return s.update(id, func(m *Message) {
		m.Pending = false
		if m.Delivery != "device" {
			m.Delivery = stage
		}
	})
}
func (s *Store) SetAckState(id, state string) error {
	return s.update(id, func(m *Message) {
		if m.AckState != "sent" {
			m.AckState = state
		}
	})
}
func (s *Store) AddAcknowledgement(id, from string) error {
	return s.update(id, func(m *Message) {
		if !slices.Contains(m.Acknowledged, from) {
			m.Acknowledged = append(m.Acknowledged, from)
		}
	})
}
func (s *Store) UpdateMessage(id string, pending, read bool) error {
	return s.update(id, func(m *Message) { m.Pending = pending; m.Read = m.Read || read })
}
func (s *Store) SetUndelivered(id string, ids []string) error {
	return s.update(id, func(m *Message) { m.Undelivered = ids; m.Pending = len(ids) > 0 })
}

func (s *Store) selectLocked(query string, args ...any) ([]Message, error) {
	if err := s.openLocked(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query("SELECT body FROM messages "+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var m Message
		if err := decodeRow(raw, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (s *Store) MarkMessagesRead(peer string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms, err := s.selectLocked("WHERE peer=? AND unread ORDER BY seq", digest(peer))
	if err != nil || len(ms) == 0 {
		return nil, err
	}
	ids := make([]string, len(ms))
	for i := range ms {
		ids[i] = ms[i].ID
		ms[i].Read = true
	}
	return ids, s.commitLocked(ms, nil, nil)
}
func (s *Store) MarkRead(peer string) { _, _ = s.MarkMessagesRead(peer) }
func (s *Store) GetPending() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms, _ := s.selectLocked("WHERE pending ORDER BY seq")
	return ms
}
func (s *Store) Messages(peer string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms, _ := s.selectLocked("WHERE peer=? ORDER BY seq", digest(peer))
	return ms
}

func (s *Store) Page(peer, before string, limit int) ([]Message, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit < 1 {
		return nil, false, nil
	}
	var ms []Message
	var err error
	if before == "" {
		ms, err = s.selectLocked("WHERE peer=? ORDER BY seq DESC LIMIT ?", digest(peer), limit+1)
	} else {
		ms, err = s.selectLocked("WHERE peer=? AND seq<(SELECT seq FROM messages WHERE peer=? AND id=?) ORDER BY seq DESC LIMIT ?", digest(peer), digest(peer), digest(before), limit+1)
	}
	if err != nil {
		return nil, false, err
	}
	more := len(ms) > limit
	if more {
		ms = ms[:limit]
	}
	slices.Reverse(ms)
	return ms, more, nil
}
func (s *Store) ReceivedFilePaths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms, _ := s.selectLocked("WHERE infile ORDER BY seq")
	var paths []string
	for _, m := range ms {
		if m.FilePath != "" {
			paths = append(paths, m.FilePath)
		}
	}
	return paths
}
func (s *Store) Search(query string, limit int) []Message {
	return s.SearchFiltered(Filter{Query: query}, limit)
}

type Filter struct {
	Query  string
	Files  bool
	Author string
	Since  int64
	Until  int64
}

func (s *Store) SearchFiltered(filter Filter, limit int) []Message {
	query := filter.Query
	query = strings.ToLower(strings.TrimSpace(query))
	if limit <= 0 || query == "" && !filter.Files && filter.Author == "" && filter.Since == 0 && filter.Until == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.openLocked() != nil {
		return nil
	}
	statement := "SELECT body FROM messages WHERE 1=1"
	var args []any
	if filter.Since > 0 {
		statement += " AND stamp>=?"
		args = append(args, time.Unix(filter.Since, 0).UnixNano())
	}
	if filter.Until > 0 {
		statement += " AND stamp<?"
		args = append(args, time.Unix(filter.Until, 0).UnixNano())
	}
	rows, err := s.db.Query(statement+" ORDER BY seq DESC", args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Message
	for len(out) < limit && rows.Next() {
		var raw []byte
		var m Message
		if rows.Scan(&raw) != nil || decodeRow(raw, &m) != nil {
			return nil
		}
		if filter.Files && !m.IsFile {
			continue
		}
		if filter.Author != "" {
			author := m.Author
			if m.FromMe {
				author = "me"
			} else if author == "" {
				author = m.PeerID
			}
			if author != filter.Author {
				continue
			}
		}
		hay := m.Text
		if m.IsFile {
			hay = m.FileName
		}
		if strings.Contains(strings.ToLower(hay), query) {
			out = append(out, m)
		}
	}
	return out
}

func (s *Store) FirstUnread(peer string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.selectLocked("WHERE peer=? AND unread ORDER BY seq LIMIT 1", digest(peer))
	if err != nil || len(items) == 0 {
		return ""
	}
	return items[0].ID
}
func (s *Store) AddTombstones(list []Tombstone) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commitLocked(nil, nil, list)
}
func (s *Store) Tombstone(id string) (Tombstone, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var t Tombstone
	if s.openLocked() != nil {
		return t, false
	}
	var raw []byte
	err := s.db.QueryRow("SELECT body FROM tombs WHERE id=? AND at>=?", digest(id), time.Now().Add(-tombstoneTTL).Unix()).Scan(&raw)
	if err != nil {
		return t, false
	}
	err = decodeRow(raw, &t)
	return t, err == nil
}
func (s *Store) removeLocked(ms []Message, by string) error {
	ids := make([]string, len(ms))
	tombs := make([]Tombstone, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
		tombs[i] = Tombstone{ID: m.ID, By: by}
	}
	return s.commitLocked(nil, ids, tombs)
}
func (s *Store) DeleteMessages(ids []string, by string) ([]Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var removed []Message
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		m, err := s.messageLocked(id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		removed = append(removed, m)
	}
	if err := s.removeLocked(removed, by); err != nil {
		return nil, err
	}
	return removed, nil
}
func (s *Store) DeleteConversation(peer string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms, err := s.selectLocked("WHERE peer=?", digest(peer))
	if err != nil {
		return err
	}
	return s.removeLocked(ms, "")
}
func (s *Store) ScrubReplies(peer string, deleted map[string]bool, marker string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var changes []Message
	for id := range deleted {
		ms, err := s.selectLocked("WHERE peer=? AND reply=?", digest(peer), digest(id))
		if err != nil {
			return nil
		}
		for _, m := range ms {
			if m.ReplyToText != marker {
				m.ReplyToText = marker
				changes = append(changes, m)
			}
		}
	}
	if len(changes) > 0 && s.commitLocked(changes, nil, nil) != nil {
		return nil
	}
	return changes
}
func (s *Store) Conversations() []Conversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.openLocked() != nil {
		return nil
	}
	rows, err := s.db.Query(`SELECT (SELECT body FROM messages m WHERE m.peer=c.peer ORDER BY stamp DESC,seq DESC LIMIT 1), (SELECT COUNT(*) FROM messages m WHERE m.peer=c.peer AND unread) FROM (SELECT DISTINCT peer FROM messages) c`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Conversation
	for rows.Next() {
		var raw []byte
		var m Message
		var unread int
		if rows.Scan(&raw, &unread) != nil || decodeRow(raw, &m) != nil {
			return nil
		}
		text := m.Text
		if m.IsFile {
			text = "[Файл] " + m.FileName
		}
		out = append(out, Conversation{m.PeerID, text, m.Timestamp, unread})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastTS.After(out[j].LastTS) })
	return out
}
