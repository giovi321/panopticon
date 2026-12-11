package dashboard

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Single-card edits on a layout, for the MCP tools. Each returns a changed
// copy and leaves its input alone; the caller validates and stores it.

func (l Layout) clone() Layout {
	c := l
	c.Cards = append([]Card(nil), l.Cards...)
	return c
}

func (l Layout) index(id string) int {
	for i, c := range l.Cards {
		if c.ID == id {
			return i
		}
	}
	return -1
}

// CardPlace is a card's place on the grid; nil fields are left as they are
// (or, for a new card, chosen).
type CardPlace struct {
	X, Y, W, H *int
}

// FirstFree is the first place, top to bottom then left to right, where a
// card of this size fits among the cards.
func FirstFree(cards []Card, w, h int) (x, y int) {
	for y = 0; y < MaxRows; y++ {
		for x = 0; x+w <= Columns; x++ {
			free := true
			for _, c := range cards {
				if x < c.X+c.W && c.X < x+w && y < c.Y+c.H && c.Y < y+h {
					free = false
					break
				}
			}
			if free {
				return x, y
			}
		}
	}
	bottom := 0
	for _, c := range cards {
		if c.Y+c.H > bottom {
			bottom = c.Y + c.H
		}
	}
	return 0, bottom
}

// NewID is a free card id for the type: the type name, then name-2, name-3.
func NewID(cards []Card, typ string) string {
	base := strings.Trim(strings.ToLower(typ), "-")
	if base == "" {
		base = "card"
	}
	used := map[string]bool{}
	for _, c := range cards {
		used[c.ID] = true
	}
	if !used[base] {
		return base
	}
	for n := 2; ; n++ {
		if id := fmt.Sprintf("%s-%d", base, n); !used[id] {
			return id
		}
	}
}

// WithCard returns the layout with one card added at the end of the reading
// order. An empty id takes a free one; a place left out takes the type's
// initial size and the first free place. The result is validated.
func (l Layout) WithCard(c Card, p CardPlace) (Layout, error) {
	doc, ok := DocOf(c.Type)
	if !ok {
		return Layout{}, invalid("card type %q is not known; the types are %s", c.Type, strings.Join(typeNames(), ", "))
	}
	out := l.clone()
	if c.ID == "" {
		c.ID = NewID(out.Cards, c.Type)
	}
	c.W, c.H = doc.Initial.W, doc.Initial.H
	if p.W != nil {
		c.W = *p.W
	}
	if p.H != nil {
		c.H = *p.H
	}
	if p.X != nil || p.Y != nil {
		if p.X == nil || p.Y == nil {
			return Layout{}, invalid("give both x and y, or neither to take the first free place")
		}
		c.X, c.Y = *p.X, *p.Y
	} else {
		c.X, c.Y = FirstFree(out.Cards, c.W, c.H)
	}
	out.Cards = append(out.Cards, c)
	if err := out.Validate(); err != nil {
		return Layout{}, err
	}
	return out, nil
}

// CardChange is what update_card may change; nil fields stay as they are.
type CardChange struct {
	Place    CardPlace
	Settings *json.RawMessage
	CSS      *string
}

// WithChange returns the layout with the card changed. The result is
// validated: a move onto another card is refused, not pushed aside.
func (l Layout) WithChange(id string, ch CardChange) (Layout, error) {
	i := l.index(id)
	if i < 0 {
		return Layout{}, invalid("no card %q; the cards are %s", id, strings.Join(l.ids(), ", "))
	}
	out := l.clone()
	c := &out.Cards[i]
	if ch.Place.X != nil {
		c.X = *ch.Place.X
	}
	if ch.Place.Y != nil {
		c.Y = *ch.Place.Y
	}
	if ch.Place.W != nil {
		c.W = *ch.Place.W
	}
	if ch.Place.H != nil {
		c.H = *ch.Place.H
	}
	if ch.Settings != nil {
		c.Settings = *ch.Settings
	}
	if ch.CSS != nil {
		c.CSS = *ch.CSS
	}
	if err := out.Validate(); err != nil {
		return Layout{}, err
	}
	return out, nil
}

// WithoutCard returns the layout without the card.
func (l Layout) WithoutCard(id string) (Layout, error) {
	i := l.index(id)
	if i < 0 {
		return Layout{}, invalid("no card %q; the cards are %s", id, strings.Join(l.ids(), ", "))
	}
	out := l.clone()
	out.Cards = append(out.Cards[:i], out.Cards[i+1:]...)
	return out, nil
}

func (l Layout) ids() []string {
	out := make([]string, 0, len(l.Cards))
	for _, c := range l.Cards {
		out = append(out, c.ID)
	}
	if len(out) == 0 {
		return []string{"(none)"}
	}
	return out
}

func typeNames() []string {
	var out []string
	for _, d := range cardDocs {
		out = append(out, d.Type)
	}
	return out
}
