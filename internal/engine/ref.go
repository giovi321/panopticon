package engine

import (
	"fmt"
	"strconv"
	"strings"
)

// Ref is a parsed issue reference: a local reference L<id> sets Local, a
// vault number (256 or #256) sets Number.
type Ref struct {
	Local  int64 // set for L<id>
	Number int   // set for a vault number
}

// LocalRef writes the local reference of an issue, "L27".
func LocalRef(id int64) string { return "L" + strconv.FormatInt(id, 10) }

// RefOf writes the reference of an issue: "#256" when it has a vault note
// number, else "L27".
func RefOf(id int64, number int) string {
	if number > 0 {
		return "#" + strconv.Itoa(number)
	}
	return LocalRef(id)
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ParseRef reads an issue reference: L<id> (either case, 1 to 18 digits,
// value at least 1), or a vault number of 1 to 9 digits with or without one
// leading "#". The error wraps ErrInvalid.
func ParseRef(s string) (Ref, error) {
	bad := fmt.Errorf("%w: issue reference %q: use L<id>, <number> or #<number>", ErrInvalid, s)
	t := strings.TrimSpace(s)
	if len(t) > 1 && (t[0] == 'L' || t[0] == 'l') {
		d := t[1:]
		if len(d) > 18 || !allDigits(d) {
			return Ref{}, bad
		}
		n, err := strconv.ParseInt(d, 10, 64)
		if err != nil || n < 1 {
			return Ref{}, bad
		}
		return Ref{Local: n}, nil
	}
	d := strings.TrimPrefix(t, "#")
	if len(d) > 9 || !allDigits(d) {
		return Ref{}, bad
	}
	n, err := strconv.Atoi(d)
	if err != nil {
		return Ref{}, bad
	}
	return Ref{Number: n}, nil
}
