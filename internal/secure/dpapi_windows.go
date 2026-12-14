//go:build windows

package secure

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var entropy = []byte("wisp-at-rest-v1")

const cryptProtectUIForbidden = 0x1

type platformProtector struct{}

func (platformProtector) Enabled() bool { return true }

func (platformProtector) Protect(data []byte) ([]byte, error) { return dpapi(data, true) }

func (platformProtector) Unprotect(data []byte) ([]byte, error) { return dpapi(data, false) }

func dpapi(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty data")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	ent := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, &ent, 0, nil, cryptProtectUIForbidden, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, &ent, 0, nil, cryptProtectUIForbidden, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
