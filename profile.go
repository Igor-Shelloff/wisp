package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"wisp/internal/mailbox"
	"wisp/internal/secure"
)

func (a *App) SetRelayHTTPS(origin string) error {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin != "" {
		if err := mailbox.ValidateHTTPS(origin); err != nil {
			return err
		}
	}
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.clientConf == nil {
		return errors.New("no config")
	}
	if !a.isAdminLocked() {
		return errors.New("only the administrator can change the backup transport")
	}
	if origin != "" && a.clientConf.RelayAddr == "" {
		return errors.New("install the private mailbox first")
	}
	cfg := *a.clientConf
	cfg.RelayHTTPS = origin
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err = secure.WriteFile(clientConfigPath(), data, 0600); err != nil {
		return err
	}
	a.clientConf = &cfg
	a.mb = nil
	return nil
}

func legacyPaths() []string {
	return []string{storePath(), filepath.Join(configDir(), "tombstones.json")}
}
func (a *App) HasLegacyHistory() bool {
	for _, name := range legacyPaths() {
		if _, err := os.Stat(name); err == nil {
			return true
		}
	}
	return false
}
func (a *App) RemoveLegacyHistory() error {
	a.deviceMu.Lock()
	defer a.deviceMu.Unlock()
	if err := a.dataProblem(); err != nil {
		return err
	}
	if err := a.store.Load(); err != nil {
		return err
	}
	for _, name := range legacyPaths() {
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
