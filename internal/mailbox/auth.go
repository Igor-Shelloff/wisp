package mailbox

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

const (
	authPrefix = "WISP-RELAY-v1"

	MaxClockSkew = 120
)

var ErrUnauthorized = errors.New("unauthorized")

func SignHTTP(req *http.Request, priv ed25519.PrivateKey, now int64, body []byte) {
	digest := sha256.Sum256(body)
	h := req.Header
	h.Set("X-Wisp-Pub", base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)))
	h.Set("X-Wisp-Ts", strconv.FormatInt(now, 10))
	h.Set("X-Wisp-Nonce", rand.Text())
	h.Set("X-Wisp-Hash", base64.StdEncoding.EncodeToString(digest[:]))
	h.Set("X-Wisp-Sig", base64.StdEncoding.EncodeToString(ed25519.Sign(priv, httpInput(req))))
}

func httpInput(r *http.Request) []byte {
	return []byte(fmt.Sprintf("Wisp relay v2\n%s\n%s\n%s\n%s\n%s", r.Method, r.URL.EscapedPath(), r.Header.Get("X-Wisp-Ts"), r.Header.Get("X-Wisp-Nonce"), r.Header.Get("X-Wisp-Hash")))
}

func VerifyHTTP(r *http.Request, addr string, now int64) error {
	h := r.Header
	pub, err := base64.StdEncoding.DecodeString(h.Get("X-Wisp-Pub"))
	if err != nil || len(pub) != ed25519.PublicKeySize || Addr(pub) != addr || len(h.Get("X-Wisp-Nonce")) < 20 || len(h.Get("X-Wisp-Nonce")) > 128 {
		return ErrUnauthorized
	}
	ts, err := strconv.ParseInt(h.Get("X-Wisp-Ts"), 10, 64)
	if err != nil || ts < now-MaxClockSkew || ts > now+MaxClockSkew {
		return ErrUnauthorized
	}
	sig, err := base64.StdEncoding.DecodeString(h.Get("X-Wisp-Sig"))
	if err != nil || !ed25519.Verify(pub, httpInput(r), sig) {
		return ErrUnauthorized
	}
	return nil
}

func BodyMatches(r *http.Request, body []byte) bool {
	sum := sha256.Sum256(body)
	got, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Wisp-Hash"))
	return err == nil && subtle.ConstantTimeCompare(got, sum[:]) == 1
}

func authInput(method, path string, ts int64) []byte {
	return []byte(fmt.Sprintf("%s|%s|%s|%d", authPrefix, method, path, ts))
}

func SignRequest(priv ed25519.PrivateKey, method, path string, now int64) (pub, ts, sig string) {
	pub = base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
	ts = strconv.FormatInt(now, 10)
	sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, authInput(method, path, now)))
	return
}

func VerifyRequest(method, path, pubB64, tsStr, sigB64, mailboxAddr string, serverNow int64) error {
	pub, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return ErrUnauthorized
	}
	if Addr(pub) != mailboxAddr {
		return ErrUnauthorized
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return ErrUnauthorized
	}
	if d := serverNow - ts; d > MaxClockSkew || d < -MaxClockSkew {
		return ErrUnauthorized
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || !ed25519.Verify(ed25519.PublicKey(pub), authInput(method, path, ts), sig) {
		return ErrUnauthorized
	}
	return nil
}
