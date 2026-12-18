package integrations

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// redactedValue replaces the value of a sensitive JSON key.
const redactedValue = "<redacted>"

// sensitiveKey says whether the value under a JSON key is kept out of a
// stored preview.
func sensitiveKey(k string) bool {
	k = strings.ToLower(k)
	for _, w := range []string{"secret", "token", "password", "auth", "key"} {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

func redactValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if sensitiveKey(k) {
				x[k] = redactedValue
				continue
			}
			x[k] = redactValue(e)
		}
	case []any:
		for i, e := range x {
			x[i] = redactValue(e)
		}
	}
	return v
}

// RedactPreview returns body as a preview of at most max bytes, cut on a
// character boundary, with the value of every JSON key whose lower-cased
// name contains secret, token, password, auth or key replaced by
// "<redacted>". A body that is not JSON is cut as it is. truncated says the
// preview is shorter than the body.
func RedactPreview(body []byte, max int) (preview string, truncated bool) {
	out := body
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err == nil && !dec.More() {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if enc.Encode(redactValue(doc)) == nil {
			out = bytes.TrimRight(b.Bytes(), "\n")
		}
	}
	if len(out) > max {
		out, truncated = out[:max], true
		for len(out) > 0 && !utf8.Valid(out) {
			out = out[:len(out)-1]
		}
	}
	return strings.ToValidUTF8(string(out), "\uFFFD"), truncated
}
