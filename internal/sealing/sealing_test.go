package sealing

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const keyA = "0123456789abcdef0123456789abcdef"
const keyB = "fedcba9876543210fedcba9876543210"

func sealerFor(t *testing.T, key string) *Sealer {
	t.Helper()
	s, err := FromEnv(func(string) string { return key })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSealOpenRoundTrip(t *testing.T) {
	s := sealerFor(t, keyA)
	sealed, err := s.Seal("ai.api_key", []byte("sk-example"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed.Ciphertext, []byte("sk-example")) {
		t.Fatal("ciphertext holds the plaintext")
	}
	if len(sealed.Nonce) != 12 || len(sealed.KeyID) != 8 {
		t.Fatalf("nonce %d, key id %d bytes", len(sealed.Nonce), len(sealed.KeyID))
	}
	v, err := s.Open("ai.api_key", sealed)
	if err != nil {
		t.Fatal(err)
	}
	if v.Reveal() != "sk-example" {
		t.Fatalf("got %q", v.Reveal())
	}
	again, _ := s.Seal("ai.api_key", []byte("sk-example"))
	if bytes.Equal(again.Nonce, sealed.Nonce) || bytes.Equal(again.Ciphertext, sealed.Ciphertext) {
		t.Fatal("nonce reused")
	}
}

func TestNameIsAAD(t *testing.T) {
	s := sealerFor(t, keyA)
	sealed, _ := s.Seal("a", []byte("x"))
	if _, err := s.Open("b", sealed); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("want ErrCorrupt, got %v", err)
	}
}

func TestWrongKeyDetected(t *testing.T) {
	sealed, _ := sealerFor(t, keyA).Seal("a", []byte("x"))
	if _, err := sealerFor(t, keyB).Open("a", sealed); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("want ErrWrongKey, got %v", err)
	}
}

func TestNoKey(t *testing.T) {
	s, err := FromEnv(func(string) string { return "" })
	if s != nil || !errors.Is(err, ErrNoKey) {
		t.Fatalf("got %v, %v", s, err)
	}
	if _, err := FromEnv(func(string) string { return "short" }); err == nil || errors.Is(err, ErrNoKey) {
		t.Fatalf("short key: got %v", err)
	}
}

func TestFromEnvReadsNamedVariable(t *testing.T) {
	var asked string
	_, _ = FromEnv(func(n string) string { asked = n; return keyA })
	if asked != "PANOPTICON_SECRETS_KEY" {
		t.Fatalf("asked %q", asked)
	}
}

func TestCorruptCiphertext(t *testing.T) {
	s := sealerFor(t, keyA)
	sealed, _ := s.Seal("a", []byte("x"))
	sealed.Ciphertext[0] ^= 1
	if _, err := s.Open("a", sealed); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("want ErrCorrupt, got %v", err)
	}
	sealed.Nonce = sealed.Nonce[:3]
	if _, err := s.Open("a", sealed); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("short nonce: got %v", err)
	}
}

func TestValueNeverPrints(t *testing.T) {
	v := Value{plain: "sk-secret-value"}
	type holder struct {
		Key Value `json:"key" yaml:"key"`
	}
	h := holder{Key: v}
	var logged bytes.Buffer
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("x", "key", v, "h", h)
	yb, err := yaml.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	jb, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	outs := []string{
		fmt.Sprint(v), fmt.Sprintf("%v %+v %#v %s", v, h, h, v), fmt.Sprint(&v),
		logged.String(), string(yb), string(jb),
	}
	for _, o := range outs {
		if strings.Contains(o, "sk-secret-value") {
			t.Fatalf("leak: %s", o)
		}
		if !strings.Contains(o, "[redacted]") {
			t.Fatalf("no marker: %s", o)
		}
	}
	if v.String() != "[redacted]" {
		t.Fatal(v.String())
	}
}
