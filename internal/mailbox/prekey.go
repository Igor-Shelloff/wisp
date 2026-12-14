package mailbox

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

const PrekeyLifetime = 14 * 24 * time.Hour
const PrekeyStock = 48

var kem = hpke.DHKEM(ecdh.X25519())
var prekeyInfo = []byte("Wisp offline message v2 / X25519 HKDF-SHA256 AES-256-GCM")

type Prekey struct {
	Key     []byte
	Expires int64
	Sig     []byte
}

func (k Prekey) signed() []byte {
	k.Sig = nil
	b, _ := json.Marshal(k)
	return append([]byte("Wisp offline prekey v2\n"), b...)
}
func NewPrekey(signer ed25519.PrivateKey, now time.Time) (Prekey, []byte, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return Prekey{}, nil, err
	}
	k := Prekey{Key: priv.PublicKey().Bytes(), Expires: now.Add(PrekeyLifetime).Unix()}
	k.Sig = ed25519.Sign(signer, k.signed())
	return k, priv.Bytes(), nil
}
func (k Prekey) Valid(owner []byte, now time.Time) bool {
	return len(owner) == ed25519.PublicKeySize && len(k.Key) == 32 && k.Expires > now.Unix() && k.Expires <= now.Add(PrekeyLifetime+MaxClockSkew*time.Second).Unix() && ed25519.Verify(owner, k.signed(), k.Sig)
}
func BuildForPrekey(h Header, body []byte, signer ed25519.PrivateKey, recipient []byte, k Prekey) ([]byte, error) {
	if !k.Valid(recipient, time.Now()) {
		return nil, errors.New("invalid or expired recipient prekey")
	}
	plain, err := signedMessage(h, body, signer, recipient)
	if err != nil {
		return nil, err
	}
	pub, err := kem.NewPublicKey(k.Key)
	if err != nil {
		return nil, err
	}
	ciphertext, err := hpke.Seal(pub, hpke.HKDFSHA256(), hpke.AES256GCM(), prekeyInfo, plain)
	if err != nil {
		return nil, err
	}
	return append(append([]byte{2}, k.Key...), ciphertext...), nil
}
func PrekeyID(blob []byte) string {
	if len(blob) < 33 || blob[0] != 2 {
		return ""
	}
	return hex.EncodeToString(blob[1:33])
}
func OpenPrekey(private []byte, addr string, blob []byte) (*Message, error) {
	if PrekeyID(blob) == "" {
		return nil, ErrMalformed
	}
	priv, err := kem.NewPrivateKey(private)
	if err != nil {
		return nil, err
	}
	plain, err := hpke.Open(priv, hpke.HKDFSHA256(), hpke.AES256GCM(), prekeyInfo, blob[33:])
	if err != nil {
		return nil, err
	}
	return parseMessage(addr, plain)
}
func (c *Client) Publish(ctx context.Context, keys []Prekey) (int, error) {
	data, err := json.Marshal(keys)
	if err != nil {
		return 0, err
	}
	raw, err := c.do(ctx, http.MethodPut, "/v2/keys/"+c.Addr(), data, true)
	if err != nil {
		return 0, err
	}
	var count int
	err = json.Unmarshal(raw, &count)
	return count, err
}
func (c *Client) Claim(ctx context.Context, owner []byte, id string) (Prekey, error) {
	if !ValidID(id) {
		return Prekey{}, ErrMalformed
	}
	raw, err := c.do(ctx, http.MethodPost, "/v2/keys/"+Addr(owner)+"/"+id, nil, true)
	if err != nil {
		return Prekey{}, err
	}
	var k Prekey
	err = json.Unmarshal(raw, &k)
	return k, err
}
