package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/scrypt"
	"golang.org/x/term"
	"wisp/internal/e2e"
	"wisp/internal/secure"
	"wisp/internal/trust"
	"wisp/internal/wgconfig"
)

const magic = "WISP-ADMIN-1\n"
const maxArchive = 32 << 20

var files = []string{"id.txt", "e2e_keys.json", "client.json", "invites.json", "known_peers.json", "issued_attestations.json", "channels.json", "groups.json"}

type profile map[string][]byte

func (p profile) validate() error {
	var cfg wgconfig.ClientConfig
	var keys e2e.KeyPair
	var registry []trust.InviteRecord
	id := strings.TrimSpace(string(p["id.txt"]))
	if id == "" || json.Unmarshal(p["client.json"], &cfg) != nil || json.Unmarshal(p["e2e_keys.json"], &keys) != nil ||
		cfg.AdminID != id || cfg.ServerPublicKey == "" || cfg.Endpoint == "" || cfg.AdminSignPub != base64.StdEncoding.EncodeToString(keys.SignPublic) ||
		!bytes.Equal(keys.PrivateKey().Public().(ed25519.PublicKey), keys.SignPublic) {
		return errors.New("profile is not a valid administrator identity")
	}
	if _, err := cfg.DevicePublicKey(); err != nil {
		return err
	}
	if raw, ok := p["invites.json"]; ok && json.Unmarshal(raw, &registry) != nil {
		return errors.New("damaged device registry")
	}
	for name, data := range p {
		if name != "id.txt" && !json.Valid(data) {
			return fmt.Errorf("invalid file: %s", name)
		}
	}
	return nil
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxArchive+1))
	if len(b) > maxArchive {
		return nil, errors.New("file exceeds recovery limit")
	}
	return b, err
}

func key(password, salt []byte) (cipher.AEAD, error) {
	derived, err := scrypt.Key(password, salt, 1<<17, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	defer clear(derived)
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func backup(dir, dst string, password []byte) error {
	p := profile{}
	for _, name := range files {
		data, err := readLimited(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if name != "id.txt" {
			data, _, err = secure.Decode(data)
			if err != nil {
				return err
			}
		}
		p[name] = data
	}
	if err := p.validate(); err != nil {
		return err
	}
	plain, err := json.Marshal(p)
	if err != nil {
		return err
	}
	defer clear(plain)
	if len(plain)+128 > maxArchive {
		return errors.New("archive too large")
	}
	salt := make([]byte, 16)
	if _, err = rand.Read(salt); err != nil {
		return err
	}
	g, err := key(password, salt)
	if err != nil {
		return err
	}
	header := append([]byte(magic), salt...)
	encrypted := append(header, g.Seal(nil, nil, plain, header)...)
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = out.Write(encrypted); err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}

func restore(dir, src string, password []byte) error {
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		return errors.New("destination Wisp profile already exists or is inaccessible")
	}
	data, err := readLimited(src)
	if err != nil {
		return err
	}
	n := len(magic) + 16
	if len(data) < n || !bytes.HasPrefix(data, []byte(magic)) {
		return errors.New("invalid archive")
	}
	g, err := key(password, data[len(magic):n])
	if err != nil {
		return err
	}
	plain, err := g.Open(nil, nil, data[n:], data[:n])
	if err != nil {
		return errors.New("incorrect password or damaged archive")
	}
	defer clear(plain)
	var p profile
	if err = json.Unmarshal(plain, &p); err != nil {
		return err
	}
	if err = p.validate(); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(filepath.Dir(dir), ".wisp-recovery-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	for _, name := range files {
		b, ok := p[name]
		if !ok {
			continue
		}
		dst := filepath.Join(temp, name)
		if name == "id.txt" {
			err = os.WriteFile(dst, b, 0600)
		} else {
			err = secure.WriteFile(dst, b, 0600)
		}
		if err != nil {
			return err
		}
	}
	return os.Rename(temp, dir)
}

func run() error {
	if !secure.Enabled() {
		return errors.New("requires Windows profile protection")
	}
	if len(os.Args) != 3 || (os.Args[1] != "backup" && os.Args[1] != "restore") {
		return errors.New("usage: wisp-recovery backup|restore FILE")
	}
	home, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "Wisp")
	fmt.Fprintln(os.Stderr, "Close Wisp first. This file carries the administrator identity. Keep it offline.")
	fmt.Fprint(os.Stderr, "Passphrase (at least 16 characters): ")
	pwd, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	defer clear(pwd)
	if utf8.RuneCount(pwd) < 16 {
		return errors.New("passphrase too short")
	}
	if os.Args[1] == "restore" {
		return restore(dir, os.Args[2], pwd)
	}
	fmt.Fprint(os.Stderr, "Repeat passphrase: ")
	confirm, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	defer clear(confirm)
	if !bytes.Equal(pwd, confirm) {
		return errors.New("passphrases differ")
	}
	return backup(dir, os.Args[2], pwd)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Done.")
}
