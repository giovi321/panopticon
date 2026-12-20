package declarative

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"
)

func jsonIndent(dst *bytes.Buffer, src []byte) error { return json.Indent(dst, src, "", "  ") }

// maxJSONDepth is the deepest nesting of arrays and objects an untrusted
// document may have. gjson validates by recursion with no depth limit, so a
// document of millions of opening brackets overflows the stack, which ends the
// process. Real payloads nest a handful of levels.
const maxJSONDepth = 64

// jsonDepthOK reports whether b nests arrays and objects no deeper than
// maxJSONDepth. It scans once, without recursion, and ignores brackets inside
// strings. It does not check that b is valid JSON.
func jsonDepthOK(b []byte) bool {
	depth := 0
	inStr, esc := false, false
	for _, c := range b {
		switch {
		case esc:
			esc = false
		case inStr:
			if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '[' || c == '{':
			depth++
			if depth > maxJSONDepth {
				return false
			}
		case c == ']' || c == '}':
			if depth > 0 {
				depth--
			}
		}
	}
	return true
}

// validJSON is gjson.ValidBytes behind the depth check: use it for every
// document that came from outside before any gjson call.
func validJSON(b []byte) bool {
	return jsonDepthOK(b) && gjson.ValidBytes(b)
}
