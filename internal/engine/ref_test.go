package engine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/engine"
)

func TestParseRef(t *testing.T) {
	for in, want := range map[string]engine.Ref{
		"L27": {Local: 27}, "l27": {Local: 27}, " L0027 ": {Local: 27},
		"256": {Number: 256}, "#256": {Number: 256},
		"L123456789012345678": {Local: 123456789012345678}, "123456789": {Number: 123456789},
	} {
		got, err := engine.ParseRef(in)
		if err != nil || got != want {
			t.Errorf("ParseRef(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "L", "L0", "L-1", "27x", "#L27", "L27/../1", "1234567890", "##5", "L1234567890123456789"} {
		if _, err := engine.ParseRef(in); !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("ParseRef(%q) err = %v, want ErrInvalid", in, err)
		}
	}
	if _, err := engine.ParseRef("Lx"); err == nil || !strings.Contains(err.Error(), "use L<id>, <number> or #<number>") {
		t.Errorf("error text = %v", err)
	}
	if engine.LocalRef(27) != "L27" {
		t.Fatal(engine.LocalRef(27))
	}
}

func TestRefOf(t *testing.T) {
	if got := engine.RefOf(27, 0); got != "L27" {
		t.Errorf("engine.RefOf(27,0) = %q", got)
	}
	if got := engine.RefOf(21, 256); got != "#256" {
		t.Errorf("engine.RefOf(21,256) = %q", got)
	}
}
