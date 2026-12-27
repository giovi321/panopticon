package jsonfield

import (
	"reflect"
	"testing"
)

func TestParsePath(t *testing.T) {
	key := func(k string) Step { return Step{Key: k} }
	index := func(i int) Step { return Step{Index: i, IsIndex: true} }
	for in, want := range map[string]Path{
		"checks.db.ok":   {key("checks"), key("db"), key("ok")},
		"items[0].state": {key("items"), index(0), key("state")},
		"[2]":            {index(2)},
		"a[1][20]":       {key("a"), index(1), index(20)},
		`a\.b.c`:         {key("a.b"), key("c")},
		`\.`:             {key(".")},
		`a\b`:            {key(`a\b`)},
	} {
		got, err := Parse(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Parse(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", ".", "a..b", ".a", "a.", "a[", "a[]", "a[-1]", "a[+1]", "a[x]", "a]", "a[0]b", "a.[0]",
		"a[99999999999999999999]",
	} {
		if got, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %+v, want an error", in, got)
		}
	}
}
