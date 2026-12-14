package vpn

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"wisp/internal/mailbox"
	"wisp/internal/relay"

	"wisp/internal/e2e"
	"wisp/internal/store"
	"wisp/internal/transfer"
	"wisp/internal/wgconfig"
)

func testKey(t *testing.T) *ecdh.PrivateKey {
	t.Helper()
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func testTunnel(t *testing.T, key, peer *ecdh.PrivateKey, ip, endpoint string) *Client {
	t.Helper()
	cfg := &wgconfig.ClientConfig{PrivateKey: base64.StdEncoding.EncodeToString(key.Bytes()), ServerPublicKey: base64.StdEncoding.EncodeToString(peer.PublicKey().Bytes()), Address: ip + "/24", Endpoint: endpoint}
	client := &Client{Cfg: cfg}
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Stop() })
	return client
}

func TestApplicationTunnelDeliveryAndRevocation(t *testing.T) {
	serverKey, aliceKey, bobKey := testKey(t), testKey(t), testKey(t)
	server := testTunnel(t, serverKey, aliceKey, "10.19.8.1", "127.0.0.1:9")
	info, err := server.dev.IpcGet()
	if err != nil {
		t.Fatal(err)
	}
	var endpoint string
	for _, line := range strings.Split(info, "\n") {
		if port, ok := strings.CutPrefix(line, "listen_port="); ok {
			endpoint = net.JoinHostPort("127.0.0.1", port)
		}
	}
	if endpoint == "" {
		t.Fatal("missing UDP port")
	}
	alice := testTunnel(t, aliceKey, serverKey, "10.19.8.2", endpoint)
	bob := testTunnel(t, bobKey, serverKey, "10.19.8.3", endpoint)
	keyA := hex.EncodeToString(aliceKey.PublicKey().Bytes())
	keyB := hex.EncodeToString(bobKey.PublicKey().Bytes())
	if err := server.dev.IpcSet("public_key=" + keyA + "\nreplace_allowed_ips=true\nallowed_ip=10.19.8.2/32\npublic_key=" + keyB + "\nallowed_ip=10.19.8.3/32\n"); err != nil {
		t.Fatal(err)
	}
	keys, err := e2e.Generate()
	if err != nil {
		t.Fatal(err)
	}
	known, err := e2e.LoadKnownPeers(filepath.Join(t.TempDir(), "peers.json"))
	if err != nil {
		t.Fatal(err)
	}
	history := store.New(filepath.Join(t.TempDir(), "messages.json"))
	var reject atomic.Bool
	reject.Store(true)
	downloads := t.TempDir()
	srv, err := transfer.NewServer(server.Network, "10.19.8.1", "receiver", downloads, keys, known, func(string) {}, func(peer string, h transfer.Header, body io.Reader) bool {
		_, err := history.AddAttachment(store.Message{ID: h.MessageID, PeerID: peer, IsFile: true, FileSHA256: h.SHA256}, body, h.Size)
		return err == nil
	}, func(peer string, h transfer.Header) bool {
		if reject.Load() {
			return false
		}
		_, err := history.AddIfNew(store.Message{ID: h.MessageID, PeerID: peer, Text: h.Content})
		return err == nil
	}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	keysA, err := e2e.Generate()
	if err != nil {
		t.Fatal(err)
	}
	knownA, err := e2e.LoadKnownPeers(filepath.Join(t.TempDir(), "known.json"))
	if err != nil {
		t.Fatal(err)
	}
	send := func() error {
		return transfer.Dialer(alice.Network.DialContext).SendMessage("10.19.8.1", srv.Port(), "receiver", "alice", "Alice", "sample", 1, "hello", "", "", keysA, knownA)
	}
	if err := send(); err == nil || !strings.Contains(err.Error(), "not committed") {
		t.Fatalf("expected storage rejection, got %v", err)
	}
	reject.Store(false)
	for i := 0; i < 2; i++ {
		if err := send(); err != nil {
			t.Fatal(err)
		}
	}
	if got := history.Messages("alice"); len(got) != 1 || got[0].Text != "hello" {
		t.Fatalf("unexpected history: %+v", got)
	}
	t.Run("reaction and ephemeral typing", func(t *testing.T) {
		srv.SetGroupHandler(func(peer string, h transfer.Header) bool {
			if peer != "alice" {
				return false
			}
			switch h.Type {
			case "typing":
				return h.Content == "" && h.MessageID == ""
			case "reaction":
				return history.AcceptReaction(h.MessageID, peer, store.Reaction{Emoji: h.Content, Version: h.ReactionVersion}) == nil
			}
			return false
		})
		for _, header := range []transfer.Header{{Type: "typing"}, {Type: "reaction", MessageID: "sample", Content: "🔥", ReactionVersion: 1}} {
			if err := transfer.Dialer(alice.Network.DialContext).SendHeader("10.19.8.1", srv.Port(), "receiver", "alice", header, keysA, knownA); err != nil {
				t.Fatal(err)
			}
		}
		if got := history.Messages("alice"); len(got) != 1 || got[0].Reactions["alice"].Emoji != "🔥" {
			t.Fatal("reaction not attached to original message")
		}
	})
	t.Run("direct file retry", func(t *testing.T) {
		body := bytes.Repeat([]byte("attachment"), 8000)
		hdr := transfer.Header{Type: "file", Name: "sample.txt", Size: int64(len(body)), MessageID: "sample-file", Timestamp: 1}
		for i := 0; i < 2; i++ {
			if err := transfer.Dialer(alice.Network.DialContext).SendFile("10.19.8.1", srv.Port(), "receiver", "alice", hdr, bytes.NewReader(body), keysA, knownA, nil); err != nil {
				t.Fatal(err)
			}
		}
		m, ok := history.GetMessage(hdr.MessageID)
		if !ok {
			t.Fatal("missing received file")
		}
		file, _, err := history.OpenAttachment(m)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		got, err := io.ReadAll(file)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatal("incorrect received file")
		}
		entries, err := os.ReadDir(downloads)
		if err != nil || len(entries) != 0 {
			t.Fatal("duplicate file on retry")
		}
	})
	t.Run("resume interrupted attachment", func(t *testing.T) {
		body := bytes.Repeat([]byte("private file"), 60000)
		h := transfer.Header{Type: "file", Name: "large.bin", Size: int64(len(body)), MessageID: "resumed-file", SHA256: fmt.Sprintf("%x", sha256.Sum256(body))}
		send := func(src io.Reader, progress func(int64, int64)) error {
			return transfer.Dialer(alice.Network.DialContext).SendFile("10.19.8.1", srv.Port(), "receiver", "alice", h, src, keysA, knownA, progress)
		}
		if send(bytes.NewReader(body[:300000]), nil) == nil {
			t.Fatal("truncated file received ACK")
		}
		if history.HasMessage(h.MessageID) {
			t.Fatal("partial file in history")
		}
		var first int64
		if err := send(bytes.NewReader(body), func(n, _ int64) {
			if first == 0 {
				first = n
			}
		}); err != nil {
			t.Fatal(err)
		}
		if first <= 256*1024 || !history.HasMessage(h.MessageID) {
			t.Fatal("did not resume saved prefix", first)
		}
	})
	t.Run("offline mailbox", func(t *testing.T) {
		service, err := relay.New(relay.DefaultConfig(t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		listener, err := server.Network.ListenTCP(&net.TCPAddr{IP: net.ParseIP("10.19.8.1")})
		if err != nil {
			t.Fatal(err)
		}
		httpServer := &http.Server{Handler: service.Handler()}
		go httpServer.Serve(listener)
		defer httpServer.Close()
		url := "http://" + listener.Addr().String()
		sender := mailbox.NewTunnelClient(url, keysA.PrivateKey(), alice.Network.DialContext)
		defer sender.HTTP.CloseIdleConnections()
		recipient, err := e2e.Generate()
		if err != nil {
			t.Fatal(err)
		}
		h := mailbox.Header{ID: "11111111-2222-3333-4444-555555555555", From: "alice", Kind: "file", FileName: "office.txt"}
		data := []byte("private file")
		env, err := mailbox.Build(h, data, keysA.PrivateKey(), recipient.SignPublic)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := sender.Put(ctx, mailbox.Addr(recipient.SignPublic), h.ID, env); err != nil {
			t.Fatal(err)
		}
		receiver := mailbox.NewTunnelClient(url, recipient.PrivateKey(), bob.Network.DialContext)
		defer receiver.HTTP.CloseIdleConnections()
		items, err := receiver.List(ctx)
		if err != nil || len(items) != 1 {
			t.Fatalf("mailbox list: %v %v", items, err)
		}
		blob, err := receiver.Get(ctx, items[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		msg, err := mailbox.Parse(recipient.SignPrivate, mailbox.Addr(recipient.SignPublic), blob)
		if err != nil || !bytes.Equal(msg.Body, data) {
			t.Fatal("offline file did not survive")
		}
		if err := receiver.Delete(ctx, h.ID); err != nil {
			t.Fatal(err)
		}
	})
	if err := server.dev.IpcSet("public_key=" + keyA + "\nremove=true\n"); err != nil {
		t.Fatal(err)
	}
	addr := net.JoinHostPort("10.19.8.1", fmt.Sprint(srv.Port()))
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if c, err := alice.Network.DialContext(ctx, "tcp", addr); err == nil {
		c.Close()
		t.Fatal("revoked client was accepted")
	}
	ctxB, cancelB := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelB()
	c, err := bob.Network.DialContext(ctxB, "tcp", addr)
	if err != nil {
		t.Fatalf("other device lost access: %v", err)
	}
	c.Close()
}
