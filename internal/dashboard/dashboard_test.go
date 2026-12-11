package dashboard

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCheckCSSAllows(t *testing.T) {
	for _, css := range []string{
		"",
		":scope { outline: 1px solid red }",
		"h2 { color: var(--blaze); } .finger-tip { opacity: .5 }",
		`:scope { background: url(/favicon.svg) no-repeat }`,
		`:scope { background: url("./assets/x.png") }`,
		`:scope { background: url('data:image/svg+xml;utf8,<svg/>') }`,
		"/* a comment with url(https://x) inside */ :scope { color: red }",
		`:scope::after { content: "a } b" }`,
		"@media (max-width: 40rem) { :scope { display: none } }",
	} {
		if err := CheckCSS(css, MaxCardCSS); err != nil {
			t.Errorf("%q refused: %v", css, err)
		}
	}
}

func TestCheckCSSRefuses(t *testing.T) {
	cases := map[string]string{
		"@import url(/x.css);": "@import",
		`@IMPORT "x.css";`:     "@import",
		"@charset 'utf-8';":    "@charset",
		":scope { background: url(https://evil.example/x.png) }": "outside",
		":scope { background: url( 'http://evil.example' ) }":    "outside",
		":scope { background: url(//evil.example/x.png) }":       "outside",
		`:scope { background: url("javascript:alert(1)") }`:      "javascript:",
		":scope { width: expression(alert(1)) }":                 "expression(",
		":scope { background: image-set('https://x' 1x) }":       "image-set()",
		":scope { background: -webkit-image-set('x' 1x) }":       "-webkit-image-set()",
		"} body { display: none } :scope {":                      "closes more",
		":scope { color: red":                                    "not closed",
		"/* open comment":                                        "comment",
		`:scope::after { content: "x }`:                          "string",
		`:scope { background: u\72l(https://x) }`:                "backslash",
		"</style><script>alert(1)</script>":                      "</style",
		":scope { behavior: url(x.htc) }":                        "behavior:",
		":scope { -moz-binding: url(x) }":                        "-moz-binding",
		":scope { background: url(x }":                           "",
	}
	for css, want := range cases {
		err := CheckCSS(css, MaxCardCSS)
		if err == nil {
			t.Errorf("%q allowed", css)
			continue
		}
		if want != "" && !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %q does not mention %q", css, err, want)
		}
	}
	if err := CheckCSS(strings.Repeat("a", MaxCardCSS+1), MaxCardCSS); err == nil {
		t.Error("oversized css allowed")
	}
}

func TestDefaultIsValid(t *testing.T) {
	l := Default()
	if err := l.Validate(); err != nil {
		t.Fatal(err)
	}
	if l.Cards[0].Type != "issues" || l.Cards[1].Type != "hosts" || l.Cards[1].X != 0 || l.Cards[0].X != 7 {
		t.Fatalf("default layout %+v", l.Cards)
	}
}

func TestValidateRefuses(t *testing.T) {
	base := func() Layout { return Default() }
	cases := map[string]func(*Layout){
		"type":      func(l *Layout) { l.Cards[0].Type = "radar" },
		"id":        func(l *Layout) { l.Cards[0].ID = "Bad ID" },
		"twice":     func(l *Layout) { l.Cards[1].ID = l.Cards[0].ID },
		"fit":       func(l *Layout) { l.Cards[0].X = 8 },
		"width":     func(l *Layout) { l.Cards[1].W = 2; l.Cards[1].X = 0 },
		"height":    func(l *Layout) { l.Cards[0].H = 1 },
		"overlap":   func(l *Layout) { l.Cards[1].W = 8 },
		"settings":  func(l *Layout) { l.Cards[0].Settings = json.RawMessage(`[1]`) },
		"card css":  func(l *Layout) { l.Cards[0].CSS = "@import url(x)" },
		"board css": func(l *Layout) { l.CSS = "} html { display: none" },
		"version":   func(l *Layout) { l.Version = 2 },
		"negative":  func(l *Layout) { l.Cards[0].Y = -1 },
		"rows":      func(l *Layout) { l.Cards[0].Y = MaxRows },
	}
	for name, mut := range cases {
		l := base()
		mut(&l)
		if err := l.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err %v", name, err)
		}
	}
}

