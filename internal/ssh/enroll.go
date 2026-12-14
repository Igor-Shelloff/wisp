package ssh

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

//go:embed enroll.py
var enrollmentScript string

func (d *Deployer) SetEnrolledDevice(id, key, server, box, admin string, expires int64, revoke bool) (string, error) {
	op := "approve"
	if revoke {
		op = "revoke"
	} else if expires <= time.Now().Unix() {
		op = "recover"
	}
	raw, err := json.Marshal(map[string]any{"op": op, "id": id, "key": key, "server": server, "expires": expires, "mailbox": box, "admin": admin})
	if err != nil {
		return "", err
	}
	out, err := d.runEnrollment(raw)
	if err != nil {
		return "", fmt.Errorf("device registration: %w: %s", err, strings.TrimSpace(out))
	}
	out = strings.TrimSpace(out)
	if revoke && out == "revoked" {
		return "", nil
	}
	if !revoke && net.ParseIP(out).To4() != nil {
		return out, nil
	}
	return "", fmt.Errorf("unexpected device registration result")
}

func (d *Deployer) runEnrollment(raw []byte) (string, error) {
	if d.client == nil {
		return "", errors.New("SSH client not connected")
	}
	command := "sudo -n python3 - " + base64.StdEncoding.EncodeToString(raw)
	return d.retryConnection(context.Background(), func() (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd, err := d.client.CommandContext(ctx, command)
		if err != nil {
			return "", err
		}
		defer cmd.Close()
		var stderr strings.Builder
		cmd.Stderr = &stderr
		cmd.Stdin = strings.NewReader(enrollmentScript)
		out, err := cmd.Output()
		var exit *ssh.ExitError
		if errors.As(err, &exit) {
			return stderr.String(), err
		}
		return string(out), err
	})
}
