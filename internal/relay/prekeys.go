package relay

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"wisp/internal/mailbox"
)

type publishedKey struct {
	Key   mailbox.Prekey
	Claim string
}

func (s *Server) prekeys(w http.ResponseWriter, r *http.Request, parts []string, registered bool) {
	recipient := parts[2]
	pub, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Wisp-Pub"))
	sender := mailbox.Addr(pub)
	if !mailbox.ValidAddr(recipient) || err != nil || len(pub) != 32 || !s.deviceAllowed(recipient, registered) || !s.deviceAllowed(sender, registered) {
		fail(w, 403, "device unavailable")
		return
	}
	if !s.authorized(w, r, sender) {
		return
	}
	publish := len(parts) == 3 && r.Method == http.MethodPut && sender == recipient
	claim := len(parts) == 4 && r.Method == http.MethodPost && mailbox.ValidID(parts[3])
	if !publish && !claim {
		fail(w, 400, "invalid prekey request")
		return
	}
	if !s.allow(r) {
		fail(w, 429, "too many requests")
		return
	}
	var batch []mailbox.Prekey
	if publish {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
		if err != nil || !mailbox.BodyMatches(r, data) || json.Unmarshal(data, &batch) != nil || len(batch) > mailbox.PrekeyStock {
			fail(w, 400, "invalid key batch")
			return
		}
		for _, k := range batch {
			if !k.Valid(pub, s.now()) {
				fail(w, 400, "invalid prekey")
				return
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.cfg.DataDir, "prekeys")
	path := filepath.Join(dir, recipient)
	pool := map[string]publishedKey{}
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &pool)
	}
	if pool == nil || err != nil && !errors.Is(err, os.ErrNotExist) {
		fail(w, 500, "prekey storage error")
		return
	}
	now := s.now()
	for id, k := range pool {
		if k.Key.Expires <= now.Unix() {
			delete(pool, id)
		}
	}
	var answer any
	if publish {
		for _, k := range batch {
			id := hex.EncodeToString(k.Key)
			if _, exists := pool[id]; !exists {
				pool[id] = publishedKey{Key: k}
			}
		}
		if len(pool) > 16384 {
			fail(w, 507, "key quota reached")
			return
		}
		count := 0
		for _, k := range pool {
			if k.Claim == "" && k.Key.Expires > now.Add(time.Minute).Unix() {
				count++
			}
		}
		if len(batch) == 0 {
			writeJSON(w, 200, count)
			return
		}
		answer = count
	} else {
		claimID := sender + "/" + parts[3]
		chosen := ""
		for id, k := range pool {
			if k.Claim == claimID {
				writeJSON(w, 200, k.Key)
				return
			}
			if k.Claim == "" && k.Key.Expires > now.Add(time.Minute).Unix() && (chosen == "" || id < chosen) {
				chosen = id
			}
		}
		if chosen == "" {
			fail(w, 409, "recipient has no available prekey")
			return
		}
		entry := pool[chosen]
		entry.Claim = claimID
		pool[chosen] = entry
		answer = entry.Key
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		fail(w, 500, "prekey storage error")
		return
	}
	f, err := os.CreateTemp(dir, ".pool-*")
	if err != nil {
		fail(w, 500, "prekey storage error")
		return
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(pool)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err == nil {
		err = s.syncBox(dir)
	}
	if err != nil {
		fail(w, 500, "prekey storage error")
		return
	}
	writeJSON(w, 200, answer)
}
