package ai

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/giovi321/panopticon/internal/redact"
)

const redactedMark = "[redacted]"

var (
	urlUserinfo = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/\s@]+@`)
	urlSecretQ  = regexp.MustCompile(`(?i)([?&](?:[a-z0-9_.-]*(?:key|token|secret|password|passwd|auth|sig|signature|credential)[a-z0-9_.-]*)=)[^&\s"']*`)
)

// minKeyLen is the shortest key replaced literally; a shorter one would
// mangle ordinary words, and no provider issues one that short.
const minKeyLen = 6

// Redact removes from provider text, before it is logged or stored, the API
// key (as it is, URL-encoded and as the Authorization value), credentials in
// any URL, the user, password and secret-looking query values of the
// target's endpoint, and then whatever redact.StripSecrets finds. Providers
// echo the key or the request URL in error bodies.
func Redact(s string, key Secret, endpoint string) string {
	if s == "" {
		return s
	}
	var secrets []string
	if key != nil {
		if k := strings.TrimSpace(key.Reveal()); len(k) >= minKeyLen {
			secrets = append(secrets, k, url.QueryEscape(k), url.PathEscape(k))
		}
	}
	if u, err := url.Parse(endpoint); err == nil && u.User != nil {
		if p, ok := u.User.Password(); ok && p != "" {
			secrets = append(secrets, p)
		}
		if n := u.User.Username(); len(n) >= minKeyLen {
			secrets = append(secrets, n)
		}
	}
	if u, err := url.Parse(endpoint); err == nil {
		for _, vs := range u.Query() {
			for _, v := range vs {
				if len(v) >= minKeyLen {
					secrets = append(secrets, v)
				}
			}
		}
	}
	for _, v := range secrets {
		s = strings.ReplaceAll(s, v, redactedMark)
	}
	s = urlUserinfo.ReplaceAllString(s, "${1}"+redactedMark+"@")
	s = urlSecretQ.ReplaceAllString(s, "${1}"+redactedMark)
	return redact.StripSecrets(s)
}
