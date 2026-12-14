package ssh

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"wisp/internal/wgconfig"
)

type testDeviceManager struct {
	config      string
	key         string
	active      bool
	persistent  bool
	removeCalls int
}

func (m *testDeviceManager) CheckNetwork(expected string) error {
	if expected != "server" {
		return errors.New("wrong server")
	}
	return nil
}
func (m *testDeviceManager) rawRun(cmd string, _ time.Duration) (string, error) {
	switch {
	case strings.HasPrefix(cmd, "if sudo test -f "):
		if m.config != "" {
			return "present", nil
		}
		return "absent", nil
	case strings.HasPrefix(cmd, "sudo cat "):
		return m.config, nil
	case cmd == "sudo awg show awg0 peers":
		if m.active {
			return m.key, nil
		}
		return "", nil
	case strings.HasPrefix(cmd, "sudo grep -F -c "):
		if m.persistent {
			return "1", nil
		}
		return "0", nil
	}
	return "", errors.New("unexpected read")
}
func (m *testDeviceManager) run(_ context.Context, cmd string, _ time.Duration) (string, error) {
	if cmd != "sudo env AWG_YES=1 bash /root/awg/manage_amneziawg.sh remove employee < /dev/null" {
		return "", errors.New("unexpected command")
	}
	m.removeCalls++
	m.active = false
	m.config = ""
	return "", nil
}
func TestRemovalVerifiesIdentityAndSurvivesRetry(t *testing.T) {
	private := base64.StdEncoding.EncodeToString(make([]byte, 32))
	cfg := &wgconfig.ClientConfig{PrivateKey: private}
	key, err := cfg.DevicePublicKey()
	if err != nil {
		t.Fatal(err)
	}
	manager := &testDeviceManager{config: "[Interface]\nPrivateKey=" + private + "\nAddress=10.10.0.2/24\n[Peer]\nPublicKey=server\nEndpoint=localhost:1234", key: key, active: true}
	var pinned string
	pin := func(key string) error { pinned = key; return nil }
	call := func(ip, expected, server, own string) error {
		return removeDevice(context.Background(), manager, "employee", ip, expected, server, own, pin)
	}
	for _, args := range [][]string{{"10.10.0.9", key, "server", "admin"}, {"10.10.0.2", "different", "server", "admin"}, {"10.10.0.2", key, "wrong", "admin"}, {"10.10.0.2", key, "server", key}} {
		if call(args[0], args[1], args[2], args[3]) == nil || manager.removeCalls != 0 {
			t.Fatal("removed unverified device")
		}
	}
	manager.persistent = true
	if call("10.10.0.2", "", "server", "admin") == nil || pinned != key {
		t.Fatal("must retain key and report persistent peer")
	}
	manager.persistent = false
	if err := call("10.10.0.2", pinned, "server", "admin"); err != nil || manager.removeCalls != 1 {
		t.Fatalf("retry %d: %v", manager.removeCalls, err)
	}
	manager.active = true
	if call("10.10.0.2", pinned, "server", "admin") == nil {
		t.Fatal("active peer counted as revoked")
	}
}
