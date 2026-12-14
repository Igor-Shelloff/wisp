package trust

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"time"
)

type Attestation struct {
	PeerID  string `json:"peer_id"`
	SignPub string `json:"sign_pub"`
	Issued  int64  `json:"issued"`
	By      string `json:"by"`
	Sig     string `json:"sig"`
}

func (a *Attestation) canonical() []byte {
	return []byte(fmt.Sprintf("WISP-ATTEST-v1|%s|%s|%d|%s", a.PeerID, a.SignPub, a.Issued, a.By))
}

func Issue(adminPriv ed25519.PrivateKey, adminID, peerID string, peerPub []byte) Attestation {
	a := Attestation{
		PeerID:  peerID,
		SignPub: base64.StdEncoding.EncodeToString(peerPub),
		Issued:  time.Now().Unix(),
		By:      adminID,
	}
	a.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(adminPriv, a.canonical()))
	return a
}

func (a *Attestation) Verify(adminPub []byte) bool {
	if a == nil || len(adminPub) != ed25519.PublicKeySize {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(a.Sig)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(adminPub), a.canonical(), sig)
}

func (a *Attestation) Covers(peerID string, peerPub []byte) bool {
	return a != nil && a.PeerID == peerID && a.SignPub == base64.StdEncoding.EncodeToString(peerPub)
}
