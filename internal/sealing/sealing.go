// Package sealing seals and opens stored secrets and keeps opened values from
// reaching logs, JSON or YAML.
package sealing

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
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
	ErrNoKey = errors.New("secrets: " + KeyEnv + " is not set")
	// ErrWrongKey means the secret was sealed with a different key.
	ErrWrongKey = errors.New("secrets: stored with a key this instance no longer has")
	// ErrCorrupt means the secret failed authentication under the right key:
	// altered data, or opened under another name.
	ErrCorrupt = errors.New("secrets: stored secret is corrupt")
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
		return nil, fmt.Errorf("secrets: %s must be at least %d bytes, got %d", KeyEnv, minKeyLen, len(raw))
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

// Seal encrypts plain with a fresh nonce, binding it to name.
func (s *Sealer) Seal(name string, plain []byte) (store.SealedSecret, error) {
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
	return Value{plain: string(plain)}, nil
}

// Value is an opened secret. Every formatting path prints [redacted]; only
// Reveal returns the plaintext.
type Value struct{ plain string }

// Reveal returns the plaintext.
func (v Value) Reveal() string { return v.plain }

func (Value) String() string                    { return redacted }
func (Value) GoString() string                  { return redacted }
func (Value) LogValue() slog.Value              { return slog.StringValue(redacted) }
func (Value) MarshalJSON() ([]byte, error)      { return json.Marshal(redacted) }
func (Value) MarshalYAML() (interface{}, error) { return redacted, nil }
