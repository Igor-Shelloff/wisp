package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
	"wisp/internal/mailbox"
	"wisp/internal/secure"
)

type localPrekey struct {
	Key       mailbox.Prekey
	Private   []byte
	Published bool
}
type prekeyRing struct {
	path string
	keys map[string]localPrekey
}

func readPrekeys(path string) (*prekeyRing, error) {
	r := &prekeyRing{path: path, keys: map[string]localPrekey{}}
	b, err := secure.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &r.keys); err != nil || r.keys == nil {
		return nil, errors.New("offline key store damaged")
	}
	return r, nil
}
func (r *prekeyRing) save() error {
	b, err := json.Marshal(r.keys)
	if err != nil {
		return err
	}
	return secure.WriteFile(r.path, b, 0600)
}
func keyRingPath() string { return filepath.Join(configDir(), "offline-keys.json") }

func (r *prekeyRing) replenish(ctx context.Context, c *mailbox.Client) error {
	n, err := c.Publish(ctx, nil)
	if err != nil {
		return err
	}
	now := time.Now()
	batch := []mailbox.Prekey{}
	dirty := false
	for id, k := range r.keys {
		if now.After(time.Unix(k.Key.Expires, 0).Add(35 * 24 * time.Hour)) {
			delete(r.keys, id)
			dirty = true
			continue
		}
		if !k.Published && k.Key.Valid(c.Priv.Public().(ed25519.PublicKey), now) && len(batch) < mailbox.PrekeyStock {
			batch = append(batch, k.Key)
		}
	}
	for len(r.keys) < 16384 && n+len(batch) < mailbox.PrekeyStock {
		k, priv, err := mailbox.NewPrekey(c.Priv, now)
		if err != nil {
			return err
		}
		r.keys[hex.EncodeToString(k.Key)] = localPrekey{k, priv, false}
		batch = append(batch, k)
		dirty = true
	}
	if dirty {
		if err := r.save(); err != nil {
			return err
		}
	}
	if len(batch) == 0 {
		return nil
	}
	if _, err := c.Publish(ctx, batch); err != nil {
		return err
	}
	for _, k := range batch {
		id := hex.EncodeToString(k.Key)
		v := r.keys[id]
		v.Published = true
		r.keys[id] = v
	}
	return r.save()
}
