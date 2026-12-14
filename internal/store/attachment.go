package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"wisp/internal/secure"
)

const chunkSize = 512 * 1024

func (s *Store) QueueFile(m Message, limit int64) error {
	f, err := os.Open(m.FilePath)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	if !info.Mode().IsRegular() || size > limit {
		return errors.New("invalid or oversized attachment")
	}
	m.FilePath = ""
	added, err := s.AddAttachment(m, f, size)
	if err == nil && !added {
		return errors.New("duplicate message ID")
	}
	return err
}

func (s *Store) AddAttachment(m Message, src io.Reader, size int64) (bool, error) {
	if size < 0 {
		return false, errors.New("invalid attachment size")
	}
	m.SnapshotSize = &size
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
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	buf := make([]byte, chunkSize)
	hash := sha256.New()
	id := digest(m.ID)
	for part, left := 0, size; left > 0; part++ {
		chunk := buf[:min(int64(len(buf)), left)]
		if _, err := io.ReadFull(src, chunk); err != nil {
			return false, err
		}
		hash.Write(chunk)
		data, err := secure.Encode(chunk)
		if err != nil {
			return false, err
		}
		if _, err := tx.Exec("INSERT INTO attachment_chunks VALUES(?,?,?)", id, part, data); err != nil {
			return false, err
		}
		left -= int64(len(chunk))
	}
	if n, err := src.Read(buf[:1]); n != 0 || err != io.EOF {
		return false, errors.New("attachment changed while being queued")
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	if m.FileSHA256 != "" && m.FileSHA256 != sum {
		return false, errors.New("attachment checksum mismatch")
	}
	m.FileSHA256 = sum
	if _, err := writeMessage(tx, m, updateMessage); err != nil {
		return false, err
	}
	err = tx.Commit()
	return err == nil, err
}

func (s *Store) OpenAttachment(m Message) (io.ReadCloser, int64, error) {
	if m.SnapshotSize == nil {
		f, err := os.Open(m.FilePath)
		if err != nil {
			return nil, 0, err
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, 0, err
		}
		return f, info.Size(), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.openLocked(); err != nil {
		return nil, 0, err
	}
	return io.NopCloser(&chunkReader{db: s.db, id: digest(m.ID), left: *m.SnapshotSize}), *m.SnapshotSize, nil
}

type chunkReader struct {
	db      *sql.DB
	id      []byte
	part    int
	left    int64
	current bytes.Reader
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.current.Len() == 0 {
		if r.left == 0 {
			return 0, io.EOF
		}
		var data []byte
		if err := r.db.QueryRow("SELECT body FROM attachment_chunks WHERE id=? AND part=?", r.id, r.part).Scan(&data); err != nil {
			return 0, fmt.Errorf("read attachment chunk: %w", err)
		}
		plain, _, err := secure.Decode(data)
		if err != nil {
			return 0, err
		}
		if int64(len(plain)) != min(int64(chunkSize), r.left) {
			return 0, io.ErrUnexpectedEOF
		}
		r.current.Reset(plain)
		r.part++
		r.left -= int64(len(plain))
	}
	return r.current.Read(p)
}
