// Package engine evaluates rules against the state and keeps the issues.
package engine

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Condition is a comparison on an item's latest value, written in the Gatus
// form: [VALUE] > 90. For bool items true is 1 and false is 0.
type Condition struct {
	Op    string
	Value float64
}

var condRe = regexp.MustCompile(`^\[VALUE\]\s*(>=|<=|==|!=|>|<)\s*(\S+)$`)

// ParseCondition reads "[VALUE] <op> <number|true|false>".
func ParseCondition(s string) (Condition, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return Condition{}, fmt.Errorf("condition is empty; write it as [VALUE] > 90")
	}
	m := condRe.FindStringSubmatch(t)
	if m == nil {
		return Condition{}, fmt.Errorf("condition %q: expected [VALUE] <op> <number|true|false> with op one of > >= < <= == !=", s)
	}
	var v float64
	switch strings.ToLower(m[2]) {
	case "true":
		v = 1
	case "false":
		v = 0
	default:
		f, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			return Condition{}, fmt.Errorf("condition %q: %q is not a number, true or false", s, m[2])
		}
		v = f
	}
	return Condition{Op: m[1], Value: v}, nil
}

// Holds reports whether the value satisfies the condition.
func (c Condition) Holds(v float64) bool {
	switch c.Op {
	case ">":
		return v > c.Value
	case ">=":
		return v >= c.Value
	case "<":
		return v < c.Value
	case "<=":
		return v <= c.Value
	case "==":
		return v == c.Value
	case "!=":
		return v != c.Value
	}
	return false
}

// glob matches s against a pattern where * matches any run of characters
// (slashes included) and ? matches one character. An empty pattern matches
// everything.
// Glob matches s against a pattern with * and ?; an empty pattern matches
// anything.
func Glob(pattern, s string) bool { return glob(pattern, s) }

func glob(pattern, s string) bool {
	if pattern == "" {
		return true
	}
	p, t := []rune(pattern), []rune(s)
	pi, ti, star, mark := 0, 0, -1, 0
	for ti < len(t) {
		switch {
		case pi < len(p) && (p[pi] == '?' || p[pi] == t[ti]) && p[pi] != '*':
			pi++
			ti++
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, ti
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			ti = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}
