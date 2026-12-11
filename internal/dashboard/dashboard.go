// Package dashboard holds the Status dashboard layout: its cards on a
// 12-column grid, the default layout, validation and the CSS rules for card
// customisation (DECISIONS 2026-12-08).
package dashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ErrInvalid marks a layout the API refuses with 400.
var ErrInvalid = errors.New("invalid dashboard")

// Grid size and limits.
const (
	Columns     = 12
	MaxRows     = 400 // y + h never goes past this
	MaxCards    = 48
	MaxSettings = 4 << 10  // bytes of one card's settings JSON
	MaxCardCSS  = 4 << 10  // bytes of one card's CSS
	MaxBoardCSS = 16 << 10 // bytes of the dashboard-wide CSS
	MaxNameLen  = 60
)

// HomeID is the first page, created by the migration. It cannot be deleted
// and starts with the default layout; other pages start empty.
const HomeID = "home"

// Card is one card on the grid. X and W count columns (0 to 11, 1 to 12),
// Y and H count rows from the top. Settings belong to the card type; CSS is
// scoped to the card by the browser.
type Card struct {
	ID       string          `json:"id"`
	Type     string          `json:"type"`
	X        int             `json:"x"`
	Y        int             `json:"y"`
	W        int             `json:"w"`
	H        int             `json:"h"`
	Settings json.RawMessage `json:"settings"`
	CSS      string          `json:"css"`
}

// Layout is a dashboard's cards and its dashboard-wide CSS. The order of
// Cards is the reading order on a phone.
type Layout struct {
	Version int    `json:"version"`
	Cards   []Card `json:"cards"`
	CSS     string `json:"css"`
}

// Spec is what the server knows of a card type: its size limits. The web
// registry (web/src/dashboard/registry.tsx) holds the rest; a new card type
// is added in both places.
type Spec struct {
	MinW, MinH, MaxH int
}

// CardTypes lists every card type the server accepts.
var CardTypes = map[string]Spec{
	"hosts":        {MinW: 4, MinH: 3, MaxH: 40},
	"issues":       {MinW: 3, MinH: 3, MaxH: 40},
	"stat":         {MinW: 2, MinH: 2, MaxH: 6},
	"figures":      {MinW: 3, MinH: 1, MaxH: 3},
	"estate-light": {MinW: 2, MinH: 2, MaxH: 12},
	"containers":   {MinW: 4, MinH: 3, MaxH: 40},
	"disks":        {MinW: 4, MinH: 3, MaxH: 40},
	"storage":      {MinW: 4, MinH: 3, MaxH: 40},
	"gauge":        {MinW: 2, MinH: 2, MaxH: 8},
	"timeseries":   {MinW: 3, MinH: 3, MaxH: 12},
	"minimap":      {MinW: 4, MinH: 3, MaxH: 16},
}

var cardID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// Default is the layout of a dashboard nobody has edited: today's Status
// screen, the fleet table on the left (7 columns) and the issues on the
// right (5), with the containers under the fleet table. Issues come first
// in the list, so a phone shows them first.
func Default() Layout {
	return Layout{Version: 1, Cards: []Card{
		{ID: "issues", Type: "issues", X: 7, Y: 0, W: 5, H: 8, Settings: json.RawMessage(`{}`)},
		{ID: "fleet", Type: "hosts", X: 0, Y: 0, W: 7, H: 8, Settings: json.RawMessage(`{}`)},
		{ID: "containers", Type: "containers", X: 0, Y: 8, W: 7, H: 10, Settings: json.RawMessage(`{}`)},
	}}
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Parse reads a layout body and validates it.
func Parse(body []byte) (Layout, error) {
	var l Layout
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return Layout{}, invalid("layout: %v", err)
	}
	if err := l.Validate(); err != nil {
		return Layout{}, err
	}
	return l, nil
}

// Validate checks the grid, the sizes, the card types, the settings and the
// CSS. It normalises an empty settings value to {} and a zero version to 1.
func (l *Layout) Validate() error {
	if l.Version == 0 {
		l.Version = 1
	}
	if l.Version != 1 {
		return invalid("version %d is not known; use 1", l.Version)
	}
	if len(l.Cards) > MaxCards {
		return invalid("%d cards; at most %d", len(l.Cards), MaxCards)
	}
	if l.Cards == nil {
		l.Cards = []Card{}
	}
	seen := map[string]bool{}
	for i := range l.Cards {
		c := &l.Cards[i]
		if !cardID.MatchString(c.ID) {
			return invalid("card %d: id %q must be 1 to 40 lowercase letters, digits or dashes", i+1, c.ID)
		}
		if seen[c.ID] {
			return invalid("card %s: id used twice", c.ID)
		}
		seen[c.ID] = true
		spec, ok := CardTypes[c.Type]
		if !ok {
			return invalid("card %s: type %q is not known", c.ID, c.Type)
		}
		if c.X < 0 || c.Y < 0 {
			return invalid("card %s: x and y must be 0 or more", c.ID)
		}
		if c.W < spec.MinW || c.X+c.W > Columns {
			return invalid("card %s: width %d at column %d does not fit; a %s card is %d to %d columns wide", c.ID, c.W, c.X, c.Type, spec.MinW, Columns)
		}
		if c.H < spec.MinH || c.H > spec.MaxH {
			return invalid("card %s: height %d; a %s card is %d to %d rows high", c.ID, c.H, c.Type, spec.MinH, spec.MaxH)
		}
		if c.Y+c.H > MaxRows {
			return invalid("card %s: ends below row %d", c.ID, MaxRows)
		}
		if len(bytes.TrimSpace(c.Settings)) == 0 || string(bytes.TrimSpace(c.Settings)) == "null" {
			c.Settings = json.RawMessage(`{}`)
		}
		if len(c.Settings) > MaxSettings {
			return invalid("card %s: settings are %d bytes; at most %d", c.ID, len(c.Settings), MaxSettings)
		}
		var obj map[string]any
		if err := json.Unmarshal(c.Settings, &obj); err != nil {
			return invalid("card %s: settings must be a JSON object", c.ID)
		}
		if err := CheckCSS(c.CSS, MaxCardCSS); err != nil {
			return invalid("card %s: css: %v", c.ID, err)
		}
	}
	if a, b, ok := overlap(l.Cards); ok {
		return invalid("cards %s and %s overlap", a, b)
	}
	if err := CheckCSS(l.CSS, MaxBoardCSS); err != nil {
		return invalid("dashboard css: %v", err)
	}
	return nil
}

func overlap(cs []Card) (string, string, bool) {
	sorted := append([]Card(nil), cs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Y < sorted[j].Y })
	for i := range sorted {
		for j := i + 1; j < len(sorted); j++ {
			a, b := sorted[i], sorted[j]
			if b.Y >= a.Y+a.H {
				break
			}
			if a.X < b.X+b.W && b.X < a.X+a.W {
				return a.ID, b.ID, true
			}
		}
	}
	return "", "", false
}

// CheckName checks a dashboard name.
func CheckName(name string) error {
	if strings.TrimSpace(name) == "" || len([]rune(name)) > MaxNameLen {
		return invalid("name must be 1 to %d characters", MaxNameLen)
	}
	return nil
}
