// Package triage sends an issue with its context to an agent and records
// the answer (PLAN A8): the context bundle, the targets (Claude Code on
// the triage host through the SSH gate, the Claude API, a webhook, MQTT), the
// fallback order and the read-only tools shared with the MCP server.
package triage

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Withheld replaces a line or a value that may be a secret.
const (
	WithheldLine  = "[line withheld: possible secret]"
	WithheldValue = "[withheld]"
)

var (
	// A key that names a secret, followed by a value.
	secretKeyVal = regexp.MustCompile(`(?i)(password|passwd|passphrase|secret|token|api[_-]?key|apikey|access[_-]?key|private[_-]?key|client[_-]?secret|authorization|bearer|credentials?)["'*` + "`" + `\]]*\s*[:=]\s*\S`)
	// Token shapes that are secrets wherever they appear.
	secretShapes = []*regexp.Regexp{
		regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{8,}`),
		regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
		regexp.MustCompile(`xox[abposr]-[A-Za-z0-9-]{10,}`),
		regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
		regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
		regexp.MustCompile(`\$2[aby]\$\d\d\$[./A-Za-z0-9]{53}`),
		regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{16,}`),
	}
	urlCreds   = regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`)
	pemBegin   = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	pemEnd     = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	secretName = regexp.MustCompile(`(?i)(password|passwd|passphrase|secret|token|api[_-]?key|apikey|access[_-]?key|private[_-]?key|authorization|credential)`)
)

// StripSecrets removes what looks like a secret from text: private key
// blocks, lines that assign a value to a secret-named key, credentials in
// URLs and known token shapes. It errs on the side of removing too much.
func StripSecrets(text string) string {
	if text == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	inKey := false
	for _, l := range lines {
		if inKey {
			if pemEnd.MatchString(l) {
				inKey = false
			}
			continue
		}
		if pemBegin.MatchString(l) {
			out = append(out, "[private key withheld]")
			inKey = !pemEnd.MatchString(l)
			continue
		}
		if secretKeyVal.MatchString(l) {
			out = append(out, WithheldLine)
			continue
		}
		l = urlCreds.ReplaceAllString(l, "://"+WithheldValue+"@")
		for _, re := range secretShapes {
			l = re.ReplaceAllString(l, WithheldValue)
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// StripJSONSecrets withholds the values of secret-named keys in a JSON
// document and strips secrets from its strings. Invalid JSON is treated as
// text.
func StripJSONSecrets(raw []byte) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return StripSecrets(string(raw))
	}
	b, err := json.Marshal(stripValue(v))
	if err != nil {
		return StripSecrets(string(raw))
	}
	return string(b)
}

func stripValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if secretName.MatchString(k) {
				x[k] = WithheldValue
				continue
			}
			x[k] = stripValue(val)
		}
		return x
	case []any:
		for i := range x {
			x[i] = stripValue(x[i])
		}
		return x
	case string:
		return StripSecrets(x)
	}
	return v
}
