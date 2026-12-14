package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/melbahja/goph/v2"
	"golang.org/x/crypto/ssh"
)

func TestEnrollmentSSH(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		done <- serveEnrollment(listener, cfg)
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{User: "fixture", HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	d := Deployer{client: &goph.Client{Client: client}, log: func(msg string) { t.Fatalf("unexpected SSH reconnect: %s", msg) }}
	call := func(exp int64, revoke bool) (string, error) {
		return d.SetEnrolledDevice("id", "pub", "server", "recipient", "admin", exp, revoke)
	}
	expiry := time.Now().Add(time.Minute).Unix()
	for i, op := range []string{"approve", "recover", "revoke", "failure"} {
		exp := expiry
		if op == "recover" {
			exp = 1
		}
		got, err := call(exp, op == "revoke")
		if op == "failure" {
			if err == nil || !strings.Contains(err.Error(), "device revoked") {
				t.Fatalf("missing error details: %v", err)
			}
		} else if err != nil || (i < 2 && got != "10.9.9.5") || (op == "revoke" && got != "") {
			t.Fatalf("%s returned %q, %v", op, got, err)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func serveEnrollment(l net.Listener, cfg *ssh.ServerConfig) error {
	conn, err := l.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	server, chans, requests, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return err
	}
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for i, op := range []string{"approve", "recover", "revoke", "approve"} {
		session, ok := <-chans
		if !ok {
			return io.ErrUnexpectedEOF
		}
		ch, reqs, err := session.Accept()
		if err != nil {
			return err
		}
		req := <-reqs
		var cmd struct{ Command string }
		if req == nil || req.Type != "exec" || ssh.Unmarshal(req.Payload, &cmd) != nil {
			return fmt.Errorf("missing exec command")
		}
		fields := strings.Fields(cmd.Command)
		if len(fields) != 5 || strings.Join(fields[:4], " ") != "sudo -n python3 -" {
			return fmt.Errorf("unexpected command")
		}
		raw, err := base64.StdEncoding.DecodeString(fields[4])
		var payload struct{ Op, ID, Key string }
		if err != nil || json.Unmarshal(raw, &payload) != nil || payload.Op != op || payload.ID != "id" || payload.Key != "pub" {
			return fmt.Errorf("unexpected payload for %s", op)
		}
		if err = req.Reply(true, nil); err != nil {
			return err
		}
		input, err := io.ReadAll(ch)
		if err != nil || string(input) != enrollmentScript || strings.Contains(string(input), "WISP_ENROLL") {
			return fmt.Errorf("invalid Python input: %v", err)
		}
		status := uint32(0)
		if i == 3 {
			status = 1
			fmt.Fprintln(ch.Stderr(), "ValueError: device revoked")
		} else if op == "revoke" {
			fmt.Fprintln(ch, "revoked")
		} else {
			fmt.Fprintln(ch.Stderr(), "fixture warning")
			fmt.Fprintln(ch, "10.9.9.5")
		}
		if _, err = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status})); err != nil {
			return err
		}
		ch.Close()
	}
	return nil
}
