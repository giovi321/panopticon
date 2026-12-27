package jsonfield

import (
	"errors"
	"strings"
	"testing"
)

func look(t *testing.T, path, body string) (Value, error) {
	t.Helper()
	p, err := Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	return p.Lookup([]byte(body))
}

func TestLookupNestedAndIndex(t *testing.T) {
	const body = `{"checks":{"db":{"ok":true}},"items":[{"state":"up"}],"a.b":[[1,2]]}`
	for path, want := range map[string]string{
		"checks.db.ok": "true", "items[0].state": "up", `a\.b[0][1]`: "2",
	} {
		v, err := look(t, path, body)
		if err != nil || v.Text != want {
			t.Errorf("%s: %q, %v, want %q", path, v.Text, err, want)
		}
	}
	if v, err := look(t, "[1]", `["x","y"]`); err != nil || v.Text != "y" {
		t.Errorf("top level index: %q, %v", v.Text, err)
	}
}

func TestLookupNumberText(t *testing.T) {
	for lit, want := range map[string]string{
		"42": "42", "0.5": "0.5", "1.0": "1", "1e3": "1000", "-7": "-7", "1e23": "100000000000000000000000",
		"12345678901234567890": "12345678901234567890", "9007199254740993": "9007199254740993",
		"-12345678901234567890": "-12345678901234567890", "0.1000000000000000000000001": "0.1",
		"1e400": "1e400",
	} {
		v, err := look(t, "n", `{"n":`+lit+`}`)
		if err != nil || v.Text != want {
			t.Errorf("%s: %q, %v, want %q", lit, v.Text, err, want)
		}
		if (v.Num == nil) != (lit == "1e400") {
			t.Errorf("%s: Num %v", lit, v.Num)
		}
	}
	if v, _ := look(t, "n", `{"n":42}`); v.Num == nil || *v.Num != 42 {
		t.Errorf("42: Num %v", v.Num)
	}
}

func TestLookupKinds(t *testing.T) {
	for in, want := range map[string]string{
		`null`: "null", `false`: "false", `"42"`: "42", `""`: "",
		`{"a":1}`: `{"a":1}`, "[ 1, \"<&>\" ]": `[1,"<&>"]`,
		`{"n": 12345678901234567890}`: `{"n":12345678901234567890}`,
	} {
		v, err := look(t, "v", `{"v":`+in+`}`)
		if err != nil || v.Text != want || v.Num != nil {
			t.Errorf("%s: %q, Num %v, %v, want %q", in, v.Text, v.Num, err, want)
		}
	}
}

func TestLookupMissingAndNotJSON(t *testing.T) {
	const body = `{"checks":{"db":{}},"items":[1],"s":"x"}`
	for _, path := range []string{"checks.db.ok", "items[1]", "items.state", "checks[0]", "s.len", "[0]", `a\.b`} {
		_, err := look(t, path, body)
		if !errors.Is(err, ErrNotFound) || err.Error() != "path "+path+" not found" {
			t.Errorf("%s: %v", path, err)
		}
	}
	for _, body := range []string{"<html>", "", `{"a":1} junk`, `{"a":1}{"a":2}`, `{"a":1}}`, `{"a":1`, strings.Repeat("[", 20000)} {
		if _, err := look(t, "a", body); !errors.Is(err, ErrNotJSON) {
			t.Errorf("%.20q: %v", body, err)
		}
	}
	if _, err := look(t, "a", "{\"a\":1}\r\n  \n"); err != nil {
		t.Errorf("trailing white space: %v", err)
	}
}
