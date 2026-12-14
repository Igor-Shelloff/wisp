package main

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wisp/internal/e2e"
	"wisp/internal/secure"
	"wisp/internal/trust"
	"wisp/internal/wgconfig"
)

func TestDeviceGrantBindsLocalPrivateKey(t *testing.T) {
	pub, admin, _ := ed25519.GenerateKey(rand.Reader)
	wg, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := pendingRegistration{Request: deviceRequest{ID: "first", Peer: "device", Key: base64.StdEncoding.EncodeToString(wg.PublicKey().Bytes())}, Private: base64.StdEncoding.EncodeToString(wg.Bytes())}
	cfg := wgconfig.ClientConfig{AdminSignPub: base64.StdEncoding.EncodeToString(pub), ServerPublicKey: "server", Endpoint: "test:443"}
	grant, err := packRegistration(grantPrefix, deviceGrant{p.Request, cfg}, admin)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(grant, grantPrefix))
	if err != nil || strings.Contains(string(raw), p.Private) {
		t.Fatal("grant contains a device secret")
	}
	got, err := decodeGrant(grant, p)
	if err != nil || got.PrivateKey != p.Private {
		t.Fatal(err)
	}
	p.Request.ID = "second"
	if _, err := decodeGrant(grant, p); err == nil {
		t.Fatal("accepted another device's grant")
	}
}

func TestInvitationAndRenewal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	admin, client := NewApp(), NewApp()
	admin.myID, client.myID = newUUID(), newUUID()
	admin.e2eKeys, _ = e2e.Generate()
	client.e2eKeys, _ = e2e.Generate()
	admin.clientConf = &wgconfig.ClientConfig{AdminID: admin.myID, AdminSignPub: admin.ownPubB64(), ServerPublicKey: "server", PrivateKey: "secret"}
	admin.invites, _ = trust.OpenInvites(filepath.Join(dir, "invites.json"))
	if _, err := client.CreateInvite(InviteRequest{}); err == nil {
		t.Fatal("non-admin invitation")
	}
	code, err := admin.CreateInvite(InviteRequest{})
	if err != nil || !strings.HasPrefix(code, invitationPrefix) {
		t.Fatal(err)
	}
	if len(admin.ListDevices()) != 0 {
		t.Fatal("invitation issued access before approval")
	}
	offer, err := parseInvitation(code)
	if err != nil {
		t.Fatal(err)
	}
	if offer.Expires <= time.Now().Unix() {
		t.Fatal("expired invitation")
	}
	request, err := client.RequestWithInvitation(code)
	if err != nil {
		t.Fatal(err)
	}
	var r deviceRequest
	env, err := unpackRegistration(request, requestPrefix, &r)
	if err != nil || !env.valid(requestPrefix, client.e2eKeys.SignPublic) || r.ID != offer.ID {
		t.Fatal("bad device request", err)
	}
	if err = r.checkInvitation(admin.clientConf); err != nil {
		t.Fatal(err)
	}
	other := *admin.clientConf
	other.ServerPublicKey = "another"
	if r.checkInvitation(&other) == nil {
		t.Fatal("wrong network accepted")
	}
	other = *admin.clientConf
	other.AdminSignPub = client.ownPubB64()
	if r.checkInvitation(&other) == nil {
		t.Fatal("wrong administrator accepted")
	}
	p, err := loadRegistration()
	if err != nil {
		t.Fatal(err)
	}
	p.Request.Expires = 1
	raw, _ := json.Marshal(p)
	if err = secure.WriteFile(registrationPath(), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = client.NewDeviceRequest(); err != nil {
		t.Fatal(err)
	}
	renewed, err := loadRegistration()
	if err != nil || renewed.Private != p.Private || renewed.Request.ID != r.ID || renewed.Request.Expires <= time.Now().Unix() {
		t.Fatal("renewal changed identity", err)
	}
	offer.Expires = 1
	expired, _ := packRegistration(invitationPrefix, offer, admin.e2eKeys.PrivateKey())
	if _, err = client.RequestWithInvitation(expired); err == nil {
		t.Fatal("expired code accepted")
	}
}
