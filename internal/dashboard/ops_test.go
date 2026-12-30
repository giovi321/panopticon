package dashboard

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func ip(n int) *int { return &n }

func TestDocsCoverEveryTypeAndExamplesValidate(t *testing.T) {
	if len(Docs()) != len(CardTypes) {
		t.Fatalf("docs %d, types %d", len(Docs()), len(CardTypes))
	}
	for _, d := range Docs() {
		spec := CardTypes[d.Type]
		if d.MinW != spec.MinW || d.MinH != spec.MinH || d.MaxH != spec.MaxH || d.MaxW != Columns {
			t.Errorf("%s: limits %+v vs %+v", d.Type, d, spec)
		}
		l := Layout{Cards: []Card{d.Example}}
		if err := l.Validate(); err != nil {
			t.Errorf("%s: example is refused: %v", d.Type, err)
		}
		if w := Warnings(l); len(w) > 0 {
			t.Errorf("%s: example has warnings %v", d.Type, w)
		}
		if d.Initial.W < d.MinW || d.Initial.H < d.MinH || d.Initial.H > d.MaxH {
			t.Errorf("%s: initial size %+v outside the limits", d.Type, d.Initial)
		}
	}
}

func TestWarningsNameWhatIsWrong(t *testing.T) {
	l := Layout{Cards: []Card{
		{ID: "a", Type: "stat", X: 0, Y: 0, W: 3, H: 2, Settings: json.RawMessage(`{"metric":"hosts.dwon","colour":"red"}`)},
		{ID: "b", Type: "hosts", X: 3, Y: 0, W: 5, H: 4, Settings: json.RawMessage(`{"sparks":["cpu","gpu"],"note":"yes"}`)},
		{ID: "c", Type: "gauge", X: 0, Y: 4, W: 5, H: 3, Settings: json.RawMessage(`{"gauges":[{"key":"cpu_usage","colour":1}]}`)},
	}}
	got := strings.Join(Warnings(l), "\n")
	for _, want := range []string{`"hosts.dwon" is not one of`, `"colour" is not a setting`, `"gpu" is not one of`, "card b settings.note: expected true or false", `settings.gauges[0]: "colour"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

func TestWarningsTimeSeriesSource(t *testing.T) {
	warnings := func(source string) []string {
		return Warnings(Layout{Cards: []Card{{ID: "a", Type: "timeseries", W: 6, H: 5, Settings: json.RawMessage(`{"source":"` + source + `"}`)}}})
	}
	for _, ok := range []string{"auto", "own", "home_assistant", "openobserve", "ha-main", "o2"} {
		if w := warnings(ok); len(w) != 0 {
			t.Errorf("%s: warnings %v", ok, w)
		}
	}
	for _, bad := range []string{"", "Not Valid", "bad id!"} {
		if w := warnings(bad); len(w) != 1 || !strings.Contains(w[0], "card a settings.source") {
			t.Errorf("%q: warnings %v", bad, w)
		}
	}
}

func TestWithCardPlacesAndNamesCards(t *testing.T) {
	l := Default()
	got, err := l.WithCard(Card{Type: "stat"}, CardPlace{})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Cards) != 3 || len(got.Cards) != 4 {
		t.Fatalf("input changed or card missing: %d %d", len(l.Cards), len(got.Cards))
	}
	c := got.Cards[3]
	if c.ID != "stat" || c.W != 3 || c.H != 2 || c.X != 7 || c.Y != 8 || string(c.Settings) != "{}" {
		t.Fatalf("first free place for stat: %+v", c) // the right column is free under the issues card
	}
	again, err := got.WithCard(Card{Type: "stat"}, CardPlace{W: ip(4), X: ip(8), Y: ip(0)})
	if err == nil {
		t.Fatalf("overlap with issues accepted: %+v", again.Cards[4])
	}
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("error: %v", err)
	}
	two, err := got.WithCard(Card{Type: "stat"}, CardPlace{})
	if err != nil || two.Cards[4].ID != "stat-2" {
		t.Fatalf("second id: %+v %v", two.Cards, err)
	}
	if _, err := l.WithCard(Card{Type: "radar"}, CardPlace{}); err == nil || !strings.Contains(err.Error(), "hosts") {
		t.Fatalf("unknown type: %v", err)
	}
	if _, err := l.WithCard(Card{Type: "stat"}, CardPlace{X: ip(0)}); err == nil {
		t.Fatal("x without y accepted")
	}
	if _, err := l.WithCard(Card{Type: "stat", CSS: "@import url(x)"}, CardPlace{}); err == nil || !strings.Contains(err.Error(), "css") {
		t.Fatalf("card CSS limits: %v", err)
	}
}

func TestWithChangeAndWithoutCard(t *testing.T) {
	l := Default()
	moved, err := l.WithChange("containers", CardChange{Place: CardPlace{W: ip(12)}})
	if err != nil {
		t.Fatal(err)
	}
	if moved.Cards[2].W != 12 || l.Cards[2].W != 7 {
		t.Fatalf("width %d, input %d", moved.Cards[2].W, l.Cards[2].W)
	}
	if _, err := l.WithChange("fleet", CardChange{Place: CardPlace{X: ip(5)}}); err == nil {
		t.Fatal("a move onto the issues card was accepted")
	}
	if _, err := l.WithChange("nope", CardChange{}); err == nil || !strings.Contains(err.Error(), "fleet") {
		t.Fatalf("unknown card: %v", err)
	}
	s := json.RawMessage(`{"title":"Hosts"}`)
	css := ":scope { outline: 1px solid red }"
	upd, err := l.WithChange("fleet", CardChange{Settings: &s, CSS: &css})
	if err != nil || upd.Cards[1].CSS != css || string(upd.Cards[1].Settings) != `{"title":"Hosts"}` {
		t.Fatalf("update: %+v %v", upd.Cards[1], err)
	}
	bad := "a { background: url(https://x.example/a.png) }"
	if _, err := l.WithChange("fleet", CardChange{CSS: &bad}); err == nil {
		t.Fatal("external url accepted")
	}
	rm, err := l.WithoutCard("fleet")
	if err != nil || len(rm.Cards) != 2 || len(l.Cards) != 3 {
		t.Fatalf("remove: %d %d %v", len(rm.Cards), len(l.Cards), err)
	}
	if _, err := l.WithoutCard("nope"); err == nil {
		t.Fatal("removed a card that does not exist")
	}
}
