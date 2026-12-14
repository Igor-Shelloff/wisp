//go:build !windows

package secure

import "errors"

type platformProtector struct{}

func (platformProtector) Enabled() bool { return false }

func (platformProtector) Protect(data []byte) ([]byte, error) {
	return nil, errors.New("encryption is not available on this platform")
}

func (platformProtector) Unprotect(data []byte) ([]byte, error) {
	return nil, errors.New("encryption is not available on this platform")
}
