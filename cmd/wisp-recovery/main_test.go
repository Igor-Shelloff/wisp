package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"wisp/internal/e2e"
	"wisp/internal/secure"
	"wisp/internal/wgconfig"
)

func TestTransfer(t *testing.T) {
	src := t.TempDir()
	out := filepath.Join(t.TempDir(), "copy.wisp")
	dst := filepath.Join(t.TempDir(), "profile")
	keys, err := e2e.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cfg := wgconfig.ClientConfig{AdminID: "alice", AdminSignPub: base64.StdEncoding.EncodeToString(keys.SignPublic), ServerPublicKey: "server", PrivateKey: base64.StdEncoding.EncodeToString(keys.SignPrivate), Endpoint: "test:2222"}
	b, _ := json.Marshal(cfg)
	if err = e2e.Save(filepath.Join(src, "e2e_keys.json"), keys); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(src, "id.txt"), []byte(cfg.AdminID), 0600); err != nil {
		t.Fatal(err)
	}
	if err = secure.WriteFile(filepath.Join(src, "client.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	registry := []byte(`[{"revoked":true}]`)
	if err = secure.WriteFile(filepath.Join(src, "invites.json"), registry, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(src, "messages.sqlite"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	passwd := []byte("long test passphrase")
	if err = backup(src, out, passwd); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	if bytes.Contains(raw, []byte(cfg.PrivateKey)) {
		t.Fatal("exposed private key")
	}
	if err = restore(dst, out, []byte("incorrect")); err == nil {
		t.Fatal("wrong password accepted")
	}
	if err = restore(dst, out, passwd); err != nil {
		t.Fatal(err)
	}
	if err = restore(dst, out, passwd); err == nil {
		t.Fatal("overwrote profile")
	}
	if _, err = os.Stat(filepath.Join(dst, "messages.sqlite")); !os.IsNotExist(err) {
		t.Fatal("copied messages")
	}
	for name, want := range map[string][]byte{"client.json": b, "invites.json": registry} {
		got, err := secure.ReadFile(filepath.Join(dst, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal(name, err)
		}
	}
}
