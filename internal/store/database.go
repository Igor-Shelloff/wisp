package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
	"wisp/internal/secure"
)

func (s *Store) databasePath() string {
	return strings.TrimSuffix(s.path, filepath.Ext(s.path)) + ".sqlite"
}

func encoded(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return secure.Encode(data)
}

func decodeRow(blob []byte, v any) error {
	data, _, err := secure.Decode(blob)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func digest(raw string) []byte { sum := sha256.Sum256([]byte(raw)); return sum[:] }

const insertMessage = `INSERT INTO messages(id,peer,stamp,unread,pending,infile,reply,body) VALUES(?,?,?,?,?,?,?,?)`
const updateMessage = ` ON CONFLICT(id) DO UPDATE SET peer=excluded.peer,stamp=excluded.stamp,unread=excluded.unread,pending=excluded.pending,infile=excluded.infile,reply=excluded.reply,body=excluded.body`

func writeMessage(tx *sql.Tx, m Message, onConflict string) (sql.Result, error) {
	body, err := encoded(m)
	if err != nil {
		return nil, err
	}
	var reply []byte
	if m.ReplyToID != "" {
		reply = digest(m.ReplyToID)
	}
	return tx.Exec(insertMessage+onConflict, digest(m.ID), digest(m.PeerID), m.Timestamp.UnixNano(), !m.FromMe && !m.Read, m.FromMe && m.Pending || m.AckState == "queued" || len(m.ReactionQueue) > 0, m.IsFile && !m.FromMe, reply, body)
}
func writeRows(tx *sql.Tx, messages []Message, deleted []string, tombs []Tombstone) error {
	for _, m := range messages {
		if _, err := writeMessage(tx, m, updateMessage); err != nil {
			return err
		}
	}
	for _, id := range deleted {
		if _, err := tx.Exec("DELETE FROM messages WHERE id=?", digest(id)); err != nil {
			return err
		}
	}
	for _, t := range tombs {
		if t.ID == "" {
			continue
		}
		if t.At == 0 {
			t.At = time.Now().Unix()
		}
		data, err := encoded(t)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT OR REPLACE INTO tombs(id,at,body) VALUES(?,?,?)", digest(t.ID), t.At, data); err != nil {
			return err
		}
	}
	if len(tombs) > 0 {
		_, err := tx.Exec("DELETE FROM tombs WHERE at<? OR rowid IN (SELECT rowid FROM tombs ORDER BY at DESC,rowid DESC LIMIT -1 OFFSET ?)", time.Now().Add(-tombstoneTTL).Unix(), maxTombstones)
		return err
	}
	return nil
}

func (s *Store) commitLocked(updates []Message, deleted []string, tombs []Tombstone) error {
	if err := s.openLocked(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = writeRows(tx, updates, deleted, tombs); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Load() error { s.mu.Lock(); defer s.mu.Unlock(); return s.openLocked() }
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Store) openLocked() error {
	if s.closed {
		return errors.New("history is closed")
	}
	if s.db != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.databasePath(), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", s.databasePath())
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(0)
	if err = s.readDatabase(db); err != nil {
		db.Close()
		return err
	}
	s.db = db
	return nil
}

func (s *Store) readDatabase(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS metadata (version INTEGER PRIMARY KEY, check_value BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS messages (
 seq INTEGER PRIMARY KEY, id BLOB UNIQUE NOT NULL, peer BLOB NOT NULL, stamp INTEGER NOT NULL,
 unread BOOLEAN NOT NULL, pending BOOLEAN NOT NULL, infile BOOLEAN NOT NULL, reply BLOB, body BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS attachment_chunks (id BLOB NOT NULL,part INTEGER NOT NULL,body BLOB NOT NULL,PRIMARY KEY(id,part)) WITHOUT ROWID;
CREATE TRIGGER IF NOT EXISTS delete_attachment AFTER DELETE ON messages BEGIN DELETE FROM attachment_chunks WHERE id=OLD.id; END;
CREATE INDEX IF NOT EXISTS chat_page ON messages(peer,seq);
CREATE INDEX IF NOT EXISTS latest ON messages(peer,stamp DESC,seq DESC);
CREATE INDEX IF NOT EXISTS outbox ON messages(seq) WHERE pending;
CREATE INDEX IF NOT EXISTS unread_chat ON messages(peer) WHERE unread;
CREATE INDEX IF NOT EXISTS replies ON messages(peer,reply) WHERE reply IS NOT NULL;
CREATE TABLE IF NOT EXISTS chat_settings(peer BLOB PRIMARY KEY, body BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS tombs(id BLOB PRIMARY KEY,at INTEGER NOT NULL,body BLOB NOT NULL)`)
	if err != nil {
		return err
	}
	var check []byte
	err = tx.QueryRow("SELECT check_value FROM metadata WHERE version=1").Scan(&check)
	if errors.Is(err, sql.ErrNoRows) {
		var messages []Message
		var tombs []Tombstone
		if err := s.legacy(s.path, &messages); err != nil {
			return err
		}
		if err := s.legacy(s.tombPath, &tombs); err != nil {
			return err
		}
		if err := writeRows(tx, messages, nil, tombs); err != nil {
			return err
		}
		check, err = encoded("Wisp")
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO metadata VALUES(1,?)", check); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	var marker string
	if err := decodeRow(check, &marker); err != nil {
		return err
	}
	if marker != "Wisp" {
		return errors.New("invalid history")
	}
	return tx.Commit()
}

func (s *Store) legacy(path string, out any) error {
	data, err := secure.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, out); err != nil {
		backup := fmt.Sprintf("%s.corrupt-%d", path, time.Now().UnixNano())
		if copyErr := secure.WriteFile(backup, data, 0600); copyErr != nil {
			return errors.Join(err, copyErr)
		}
		return fmt.Errorf("invalid history in %s: %w", path, err)
	}
	return nil
}
