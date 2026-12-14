package mailbox

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
)

type Header struct {
	ReactionVersion uint64   `json:"reaction_version,omitempty"`
	RequireAck      bool     `json:"require_ack,omitempty"`
	V               int      `json:"v"`
	ID              string   `json:"id"`
	From            string   `json:"from"`
	FromName        string   `json:"from_name"`
	FromPub         string   `json:"from_pub"`
	To              string   `json:"to"`
	TS              int64    `json:"ts"`
	Kind            string   `json:"kind"`
	Text            string   `json:"text,omitempty"`
	ReplyToID       string   `json:"reply_to_id,omitempty"`
	ReplyToText     string   `json:"reply_to_text,omitempty"`
	FileName        string   `json:"file_name,omitempty"`
	BodySHA         string   `json:"body_sha256"`
	ReadIDs         []string `json:"read_ids,omitempty"`
	GroupID         string   `json:"group_id,omitempty"`
	GroupRec        string   `json:"group_rec,omitempty"`
	Sig             string   `json:"sig"`
}

func signingInput(h Header) []byte {
	h.Sig = ""
	b, _ := json.Marshal(h)
	return append([]byte("WISP-MBX-v1\n"), b...)
}

func Build(h Header, body []byte, senderPriv ed25519.PrivateKey, recipientSignPub []byte) ([]byte, error) {
	plain, err := signedMessage(h, body, senderPriv, recipientSignPub)
	if err != nil {
		return nil, err
	}
	return Seal(recipientSignPub, plain)
}
func signedMessage(h Header, body []byte, senderPriv ed25519.PrivateKey, recipientSignPub []byte) ([]byte, error) {
	if len(body) > MaxBody {
		return nil, ErrTooLarge
	}
	h.V = 1
	h.To = Addr(recipientSignPub)
	h.FromPub = base64.StdEncoding.EncodeToString(senderPriv.Public().(ed25519.PublicKey))
	sum := sha256.Sum256(body)
	h.BodySHA = hex.EncodeToString(sum[:])
	h.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(senderPriv, signingInput(h)))

	hb, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, 0, len(hb)+1+len(body))
	plain = append(plain, hb...)
	plain = append(plain, '\n')
	plain = append(plain, body...)
	return plain, nil
}

type Message struct {
	Header    Header
	Body      []byte
	SenderPub ed25519.PublicKey
}

func Parse(seed []byte, myAddr string, envelope []byte) (*Message, error) {
	plain, err := Open(seed, envelope)
	if err != nil {
		return nil, err
	}
	return parseMessage(myAddr, plain)
}
func parseMessage(myAddr string, plain []byte) (*Message, error) {
	nl := bytes.IndexByte(plain, '\n')
	if nl < 0 {
		return nil, ErrMalformed
	}
	var h Header
	if err := json.Unmarshal(plain[:nl], &h); err != nil || h.V != 1 {
		return nil, ErrMalformed
	}
	body := plain[nl+1:]
	if h.To != myAddr {
		return nil, ErrWrongRecipient
	}
	pub, err := base64.StdEncoding.DecodeString(h.FromPub)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, ErrMalformed
	}
	sig, err := base64.StdEncoding.DecodeString(h.Sig)
	if err != nil || !ed25519.Verify(ed25519.PublicKey(pub), signingInput(h), sig) {
		return nil, ErrBadSignature
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != h.BodySHA {
		return nil, ErrBadBody
	}
	return &Message{Header: h, Body: body, SenderPub: ed25519.PublicKey(pub)}, nil
}
