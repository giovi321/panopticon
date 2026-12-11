package haclient

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"
)

// Text is a field Home Assistant documents as text but does not guarantee
// to be one: an integration may store a number, a bool or null there. It
// accepts any of them; an object or a list is still an error.
type Text string

// UnmarshalJSON reads a string, number, bool or null. Numbers keep their
// precision and lose a trailing ".0"; bools read "true" or "false"; null
// reads as empty.
func (t *Text) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		*t = ""
		return nil
	}
	switch b[0] {
	case 'n':
		if string(b) != "null" {
			return fmt.Errorf("haclient: unexpected %q where text was expected", b)
		}
		*t = ""
	case '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*t = Text(s)
	case 't', 'f':
		var v bool
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*t = Text(strconv.FormatBool(v))
	case '{', '[':
		return fmt.Errorf("haclient: unexpected %s where text was expected", map[byte]string{'{': "object", '[': "list"}[b[0]])
	default:
		var n json.Number
		if err := json.Unmarshal(b, &n); err != nil {
			return err
		}
		*t = Text(numberText(string(n)))
	}
	return nil
}

// numberText renders a JSON number literal as text: an integer literal
// as written, anything else through float64 without a trailing ".0".
func numberText(lit string) string {
	if !bytes.ContainsAny([]byte(lit), ".eE") {
		return lit
	}
	f, err := strconv.ParseFloat(lit, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return lit
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// TextOf renders a decoded JSON value the way Text does: strings as they
// are, numbers without a trailing ".0", bools as "true" or "false", null
// and anything else (objects, lists) as empty.
func TextOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return ""
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return numberText(string(x))
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

// AttrText is the text of a state attribute, empty when it is missing.
func AttrText(attrs map[string]any, key string) string { return TextOf(attrs[key]) }

// looseTime reads a timestamp; anything unreadable is the zero time.
func looseTime(t Text) time.Time {
	if t == "" {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339Nano, string(t))
	if err != nil {
		return time.Time{}
	}
	return at
}

// Skipped counts the entries of one list that could not be read.
type Skipped struct {
	Count int
	Total int
	First error
}

// DecodeList reads a JSON list entry by entry. An entry that does not
// decode is left out and counted; the rest are kept. Only a value that is
// not a list at all is an error.
func DecodeList[T any](raw []byte) ([]T, Skipped, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, Skipped{}, err
	}
	out := make([]T, 0, len(entries))
	sk := Skipped{Total: len(entries)}
	for i, e := range entries {
		var v T
		if err := json.Unmarshal(e, &v); err != nil {
			if sk.Count == 0 {
				sk.First = fmt.Errorf("entry %d: %w", i, err)
			}
			sk.Count++
			continue
		}
		out = append(out, v)
	}
	return out, sk, nil
}

// UnmarshalJSON reads a registry entry with loosely typed text fields.
func (e *Entity) UnmarshalJSON(b []byte) error {
	var w struct {
		EntityID            Text `json:"entity_id"`
		UniqueID            Text `json:"unique_id"`
		Platform            Text `json:"platform"`
		DeviceID            Text `json:"device_id"`
		AreaID              Text `json:"area_id"`
		Name                Text `json:"name"`
		OriginalName        Text `json:"original_name"`
		DeviceClass         Text `json:"device_class"`
		OriginalDeviceClass Text `json:"original_device_class"`
		DisabledBy          Text `json:"disabled_by"`
		HiddenBy            Text `json:"hidden_by"`
		EntityCategory      Text `json:"entity_category"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*e = Entity{EntityID: string(w.EntityID), UniqueID: string(w.UniqueID), Platform: string(w.Platform),
		DeviceID: string(w.DeviceID), AreaID: string(w.AreaID), Name: string(w.Name), OriginalName: string(w.OriginalName),
		DeviceClass: string(w.DeviceClass), OriginalDeviceClass: string(w.OriginalDeviceClass),
		DisabledBy: string(w.DisabledBy), HiddenBy: string(w.HiddenBy), EntityCategory: string(w.EntityCategory)}
	return nil
}

// UnmarshalJSON reads a device entry with loosely typed text fields.
func (d *Device) UnmarshalJSON(b []byte) error {
	var w struct {
		ID           Text              `json:"id"`
		Name         Text              `json:"name"`
		NameByUser   Text              `json:"name_by_user"`
		AreaID       Text              `json:"area_id"`
		Manufacturer Text              `json:"manufacturer"`
		Model        Text              `json:"model"`
		EntryType    Text              `json:"entry_type"`
		ViaDeviceID  Text              `json:"via_device_id"`
		DisabledBy   Text              `json:"disabled_by"`
		Identifiers  []json.RawMessage `json:"identifiers"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*d = Device{ID: string(w.ID), Name: string(w.Name), NameByUser: string(w.NameByUser), AreaID: string(w.AreaID),
		Manufacturer: string(w.Manufacturer), Model: string(w.Model), EntryType: string(w.EntryType),
		ViaDeviceID: string(w.ViaDeviceID), DisabledBy: string(w.DisabledBy), Identifiers: w.Identifiers}
	return nil
}

// UnmarshalJSON reads an area entry with loosely typed text fields.
func (a *Area) UnmarshalJSON(b []byte) error {
	var w struct {
		AreaID Text `json:"area_id"`
		Name   Text `json:"name"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*a = Area{AreaID: string(w.AreaID), Name: string(w.Name)}
	return nil
}

// UnmarshalJSON reads a state with a loosely typed state and times. An
// unreadable time is the zero time rather than an error.
func (s *State) UnmarshalJSON(b []byte) error {
	var w struct {
		EntityID     Text           `json:"entity_id"`
		State        Text           `json:"state"`
		Attributes   map[string]any `json:"attributes"`
		LastChanged  Text           `json:"last_changed"`
		LastUpdated  Text           `json:"last_updated"`
		LastReported Text           `json:"last_reported"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*s = State{EntityID: string(w.EntityID), State: string(w.State), Attributes: w.Attributes,
		LastChanged: looseTime(w.LastChanged), LastUpdated: looseTime(w.LastUpdated), LastReported: looseTime(w.LastReported)}
	return nil
}
