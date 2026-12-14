package secure

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type fakeProtector struct{ key byte }

func (f fakeProtector) Enabled() bool { return true }
func (f fakeProtector) xor(d []byte) []byte {
	out := make([]byte, len(d))
	for i, b := range d {
		out[i] = b ^ f.key
	}
	return out
}
func (f fakeProtector) Protect(d []byte) ([]byte, error) {
	return append([]byte("OK"), f.xor(d)...), nil
}
func (f fakeProtector) Unprotect(d []byte) ([]byte, error) {
	if !bytes.HasPrefix(d, []byte("OK")) {
		return nil, errors.New("wrong user")
	}
	return f.xor(d[2:]), nil
}

type offProtector struct{ fakeProtector }

func (offProtector) Enabled() bool { return false }

type rejectProtector struct{}

func (rejectProtector) Enabled() bool                      { return true }
func (rejectProtector) Protect(d []byte) ([]byte, error)   { return d, nil }
func (rejectProtector) Unprotect(d []byte) ([]byte, error) { return nil, errors.New("wrong user") }

func TestRoundTripAndFileIsNotPlain(t *testing.T) {
	defer SetProtector(fakeProtector{key: 7})()
	path := filepath.Join(t.TempDir(), "data.json")
	secret := []byte(`{"private":"очень секретно"}`)

	if err := WriteFile(path, secret, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("секретно")) || !bytes.HasPrefix(raw, []byte(magic)) {
		t.Fatal("на диске должен лежать шифртекст с меткой, а не открытый текст")
	}
	got, err := ReadFile(path)
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("read: %q %v", got, err)
	}
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Fatal("временный файл не должен оставаться")
	}
}

func TestPlainFileIsMigratedOnRead(t *testing.T) {
	defer SetProtector(fakeProtector{key: 3})()
	path := filepath.Join(t.TempDir(), "old.json")
	old := []byte(`{"messages":["привет"]}`)
	os.WriteFile(path, old, 0o600)

	got, err := ReadFile(path)
	if err != nil || !bytes.Equal(got, old) {
		t.Fatalf("старый файл должен читаться как раньше: %q %v", got, err)
	}
	raw, _ := os.ReadFile(path)
	if !bytes.HasPrefix(raw, []byte(magic)) || bytes.Contains(raw, []byte("привет")) {
		t.Fatal("после чтения файл должен быть переписан в зашифрованном виде")
	}
	again, err := ReadFile(path)
	if err != nil || !bytes.Equal(again, old) {
		t.Fatalf("после миграции данные должны читаться так же: %q %v", again, err)
	}
}

func TestOtherUserCannotDecrypt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	restore := SetProtector(fakeProtector{key: 9})
	WriteFile(path, []byte(`{"a":1}`), 0o600)
	restore()

	defer SetProtector(rejectProtector{})()
	if _, err := ReadFile(path); !errors.Is(err, ErrCannotDecrypt) {
		t.Fatalf("ожидали ErrCannotDecrypt, получили %v", err)
	}
}

func TestDisabledPlatformKeepsPlainFiles(t *testing.T) {
	defer SetProtector(offProtector{})()
	path := filepath.Join(t.TempDir(), "data.json")
	if err := WriteFile(path, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != `{"a":1}` {
		t.Fatalf("без шифрования файл должен остаться обычным, получили %q", raw)
	}
}

func TestEmptyDataIsNotEncrypted(t *testing.T) {
	defer SetProtector(fakeProtector{key: 1})()
	enc, err := Encode(nil)
	if err != nil || len(enc) != 0 {
		t.Fatalf("пустые данные шифровать не нужно: %q %v", enc, err)
	}
}
