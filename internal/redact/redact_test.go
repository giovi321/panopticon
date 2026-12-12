package redact

import (
	"strings"
	"testing"
)

func TestStripSecrets(t *testing.T) {
	cases := map[string]string{
		"password: abc":                         WithheldLine,
		"API_KEY=xyz":                           WithheldLine,
		"- **Token**: abc":                      WithheldLine,
		"url https://user:pw@host/x":            "url https://" + WithheldValue + "@host/x",
		"key ghp_abcdefghijklmnopqrstuvwxyz123": "key " + WithheldValue,
		"Authorization: Bearer abc":             WithheldLine,
		"the password is kept in a file":        "the password is kept in a file",
		"":                                      "",
	}
	for in, want := range cases {
		if got := StripSecrets(in); got != want {
			t.Errorf("StripSecrets(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStripPrivateKeyBlock(t *testing.T) {
	in := "before\n-----BEGIN OPENSSH PRIVATE KEY-----\nAAAAbody\n-----END OPENSSH PRIVATE KEY-----\nafter"
	got := StripSecrets(in)
	if strings.Contains(got, "AAAAbody") || !strings.Contains(got, "before") || !strings.Contains(got, "after") {
		t.Errorf("got %q", got)
	}
}

func TestStripJSONSecrets(t *testing.T) {
	got := StripJSONSecrets([]byte(`{"name":"x","api_key":"k","nested":{"password":"p","ok":"fine"}}`))
	if strings.Contains(got, `"k"`) || strings.Contains(got, `"p"`) || !strings.Contains(got, "fine") {
		t.Errorf("json: %s", got)
	}
	if got := StripJSONSecrets([]byte("token: abc")); strings.Contains(got, "abc") {
		t.Errorf("invalid JSON treated as text: %s", got)
	}
}
