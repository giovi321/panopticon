// Package jsonfield names one field of a JSON document with a small path
// syntax: keys joined by dots, array elements as [n], for example
// checks.db.ok, items[0].state or [2]. A key is never empty, and \. is a dot
// inside a key.
package jsonfield

import (
	"fmt"
	"strconv"
	"strings"
)

// Path is a parsed path, outermost step first.
type Path []Step

// Step goes into an object by Key or, with IsIndex, into an array by Index.
type Step struct {
	Key     string
	Index   int
	IsIndex bool
}

// Parse reads a path.
func Parse(s string) (Path, error) {
	var p Path
	for i := 0; ; {
		// A step starts here: an index, only at the start of the path, or a
		// key.
		if i > 0 || !strings.HasPrefix(s, "[") {
			var key strings.Builder
			for ; i < len(s) && s[i] != '.' && s[i] != '['; i++ {
				switch {
				case s[i] == ']':
					return nil, fmt.Errorf("path %q: ] without [", s)
				case s[i] == '\\' && i+1 < len(s) && s[i+1] == '.':
					i++
				}
				key.WriteByte(s[i])
			}
			if key.Len() == 0 {
				return nil, fmt.Errorf("path %q: empty key", s)
			}
			p = append(p, Step{Key: key.String()})
		}
		for i < len(s) && s[i] == '[' {
			digits, _, closed := strings.Cut(s[i+1:], "]")
			// ParseUint takes no sign; the bit size keeps the index an int.
			n, err := strconv.ParseUint(digits, 10, strconv.IntSize-1)
			if !closed || err != nil {
				return nil, fmt.Errorf("path %q: an index is [n] with n 0 or more", s)
			}
			p = append(p, Step{Index: int(n), IsIndex: true})
			i += len(digits) + 2
		}
		if i == len(s) {
			return p, nil
		}
		if s[i] != '.' {
			return nil, fmt.Errorf("path %q: a dot or [ must follow ]", s)
		}
		i++
	}
}
