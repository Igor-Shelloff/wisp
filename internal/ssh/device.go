package ssh

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"wisp/internal/wgconfig"
)

func (d *Deployer) ExistingClient(name string) (string, bool) {
	if !ValidClientName(name) {
		return "", false
	}
	config, err := d.rawRun("sudo cat "+clientDir+"/"+name+".conf", 15*time.Second)
	return config, err == nil
}

func (d *Deployer) CheckNetwork(expected string) error {
	key, err := d.rawRun("sudo awg show awg0 public-key", 15*time.Second)
	if err != nil {
		return err
	}
	if strings.TrimSpace(key) != expected || expected == "" {
		return errors.New("wrong VPN server")
	}
	return nil
}

func (d *Deployer) RemoveDevice(ctx context.Context, name, ip, expected, serverKey, ownKey string, pin func(string) error) error {
	return removeDevice(ctx, d, name, ip, expected, serverKey, ownKey, pin)
}

type deviceManager interface {
	CheckNetwork(string) error
	rawRun(string, time.Duration) (string, error)
	run(context.Context, string, time.Duration) (string, error)
}

func removeDevice(ctx context.Context, d deviceManager, name, ip, expected, serverKey, ownKey string, pin func(string) error) error {
	if !ValidClientName(name) {
		return errors.New("invalid device name")
	}
	if err := d.CheckNetwork(serverKey); err != nil {
		return err
	}
	path := clientDir + "/" + name + ".conf"
	present, err := d.rawRun("if sudo test -f "+path+"; then echo present; else echo absent; fi", 15*time.Second)
	if err != nil {
		return err
	}
	if strings.TrimSpace(present) == "present" {
		data, err := d.rawRun("sudo cat "+path, 15*time.Second)
		if err != nil {
			return err
		}
		cfg, err := wgconfig.Parse(data)
		if err != nil {
			return err
		}
		key, err := cfg.DevicePublicKey()
		if err != nil {
			return err
		}
		if cfg.ServerPublicKey != serverKey || ip != "" && cfg.ClientIP() != ip || expected != "" && key != expected || key == ownKey {
			return errors.New("device identity mismatch")
		}
		if err := pin(key); err != nil {
			return err
		}
		expected = key
		if _, err = d.run(ctx, fmt.Sprintf("sudo env AWG_YES=1 bash %s remove %s < /dev/null", manageScript, name), 2*time.Minute); err != nil {
			return err
		}
	}
	raw, err := base64.StdEncoding.DecodeString(expected)
	if err != nil || len(raw) != 32 || expected == ownKey {
		return errors.New("cannot establish device identity")
	}
	active, err := d.rawRun("sudo awg show awg0 peers", 15*time.Second)
	if err != nil {
		return err
	}
	for _, key := range strings.Fields(active) {
		if key == expected {
			return errors.New("device is still connected to the VPN")
		}
	}
	persist, err := d.rawRun("sudo grep -F -c -- '"+expected+"' /etc/amnezia/amneziawg/awg0.conf; result=$?; test $result -le 1", 15*time.Second)
	if err != nil || strings.TrimSpace(persist) != "0" {
		return errors.New("cannot confirm persistent device removal")
	}
	return nil
}
