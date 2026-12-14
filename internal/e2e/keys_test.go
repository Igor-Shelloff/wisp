package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"wisp/internal/secure"
)

type testProtector struct{ reject bool }

func (testProtector) Enabled() bool { return true }
func (p testProtector) Protect(d []byte) ([]byte, error) {
	out := make([]byte, len(d))
	for i, b := range d {
		out[i] = b ^ 0x5A
	}
	return out, nil
}
func (p testProtector) Unprotect(d []byte) ([]byte, error) {
	if p.reject {
		return nil, errors.New("wrong user")
	}
	return p.Protect(d)
}

func TestKeysAreEncryptedOnDisk(t *testing.T) {
	defer secure.SetProtector(testProtector{})()
	path := filepath.Join(t.TempDir(), "e2e_keys.json")

	kp, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("sign_private")) {
		t.Fatal("приватный ключ не должен лежать на диске открытым текстом")
	}
	again, err := LoadOrCreate(path)
	if err != nil || !bytes.Equal(again.SignPublic, kp.SignPublic) {
		t.Fatalf("ключи должны читаться теми же: %v", err)
	}
}

func TestOldPlainKeysAreKeptAndEncrypted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "e2e_keys.json")
	kp, _ := Generate()
	data, _ := json.Marshal(kp)
	os.WriteFile(path, data, 0o600)

	defer secure.SetProtector(testProtector{})()
	got, err := LoadOrCreate(path)
	if err != nil || !bytes.Equal(got.SignPublic, kp.SignPublic) {
		t.Fatalf("старые ключи должны сохраниться: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("sign_private")) {
		t.Fatal("после чтения файл должен быть зашифрован")
	}
}

func TestUnreadableKeysAreNeverOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "e2e_keys.json")
	restore := secure.SetProtector(testProtector{})
	LoadOrCreate(path)
	restore()
	before, _ := os.ReadFile(path)

	defer secure.SetProtector(testProtector{reject: true})()
	if _, err := LoadOrCreate(path); !errors.Is(err, secure.ErrCannotDecrypt) {
		t.Fatalf("ожидали ErrCannotDecrypt, получили %v", err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("нечитаемый файл с ключами нельзя перезаписывать: это стёрло бы личность")
	}
}
