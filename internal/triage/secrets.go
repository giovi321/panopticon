package triage

import "github.com/giovi321/panopticon/internal/redact"

// Withheld replaces a line or a value that may be a secret.
const (
	WithheldLine  = redact.WithheldLine
	WithheldValue = redact.WithheldValue
)

// StripSecrets removes what looks like a secret from text; see redact.
func StripSecrets(text string) string { return redact.StripSecrets(text) }

// StripJSONSecrets withholds secret-named values in a JSON document; see redact.
func StripJSONSecrets(raw []byte) string { return redact.StripJSONSecrets(raw) }

var secretName = redact.SecretName
