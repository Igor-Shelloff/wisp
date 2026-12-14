package store

import (
	"database/sql"
	"errors"
)

type Preferences struct {
	Notifications string `json:"notifications"`
	Pin           string `json:"pin"`
}

func (s *Store) Preferences(peer string) (Preferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var p Preferences
	if err := s.openLocked(); err != nil {
		return p, err
	}
	var raw []byte
	err := s.db.QueryRow("SELECT body FROM chat_settings WHERE peer=?", digest(peer)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err = decodeRow(raw, &p); err != nil {
		return Preferences{}, err
	}
	if p.Pin != "" {
		m, err := s.messageLocked(p.Pin)
		if err != nil || m.PeerID != peer {
			p.Pin = ""
		}
	}
	return p, nil
}

func (s *Store) SavePreferences(peer string, p Preferences) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.openLocked(); err != nil {
		return err
	}
	if peer == "" || p.Notifications != "" && p.Notifications != "mute" && p.Notifications != "mentions" {
		return errors.New("invalid preference")
	}
	if p.Pin != "" {
		m, err := s.messageLocked(p.Pin)
		if err != nil || m.PeerID != peer {
			return errors.New("message unavailable")
		}
	}
	raw, err := encoded(p)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("INSERT INTO chat_settings(peer,body) VALUES(?,?) ON CONFLICT(peer) DO UPDATE SET body=excluded.body", digest(peer), raw)
	return err
}
