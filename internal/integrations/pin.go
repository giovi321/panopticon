package integrations

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// NormalizePin writes a certificate pin as 64 lower case hex digits: the
// colons of an openssl fingerprint and the case are dropped.
func NormalizePin(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
}

// CheckPin validates a pin field for Validate: empty, or the SHA-256 of a
// certificate in hex, colons allowed. field names the config key.
func CheckPin(field, s string) error {
	pin := NormalizePin(s)
	if pin == "" {
		return nil
	}
	if b, err := hex.DecodeString(pin); err != nil || len(b) != sha256.Size {
		return fmt.Errorf("config.%s: 64 hex digits, colons allowed", field)
	}
	return nil
}
