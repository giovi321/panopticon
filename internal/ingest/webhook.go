package ingest

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// Webhook serves POST /api/ingest. Each sender has its own bearer token; the
// sender's name becomes the item source, "webhook:<name>".
//
// Body: one object or an array of up to 1000:
//
//	{"node": "egret", "key": "openobserve/ingest_lag", "value": 42,
//	 "unit": "s", "name": "Ingest lag", "at": "2026-12-07T10:00:00Z"}
//
// Two optional markers feed the outage logic (PLAN A5):
//
//	"kind": "delivery_failure", "status": 503
//	    the value reports a failed delivery. With status 0 (HTTP 000), 502,
//	    503 or 504, or no status, the item is marked delivery_failure and its
//	    raises wait out the boot grace of its node and of the nodes it depends
//	    on. Any other status (403, 404: configuration faults) leaves it
//	    unmarked, so it pages at once.
//	"nodes": ["petrel", "tern"]
//	    the alert names these nodes (mixed alerts): it folds only when every
//	    one of them is down, and opens with a note naming the down ones when
//	    only some are.
type Webhook struct {
	Tokens map[string]string // token -> sender name
	State  *state.State
	Now    func() time.Time

	// live replaces Tokens once SetTokens has been called.
	live atomic.Pointer[map[string]string]
}

func (h *Webhook) tokens() map[string]string {
	if m := h.live.Load(); m != nil {
		return *m
	}
	return h.Tokens
}

// SetTokens replaces the senders (token -> sender name) while the webhook
// serves. The map is copied.
func (h *Webhook) SetTokens(m map[string]string) {
	c := make(map[string]string, len(m))
	for t, name := range m {
		c[t] = name
	}
	h.live.Store(&c)
}

// HasSenders reports whether any sender is configured. Without one the
// endpoint does not exist.
func (h *Webhook) HasSenders() bool { return len(h.tokens()) > 0 }

const maxEntries = 1000

type entry struct {
	Node  string          `json:"node"`
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
	Unit  string          `json:"unit"`
	Name  string          `json:"name"`
	At    string          `json:"at"`
	// Kind "delivery_failure" with an optional HTTP Status marks a failed
	// delivery; Nodes lists the nodes the alert names.
	Kind   string   `json:"kind"`
	Status *int     `json:"status"`
	Nodes  []string `json:"nodes"`
}

// KindDeliveryFailure is the entry kind of a failed delivery.
const KindDeliveryFailure = "delivery_failure"

// graceStatus are the HTTP statuses of a delivery failure that the boot
// grace holds: 000 (no answer), 502, 503 and 504. 403 and 404 are
// configuration faults and page at once.
var graceStatus = map[int]bool{0: true, 502: true, 503: true, 504: true}

const maxNodes = 32

// marks returns the item class and the named nodes of an entry.
func (e entry) marks() (string, []string, error) {
	class := ""
	switch e.Kind {
	case "":
		if e.Status != nil {
			return "", nil, fmt.Errorf("status needs kind %q", KindDeliveryFailure)
		}
	case KindDeliveryFailure:
		if e.Status == nil || graceStatus[*e.Status] {
			class = state.ClassDeliveryFailure
		} else if *e.Status < 0 || *e.Status > 999 {
			return "", nil, fmt.Errorf("status must be an HTTP status, 0 for no answer")
		}
	default:
		return "", nil, fmt.Errorf("kind %q: only %q is known", e.Kind, KindDeliveryFailure)
	}
	if len(e.Nodes) > maxNodes {
		return "", nil, fmt.Errorf("nodes: at most %d", maxNodes)
	}
	var nodes []string
	seen := map[string]bool{}
	for _, n := range e.Nodes {
		if !validID(n, false) {
			return "", nil, fmt.Errorf("nodes: %q must be 1 to 200 characters without spaces or slashes", n)
		}
		if !seen[n] {
			seen[n] = true
			nodes = append(nodes, n)
		}
	}
	return class, nodes, nil
}

// Sender returns the name of the sender whose bearer token the request
// carries.
func (h *Webhook) Sender(r *http.Request) (string, bool) { return h.sender(r) }