func TestParseNormalises(t *testing.T) {
	l, err := Parse([]byte(`{"cards":[{"id":"a","type":"stat","x":0,"y":0,"w":3,"h":2}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if l.Version != 1 || string(l.Cards[0].Settings) != "{}" {
		t.Fatalf("%+v", l)
	}
	if _, err := Parse([]byte(`{"cards":[],"extra":1}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown field: %v", err)
	}
	// Cards side by side and stacked do not overlap.
	if _, err := Parse([]byte(`{"cards":[{"id":"a","type":"stat","x":0,"y":0,"w":3,"h":2},{"id":"b","type":"stat","x":3,"y":0,"w":3,"h":2},{"id":"c","type":"stat","x":0,"y":2,"w":3,"h":2}]}`)); err != nil {
		t.Fatal(err)
	}
}

// Every card type added with the gauge, time series and mini map cards has
// its own size limits: the smallest size and the tallest are accepted, one
// less or one more is refused.
func TestNewCardTypeLimits(t *testing.T) {
	want := map[string]Spec{
		"gauge":      {MinW: 2, MinH: 2, MaxH: 8},
		"timeseries": {MinW: 3, MinH: 3, MaxH: 12},
		"minimap":    {MinW: 4, MinH: 3, MaxH: 16},
	}
	card := func(typ string, w, h int) Layout {
		return Layout{Cards: []Card{{ID: "c", Type: typ, W: w, H: h, Settings: json.RawMessage(`{"node":"orion","unknown":1}`)}}}
	}
	for typ, spec := range want {
		if CardTypes[typ] != spec {
			t.Errorf("%s: limits %+v, want %+v", typ, CardTypes[typ], spec)
		}
		for _, ok := range []Layout{card(typ, spec.MinW, spec.MinH), card(typ, Columns, spec.MaxH)} {
			if err := ok.Validate(); err != nil {
				t.Errorf("%s %dx%d refused: %v", typ, ok.Cards[0].W, ok.Cards[0].H, err)
			}
		}
		for _, bad := range []Layout{card(typ, spec.MinW-1, spec.MinH), card(typ, spec.MinW, spec.MinH-1), card(typ, spec.MinW, spec.MaxH+1)} {
			if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
				t.Errorf("%s %dx%d allowed", typ, bad.Cards[0].W, bad.Cards[0].H)
			}
		}
	}
}

func TestStorageCardValidates(t *testing.T) {
	card := func(w int) Layout {
		return Layout{Version: 1, Cards: []Card{{ID: "storage", Type: "storage", W: w, H: 8, Settings: json.RawMessage(`{"host":"host1"}`)}}}
	}
	if l := card(7); l.Validate() != nil {
		t.Fatalf("storage card refused: %v", l.Validate())
	}
	if l := card(3); !errors.Is(l.Validate(), ErrInvalid) {
		t.Fatalf("width 3 accepted: %v", l.Validate())
	}
}

func TestGaugeCardPerGaugeNodes(t *testing.T) {
	settings := `{"gauges": [{"node": "a", "key": "cpu_usage"}, {"node": "b", "key": "cpu_usage"}, {"node": "a", "key": "k1"}, {"node": "a", "key": "k2"}, {"node": "a", "key": "k3"}, {"node": "a", "key": "k4"}, {"node": "a", "key": "k5"}]}`
	l := Layout{Version: 1, Cards: []Card{{ID: "g", Type: "gauge", W: 5, H: 3, Settings: json.RawMessage(settings)}}}
	if err := l.Validate(); err != nil {
		t.Fatalf("refused: %v", err)
	}
	if w := Warnings(l); len(w) != 0 {
		t.Fatalf("warnings: %v", w)
	}
}
