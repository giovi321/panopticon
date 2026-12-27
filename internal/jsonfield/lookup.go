package jsonfield

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"
)

var (
	// ErrNotJSON means the document is not exactly one JSON value.
	ErrNotJSON = errors.New("body is not JSON")
	// ErrNotFound means the document has nothing at the path.
	ErrNotFound = errors.New("not found")
)

// Value is what a path names.
type Value struct {
	Text string   // string as is; number in shortest form; true, false, null; object or array: compact JSON
	Num  *float64 // set for numbers
}

// String writes the path the way Parse reads it.
func (p Path) String() string {
	var b strings.Builder
	for i, s := range p {
		if s.IsIndex {
			fmt.Fprintf(&b, "[%d]", s.Index)
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(strings.ReplaceAll(s.Key, ".", `\.`))
	}
	return b.String()
}

// Lookup reads body, which must be one whole JSON document, and returns what
// the path names in it. The error is ErrNotJSON, or wraps ErrNotFound and
// names the path.
func (p Path) Lookup(body []byte) (Value, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return Value{}, ErrNotJSON
	}
	// Only white space may follow the value.
	if _, err := dec.Token(); err != io.EOF {
		return Value{}, ErrNotJSON
	}
	for _, s := range p {
		var found bool
		if s.IsIndex {
			a, _ := doc.([]any)
			if found = s.Index < len(a); found {
				doc = a[s.Index]
			}
		} else {
			o, _ := doc.(map[string]any)
			doc, found = o[s.Key]
		}
		if !found {
			return Value{}, fmt.Errorf("path %s %w", p, ErrNotFound)
		}
	}
	return valueOf(doc)
}

func valueOf(v any) (Value, error) {
	switch v := v.(type) {
	case string:
		return Value{Text: v}, nil
	case json.Number:
		return numberOf(string(v)), nil
	}
	// true, false, null, an object or an array.
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return Value{}, err
	}
	return Value{Text: strings.TrimSuffix(b.String(), "\n")}, nil
}

// numberOf writes a number in its shortest form, unless a float64 would change
// its integer digits: then the text stays as written. A number out of the
// float64 range has no Num.
func numberOf(lit string) Value {
	f, err := strconv.ParseFloat(lit, 64)
	if err != nil {
		return Value{Text: lit}
	}
	short := strconv.FormatFloat(f, 'f', -1, 64)
	if !sameInteger(lit, short) {
		return Value{Text: lit, Num: &f}
	}
	return Value{Text: short, Num: &f}
}

// sameInteger reports whether two numbers have the same integer part.
func sameInteger(a, b string) bool {
	x, okX := new(big.Rat).SetString(a)
	y, okY := new(big.Rat).SetString(b)
	return okX && okY &&
		new(big.Int).Quo(x.Num(), x.Denom()).Cmp(new(big.Int).Quo(y.Num(), y.Denom())) == 0
}
