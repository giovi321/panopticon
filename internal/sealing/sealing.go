// Package sealing seals and opens stored secrets and keeps opened values from
// reaching logs, JSON or YAML.
package sealing

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/giovi321/panopticon/internal/store"
)

const (
	// KeyEnv is the environment variable holding the secrets key material.
	KeyEnv = "PANOPTICON_SECRETS_KEY"

	minKeyLen = 32
	label     = "panopticon secrets v1"
	keyIDInfo = label + " key id"
	redacted  = "[redacted]"
)

var (
	// ErrNoKey means PANOPTICON_SECRETS_KEY is not set, so no secret can be stored.
	ErrNoKey = errors.New("sealing: " + KeyEnv + " is not set")
	// ErrWrongKey means the secret was sealed with a different key.
	ErrWrongKey = errors.New("sealing: stored with a key this instance no longer has")
	// ErrCorrupt means the secret failed authentication under the right key:
	// altered data, or opened under another name.
	ErrCorrupt = errors.New("sealing: stored secret is corrupt")
)

// Sealer encrypts and decrypts secrets under one key.
type Sealer struct {
	aead  cipher.AEAD
	keyID []byte
}

// FromEnv builds a Sealer from PANOPTICON_SECRETS_KEY. It returns nil and
// ErrNoKey when the variable is unset, and an error when it is shorter than
// 32 bytes.
func FromEnv(getenv func(string) string) (*Sealer, error) {
	raw := getenv(KeyEnv)
	if raw == "" {
		return nil, ErrNoKey
	}
	if len(raw) < minKeyLen {
		return nil, fmt.Errorf("sealing: %s must be at least %d bytes, got %d", KeyEnv, minKeyLen, len(raw))
	}
	key, err := hkdf.Key(sha256.New, []byte(raw), nil, label, 32)
	if err != nil {
		return nil, err
	}
	id, err := hkdf.Key(sha256.New, []byte(raw), nil, keyIDInfo, 8)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead, keyID: id}, nil
}

// KeyID is the id of the key, 16 hex characters: the first 8 bytes of a
// second HKDF output, which says nothing about the key. A nil Sealer has none.
func (s *Sealer) KeyID() string {
	if s == nil {
		return ""
	}
	return hex.EncodeToString(s.keyID)
}

// Seal encrypts plain with a fresh nonce, binding it to name.
func (s *Sealer) Seal(name string, plain []byte) (store.SealedSecret, error) {
	if s == nil {
		return store.SealedSecret{}, ErrNoKey
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return store.SealedSecret{}, err
	}
	ct := s.aead.Seal(nil, nonce, plain, []byte(name))
	return store.SealedSecret{Ciphertext: ct, Nonce: nonce, KeyID: append([]byte(nil), s.keyID...)}, nil
}

// Open decrypts c for name. A secret sealed under another key returns
// ErrWrongKey; any other failure returns ErrCorrupt.
func (s *Sealer) Open(name string, c store.SealedSecret) (Value, error) {
	if s == nil {
		return Value{}, ErrNoKey
	}
	if string(c.KeyID) != string(s.keyID) {
		return Value{}, ErrWrongKey
	}
	if len(c.Nonce) != s.aead.NonceSize() {
		return Value{}, ErrCorrupt
	}
	plain, err := s.aead.Open(nil, c.Nonce, c.Ciphertext, []byte(name))
	if err != nil {
		return Value{}, ErrCorrupt
	}
	return Value{p: &plaintext{s: string(plain)}}, nil
}

// plaintext is held behind a pointer so fmt never prints the string when a
// Value sits in an unexported field or is formatted with a verb that skips
// String.
type plaintext struct{ s string }

// Value is an opened secret. Every formatting path prints [redacted]; only
// Reveal returns the plaintext.
type Value struct{ p *plaintext }

// Reveal returns the plaintext; the zero Value reveals an empty string.
func (v Value) Reveal() string {
	if v.p == nil {
		return ""
	}
	return v.p.s
}

func (Value) String() string                    { return redacted }
func (Value) GoString() string                  { return redacted }
func (Value) LogValue() slog.Value              { return slog.StringValue(redacted) }
func (Value) MarshalJSON() ([]byte, error)      { return json.Marshal(redacted) }
func (Value) MarshalYAML() (interface{}, error) { return redacted, nil }
