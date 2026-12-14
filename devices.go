package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
	"wisp/internal/audit"
	"wisp/internal/mailbox"
	"wisp/internal/ssh"
	"wisp/internal/trust"
)

type DeviceView struct {
	Employee string `json:"employee,omitempty"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	IP       string `json:"ip"`
	Legacy   bool   `json:"legacy"`
	Revoked  bool   `json:"revoked"`
	Created  int64  `json:"created"`
}

func deviceID(r trust.InviteRecord) string {
	if r.DeviceID != "" {
		return r.DeviceID
	}
	return "legacy/" + r.IP
}
func (a *App) ListDevices() []DeviceView {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []DeviceView{}
	if !a.isAdminLocked() || a.invites == nil {
		return out
	}
	for _, r := range a.invites.List() {
		if r.ServerKey != a.clientConf.ServerPublicKey {
			continue
		}
		out = append(out, DeviceView{r.Employee, deviceID(r), r.Name, r.IP, r.Peer == "", r.Revoked, r.Created})
	}
	return out
}
func (a *App) RevokeDevice(id, host, port, user, password string) error {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	return a.revokeDevice(id, host, port, user, password)
}

func (a *App) RevokeEmployee(employee, host, port, user, password string) error {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	if employee == "" {
		return errors.New("unknown employee")
	}
	var result error
	found := false
	for _, r := range a.ListDevices() {
		if r.Employee == employee {
			found = true
			if !r.Revoked {
				result = errors.Join(result, a.revokeDevice(r.ID, host, port, user, password))
			}
		}
	}
	if !found {
		return errors.New("unknown employee")
	}
	return result
}

func (a *App) ReapplyRevocations(host, port, user, password string) error {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	if !a.isAdmin() {
		return errors.New("only the administrator can do this")
	}
	var result error
	for _, r := range a.ListDevices() {
		if r.Revoked {
			if err := a.revokeDevice(r.ID, host, port, user, password); err != nil {
				result = errors.Join(result, fmt.Errorf("%s: %w", r.ID, err))
			}
		}
	}
	return result
}
func (a *App) revokeDevice(id, host, port, user, password string) error {
	a.mu.Lock()
	cfg := a.clientConf
	admin := a.isAdminLocked()
	a.mu.Unlock()
	if !admin || cfg == nil {
		return errors.New("only the administrator can do this")
	}
	ownKey, err := cfg.DevicePublicKey()
	if err != nil {
		return err
	}
	for _, r := range a.invites.List() {
		if deviceID(r) != id {
			continue
		}
		if r.ServerKey != cfg.ServerPublicKey {
			continue
		}
		if r.IP == cfg.ClientIP() {
			return errors.New("cannot revoke this administrator device")
		}
		name := r.DeviceID
		if name == "" {
			name = ssh.SafeClientName(r.Name)
		}
		d, err := ssh.NewDeployer(host, port, user, password, a.promptHostKey, a.log)
		if err != nil {
			return err
		}
		defer d.Close()
		if r.Peer != "" {
			if r.PublicKey == ownKey {
				return errors.New("cannot revoke administrator")
			}
			identity, err := base64.StdEncoding.DecodeString(r.Identity)
			if err != nil || len(identity) != 32 {
				return errors.New("invalid mailbox identity")
			}
			_, err = d.SetEnrolledDevice(r.DeviceID, r.PublicKey, cfg.ServerPublicKey, mailbox.Addr(identity), mailbox.Addr(a.e2eKeys.SignPublic), 0, true)
			if err != nil {
				return err
			}
		} else if err = d.RemoveDevice(context.Background(), name, r.IP, r.PublicKey, cfg.ServerPublicKey, ownKey, func(key string) error {
			if r.PublicKey == key && r.ServerKey == cfg.ServerPublicKey {
				return nil
			}
			r.PublicKey = key
			r.ServerKey = cfg.ServerPublicKey
			return a.invites.Save(r)
		}); err != nil {
			return err
		}
		r.Revoked = true
		if err = a.invites.Save(r); err != nil {
			return err
		}
		a.audit.Add(audit.Event{Time: time.Now(), Kind: "revoked", PeerID: id, PeerName: r.Name})
		return nil
	}
	return errors.New("unknown device")
}

var errRevoked = errors.New("device revoked")

func (a *App) checkDirectRecipient(id string) error {
	a.mu.Lock()
	cfg := a.clientConf
	a.mu.Unlock()
	if cfg == nil {
		return errors.New("no config")
	}
	kp, ok := a.knownPeers.Get(id)
	if !ok || len(kp.PendingSignPub) > 0 {
		return errors.New("peer key is not trusted")
	}
	if a.invites != nil {
		for _, r := range a.invites.List() {
			if r.ServerKey == cfg.ServerPublicKey && r.Peer == id && r.Revoked {
				return errRevoked
			}
		}
	}
	return nil
}
