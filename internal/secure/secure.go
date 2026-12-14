package secure

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const magic = "WISPENC1"

var ErrCannotDecrypt = errors.New("cannot decrypt data: it is protected for another Windows user or is damaged")

type Protector interface {
	Enabled() bool
	Protect(data []byte) ([]byte, error)
	Unprotect(data []byte) ([]byte, error)
}

var impl Protector = platformProtector{}

func SetProtector(p Protector) (restore func()) {
	old := impl
	impl = p
	return func() { impl = old }
}

func Enabled() bool { return impl.Enabled() }

func Encode(data []byte) ([]byte, error) {
	if !impl.Enabled() || len(data) == 0 {
		return data, nil
	}
	blob, err := impl.Protect(data)
	if err != nil {
		return nil, fmt.Errorf("protect: %w", err)
	}
	return append([]byte(magic), blob...), nil
}

func Decode(raw []byte) (data []byte, wasPlain bool, err error) {
	if !bytes.HasPrefix(raw, []byte(magic)) {
		return raw, true, nil
	}
	data, uerr := impl.Unprotect(raw[len(magic):])
	if uerr != nil {
		return nil, false, fmt.Errorf("%w (%v)", ErrCannotDecrypt, uerr)
	}
	return data, false, nil
}

func WriteFile(path string, data []byte, perm os.FileMode) error {
	enc, err := Encode(data)
	if err != nil {
		return err
	}
	return writeAtomic(path, enc, perm)
}

func ReadFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	data, wasPlain, err := Decode(raw)
	if err != nil {
		return nil, err
	}
	if wasPlain && impl.Enabled() && len(data) > 0 {
		_ = migrate(path, data)
	}
	return data, nil
}

func migrate(path string, data []byte) error {
	enc, err := Encode(data)
	if err != nil {
		return err
	}
	back, _, err := Decode(enc)
	if err != nil || !bytes.Equal(back, data) {
		return errors.New("encrypted copy does not match the original")
	}
	return writeAtomic(path, enc, 0o600)
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".wisp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(perm); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp, path)
}
