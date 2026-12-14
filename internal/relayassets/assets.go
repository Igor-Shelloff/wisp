package relayassets

import (
	"embed"
	"errors"
	"fmt"
)

//go:embed all:bin
var files embed.FS

var ErrNotBuilt = errors.New("the mailbox relay is not built into this Wisp build: run scripts/build-relay.ps1 and rebuild Wisp")

const minRealSize = 64 * 1024

func Binary(arch string) ([]byte, error) {
	data, err := files.ReadFile("bin/wisp-relay-linux-" + arch + ".gz")
	if err != nil {
		if arch == "amd64" || arch == "arm64" {
			return nil, ErrNotBuilt
		}
		return nil, fmt.Errorf("unsupported server architecture %q", arch)
	}
	if len(data) < minRealSize {
		return nil, ErrNotBuilt
	}
	return data, nil
}