func (h *Webhook) sender(r *http.Request) (string, bool) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || tok == "" {
		return "", false
	}
	found := ""
	for t, name := range h.tokens() {
		if subtle.ConstantTimeCompare([]byte(t), []byte(tok)) == 1 {
			found = name
		}
	}
	return found, found != ""
}

func (h *Webhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.HasSenders() {
		http.NotFound(w, r)
		return
	}
	sender, ok := h.sender(r)
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="panopticon"`)
		httpError(w, http.StatusUnauthorized, "missing or unknown bearer token")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		httpError(w, http.StatusRequestEntityTooLarge, "body larger than 1 MiB")
		return
	}
	var entries []entry
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		err = json.Unmarshal(trimmed, &entries)
	} else {
		var e entry
		err = json.Unmarshal(trimmed, &e)
		entries = []entry{e}
	}
	if err != nil {
		httpError(w, http.StatusBadRequest, "body is not a JSON object or array: "+err.Error())
		return
	}
	if len(entries) == 0 || len(entries) > maxEntries {
		httpError(w, http.StatusBadRequest, fmt.Sprintf("send between 1 and %d entries", maxEntries))
		return
	}
	now := h.Now()
	obs := make([]state.Observation, 0, len(entries))
	type mark struct {
		class string
		nodes []string
	}
	marks := make([]mark, 0, len(entries))
	for i, e := range entries {
		o, err := e.observation(now)
		if err != nil {
			httpError(w, http.StatusBadRequest, fmt.Sprintf("entry %d: %s", i, err))
			return
		}
		class, nodes, err := e.marks()
		if err != nil {
			httpError(w, http.StatusBadRequest, fmt.Sprintf("entry %d: %s", i, err))
			return
		}
		o.Source = "webhook:" + sender
		obs = append(obs, o)
		marks = append(marks, mark{class, nodes})
	}
	for i, o := range obs {
		h.State.EnsureNode(o.Node, "", o.Source)
		if entries[i].Name != "" || entries[i].Unit != "" {
			h.State.SetItemMeta(o.Node, o.Key, o.Source, state.Meta{Name: entries[i].Name, Unit: entries[i].Unit, Kind: o.Kind})
		}
		// Marks first, so the evaluation the observation triggers sees them.
		h.State.SetItemMarks(o.Node, o.Key, o.Source, marks[i].class, marks[i].nodes)
		h.State.Observe(o)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	fmt.Fprintf(w, `{"accepted":%d}`+"\n", len(obs))
}

func validID(s string, slash bool) bool {
	if s == "" || len(s) > 200 {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f || (!slash && r == '/') {
			return false
		}
	}
	return true
}

func (e entry) observation(now time.Time) (state.Observation, error) {
	if !validID(e.Node, false) {
		return state.Observation{}, fmt.Errorf("node must be 1 to 200 characters without spaces or slashes")
	}
	if !validID(e.Key, true) {
		return state.Observation{}, fmt.Errorf("key must be 1 to 200 characters without spaces")
	}
	o := state.Observation{Node: e.Node, Key: e.Key, At: now}
	v := bytes.TrimSpace(e.Value)
	switch {
	case len(v) == 0 || string(v) == "null":
		return o, fmt.Errorf("value is required")
	case v[0] == '"':
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return o, fmt.Errorf("value: %w", err)
		}
		o.Raw = s
	case string(v) == "true" || string(v) == "false":
		o.Raw, o.Kind = string(v), state.KindBool
	default:
		f, err := strconv.ParseFloat(string(v), 64)
		if err != nil {
			return o, fmt.Errorf("value must be a number, a string or a bool")
		}
		o.Raw, o.Kind = strconv.FormatFloat(f, 'f', -1, 64), state.KindNumber
	}
	if e.At != "" {
		t, err := time.Parse(time.RFC3339, e.At)
		if err != nil {
			return o, fmt.Errorf("at must be RFC 3339, for example 2026-12-07T10:00:00Z")
		}
		if t.After(now.Add(5 * time.Minute)) {
			return o, fmt.Errorf("at is more than 5 minutes in the future")
		}
		o.At = t
	}
	return o, nil
}

func httpError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
