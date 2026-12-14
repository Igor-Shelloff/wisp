package mailbox

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/hkdf"
)

const (
	envelopeVersion = 1
	hkdfInfo        = "wisp-mailbox-v1"

	MaxBody = 25 << 20

	MaxEnvelope = MaxBody + (1 << 20)
)

var (
	ErrTooLarge       = errors.New("message is too large for the mailbox")
	ErrMalformed      = errors.New("malformed mailbox message")
	ErrBadSignature   = errors.New("bad sender signature")
	ErrBadBody        = errors.New("attachment does not match its checksum")
	ErrWrongRecipient = errors.New("message is addressed to someone else")

	addrRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
	idRe   = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

	fieldP = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(19))
)

func Addr(signPub []byte) string {
	sum := sha256.Sum256(signPub)
	return hex.EncodeToString(sum[:16])
}

func ValidAddr(s string) bool { return addrRe.MatchString(s) }
func ValidID(s string) bool   { return idRe.MatchString(s) }

func reverse(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[len(b)-1-i] = b[i]
	}
	return out
}

func BoxPublicKey(signPub []byte) ([]byte, error) {
	if len(signPub) != ed25519.PublicKeySize {
		return nil, errors.New("bad public key length")
	}

	yb := make([]byte, 32)
	copy(yb, signPub)
	yb[31] &= 0x7f
	y := new(big.Int).SetBytes(reverse(yb))
	if y.Cmp(fieldP) >= 0 {
		return nil, errors.New("invalid public key")
	}
	one := big.NewInt(1)
	den := new(big.Int).Sub(one, y)
	den.Mod(den, fieldP)
	if den.Sign() == 0 {
		return nil, errors.New("degenerate public key")
	}
	inv := new(big.Int).ModInverse(den, fieldP)
	if inv == nil {
		return nil, errors.New("invalid public key")
	}
	u := new(big.Int).Add(one, y)
	u.Mul(u, inv)
	u.Mod(u, fieldP)
	return reverse(u.FillBytes(make([]byte, 32))), nil
}

func boxPrivateKey(seed []byte) []byte {
	h := sha512.Sum512(seed)
	return h[:32]
}

func deriveKey(shared, ePub, boxPub []byte) ([]byte, error) {
	salt := append(append([]byte{}, ePub...), boxPub...)
	key := make([]byte, chacha20poly1305.KeySize)
	if _, err := io.ReadFull(hkdf.New(sha256.New, shared, salt, []byte(hkdfInfo)), key); err != nil {
		return nil, err
	}
	return key, nil
}

func Seal(recipientSignPub, plaintext []byte) ([]byte, error) {
	boxPub, err := BoxPublicKey(recipientSignPub)
	if err != nil {
		return nil, err
	}
	ePriv := make([]byte, 32)
	if _, err := rand.Read(ePriv); err != nil {
		return nil, err
	}
	ePub, err := curve25519.X25519(ePriv, curve25519.Basepoint)
	if err != nil {
		return nil, err
	}
	shared, err := curve25519.X25519(ePriv, boxPub)
	if err != nil {
		return nil, fmt.Errorf("key agreement: %w", err)
	}
	key, err := deriveKey(shared, ePub, boxPub)
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	header := append([]byte{envelopeVersion}, ePub...)
	nonce := make([]byte, aead.NonceSize())
	return append(header, aead.Seal(nil, nonce, plaintext, header)...), nil
}

func Open(seed, envelope []byte) ([]byte, error) {
	if len(envelope) < 1+32+chacha20poly1305.Overhead || envelope[0] != envelopeVersion {
		return nil, ErrMalformed
	}
	ePub := envelope[1:33]
	boxPriv := boxPrivateKey(seed)
	boxPub, err := curve25519.X25519(boxPriv, curve25519.Basepoint)
	if err != nil {
		return nil, err
	}
	shared, err := curve25519.X25519(boxPriv, ePub)
	if err != nil {
		return nil, ErrMalformed
	}
	key, err := deriveKey(shared, ePub, boxPub)
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, make([]byte, aead.NonceSize()), envelope[33:], envelope[:33])
	if err != nil {
		return nil, ErrMalformed
	}
	return plain, nil
}
