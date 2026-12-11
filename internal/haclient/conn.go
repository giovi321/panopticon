package haclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// maxQueued is how many events may wait for the reader of Events. A
// consumer that falls further behind loses the connection, so it starts
// again from a fresh snapshot instead of growing without bound.
const maxQueued = 20000

// Message is one websocket message from Home Assistant.
type Message struct {
	ID        int             `json:"id,omitempty"`
	Type      string          `json:"type"`
	Success   *bool           `json:"success,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Event     json.RawMessage `json:"event,omitempty"`
	Error     *Error          `json:"error,omitempty"`
	HAVersion string          `json:"ha_version,omitempty"`
	Message   string          `json:"message,omitempty"`
}

// Event is one event of a subscription.
type Event struct {
	// Sub is the id of the subscribe command.
	Sub  int
	Data json.RawMessage
}

// Conn is an authenticated websocket. A reader goroutine routes results
// to their command and events to Events; it never blocks on a slow
// consumer of Events.
type Conn struct {
	ws      *websocket.Conn
	version string
	redact  func(error) error
	timeout time.Duration
	log     *slog.Logger

	wmu sync.Mutex

	mu      sync.Mutex
	next    int
	pending map[int]chan Message
	subs    map[int]bool
	queue   []Event
	err     error

	signal chan struct{}
	events chan Event
	done   chan struct{}
	once   sync.Once
}

func newConn(ws *websocket.Conn, version string, redact func(error) error, timeout time.Duration, log *slog.Logger) *Conn {
	if log == nil {
		log = slog.Default()
	}
	c := &Conn{ws: ws, version: version, redact: redact, timeout: timeout, log: log, pending: map[int]chan Message{}, subs: map[int]bool{},
		signal: make(chan struct{}, 1), events: make(chan Event), done: make(chan struct{})}
	go c.read()
	go c.pump()
	return c
}

// Version is Home Assistant's version from auth_ok.
func (c *Conn) Version() string { return c.version }

// Events delivers subscription events in order.
func (c *Conn) Events() <-chan Event { return c.events }

// Done is closed when the connection ends.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Err says why the connection ended.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close ends the connection.
func (c *Conn) Close() error {
	c.stop(errors.New("closed"))
	return nil
}

func (c *Conn) stop(err error) {
	c.once.Do(func() {
		c.mu.Lock()
		c.err = c.redact(err)
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
		c.mu.Unlock()
		c.ws.Close()
		close(c.done)
	})
}

func (c *Conn) read() {
	for {
		_, data, err := c.ws.ReadMessage()
		if err != nil {
			if errors.Is(err, websocket.ErrReadLimit) {
				err = errors.New("a message was larger than the size limit")
			}
			c.stop(fmt.Errorf("home assistant websocket: %w", err))
			return
		}
		var msgs []Message
		if t := bytes.TrimSpace(data); len(t) > 0 && t[0] == '[' {
			err = json.Unmarshal(t, &msgs)
		} else {
			var m Message
			err = json.Unmarshal(t, &m)
			msgs = []Message{m}
		}
		if err != nil {
			c.stop(fmt.Errorf("home assistant websocket: %w", err))
			return
		}
		for _, m := range msgs {
			if !c.route(m) {
				return
			}
		}
	}
}

// route hands one message on; false when the connection ended.
func (c *Conn) route(m Message) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m.Type == "event" {
		if !c.subs[m.ID] {
			return true
		}
		if len(c.queue) >= maxQueued {
			c.mu.Unlock()
			c.stop(errors.New("home assistant websocket: events arrive faster than they are handled"))
			c.mu.Lock()
			return false
		}
		c.queue = append(c.queue, Event{Sub: m.ID, Data: m.Event})
		select {
		case c.signal <- struct{}{}:
		default:
		}
		return true
	}
	if ch, ok := c.pending[m.ID]; ok {
		delete(c.pending, m.ID)
		ch <- m
	}
	return true
}

// pump moves queued events to Events.
func (c *Conn) pump() {
	for {
		c.mu.Lock()
		var ev Event
		have := len(c.queue) > 0
		if have {
			ev = c.queue[0]
			c.queue = c.queue[1:]
		}
		c.mu.Unlock()
		if !have {
			select {
			case <-c.signal:
				continue
			case <-c.done:
				return
			}
		}
		select {
		case c.events <- ev:
		case <-c.done:
			return
		}
	}
}

// send writes a command and returns the channel its answer arrives on.
func (c *Conn) send(typ string, fields map[string]any, sub bool) (int, chan Message, error) {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return 0, nil, err
	}
	c.next++
	id := c.next
	ch := make(chan Message, 1)
	c.pending[id] = ch
	if sub {
		c.subs[id] = true
	}
	c.mu.Unlock()
	msg := map[string]any{"id": id, "type": typ}
	for k, v := range fields {
		msg[k] = v
	}
	c.wmu.Lock()
	c.ws.SetWriteDeadline(time.Now().Add(c.timeout))
	err := c.ws.WriteJSON(msg)
	c.wmu.Unlock()
	if err != nil {
		c.stop(fmt.Errorf("home assistant websocket: %w", err))
		return 0, nil, c.Err()
	}
	return id, ch, nil
}

func (c *Conn) wait(ctx context.Context, id int, ch chan Message) (Message, error) {
	select {
	case m, ok := <-ch:
		if !ok {
			return Message{}, c.Err()
		}
		return m, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return Message{}, ctx.Err()
	}
}

// Call sends a command and waits for its result. A ping's answer is a
// pong, which counts as a success.
func (c *Conn) Call(ctx context.Context, typ string, fields map[string]any) (json.RawMessage, error) {
	id, ch, err := c.send(typ, fields, false)
	if err != nil {
		return nil, err
	}
	m, err := c.wait(ctx, id, ch)
	if err != nil {
		return nil, err
	}
	return result(typ, m)
}

func result(typ string, m Message) (json.RawMessage, error) {
	if m.Type == "pong" {
		return nil, nil
	}
	if m.Success == nil || !*m.Success {
		e := m.Error
		if e == nil {
			e = &Error{Code: "unknown_error", Message: "no reason given"}
		}
		return nil, fmt.Errorf("home assistant %s: %w", typ, e)
	}
	return m.Result, nil
}

// Subscribe sends a subscribe command; its events arrive on Events with
// the returned id.
func (c *Conn) Subscribe(ctx context.Context, typ string, fields map[string]any) (int, error) {
	id, ch, err := c.send(typ, fields, true)
	if err != nil {
		return 0, err
	}
	m, err := c.wait(ctx, id, ch)
	if err == nil {
		_, err = result(typ, m)
	}
	if err != nil {
		c.mu.Lock()
		delete(c.subs, id)
		c.mu.Unlock()
		return 0, err
	}
	return id, nil
}

// Unsubscribe ends a subscription; events still queued for it are
// delivered, later ones dropped.
func (c *Conn) Unsubscribe(ctx context.Context, sub int) error {
	c.mu.Lock()
	delete(c.subs, sub)
	c.mu.Unlock()
	_, err := c.Call(ctx, "unsubscribe_events", map[string]any{"subscription": sub})
	return err
}

// Ping sends a ping and waits for the pong.
func (c *Conn) Ping(ctx context.Context) error {
	_, err := c.Call(ctx, "ping", nil)
	return err
}

// callList runs a command whose result is a list. An entry that cannot be
// read is left out; one warning per call names how many and the first
// error, so one odd entry never fails the whole list.
func callList[T any](ctx context.Context, c *Conn, typ string) ([]T, error) {
	raw, err := c.Call(ctx, typ, nil)
	if err != nil {
		return nil, err
	}
	out, sk, err := DecodeList[T](raw)
	if err != nil {
		return nil, fmt.Errorf("home assistant %s: %w", typ, err)
	}
	if sk.Count > 0 {
		c.log.Warn("home assistant: skipped unreadable entries", "call", typ, "skipped", sk.Count, "of", sk.Total, "first", sk.First)
	}
	return out, nil
}

// Entity is one entry of the entity registry.
type Entity struct {
	EntityID            string `json:"entity_id"`
	UniqueID            string `json:"unique_id"`
	Platform            string `json:"platform"`
	DeviceID            string `json:"device_id"`
	AreaID              string `json:"area_id"`
	Name                string `json:"name"`
	OriginalName        string `json:"original_name"`
	DeviceClass         string `json:"device_class"`
	OriginalDeviceClass string `json:"original_device_class"`
	DisabledBy          string `json:"disabled_by"`
	HiddenBy            string `json:"hidden_by"`
	EntityCategory      string `json:"entity_category"`
}

// Device is one entry of the device registry.
type Device struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	NameByUser   string            `json:"name_by_user"`
	AreaID       string            `json:"area_id"`
	Manufacturer string            `json:"manufacturer"`
	Model        string            `json:"model"`
	EntryType    string            `json:"entry_type"`
	ViaDeviceID  string            `json:"via_device_id"`
	DisabledBy   string            `json:"disabled_by"`
	Identifiers  []json.RawMessage `json:"identifiers"`
}

// IdentifierValues lists the second element of each [domain, id] pair.
func (d Device) IdentifierValues() []string {
	var out []string
	for _, raw := range d.Identifiers {
		var pair []any
		if json.Unmarshal(raw, &pair) != nil || len(pair) < 2 {
			continue
		}
		if s := TextOf(pair[1]); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Area is one entry of the area registry.
type Area struct {
	AreaID string `json:"area_id"`
	Name   string `json:"name"`
}

// State is one entity's state.
type State struct {
	EntityID     string         `json:"entity_id"`
	State        string         `json:"state"`
	Attributes   map[string]any `json:"attributes"`
	LastChanged  time.Time      `json:"last_changed"`
	LastUpdated  time.Time      `json:"last_updated"`
	LastReported time.Time      `json:"last_reported"`
}

// Entities reads the entity registry (config/entity_registry/list).
func (c *Conn) Entities(ctx context.Context) ([]Entity, error) {
	return callList[Entity](ctx, c, "config/entity_registry/list")
}

// Devices reads the device registry (config/device_registry/list).
func (c *Conn) Devices(ctx context.Context) ([]Device, error) {
	return callList[Device](ctx, c, "config/device_registry/list")
}

// Areas reads the area registry (config/area_registry/list).
func (c *Conn) Areas(ctx context.Context) ([]Area, error) {
	return callList[Area](ctx, c, "config/area_registry/list")
}

// States reads every state the user may read (get_states).
func (c *Conn) States(ctx context.Context) ([]State, error) {
	return callList[State](ctx, c, "get_states")
}
