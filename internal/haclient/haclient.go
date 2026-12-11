// Package haclient talks to Home Assistant: the websocket API (auth,
// commands, subscriptions, ping) and the recorder's REST history. The
// history source of rule tests and the home_assistant integration share
// it, so there is one implementation of the protocol.
package haclient

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// DefaultMaxMessage caps one websocket message. Home Assistant's
// registries are large; 16 MiB holds a few thousand devices and entities.
const DefaultMaxMessage = 16 << 20

// maxHistoryBody caps a history answer.
const maxHistoryBody = 256 << 20

// historyChunk is how many entities one history request asks for.
const historyChunk = 20

// Options configure a Client.
type Options struct {
	// URL is Home Assistant's base address, http(s)://host:port.
	URL string
	// Token is a long-lived access token. It never appears in an error.
	Token string
	// Dial opens the websocket's connection; a plain net.Dialer when nil.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// TLS configures wss; Go's defaults when nil.
	TLS *tls.Config
	// HTTP is the client of the REST calls; a plain client when nil.
	HTTP *http.Client
	// Timeout bounds the websocket handshake with auth and one REST call;
	// 10 s when zero.
	Timeout time.Duration
	// MaxMessage caps one websocket message; DefaultMaxMessage when zero.
	MaxMessage int64
	// Log gets the warnings about entries Home Assistant sent that could
	// not be read; slog.Default when nil.
	Log *slog.Logger
}

// Client is one Home Assistant.
type Client struct {
	base *url.URL
	o    Options
}

// New checks the options.
func New(o Options) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(o.URL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("home assistant url %q: want http(s)://host:port", o.URL)
	}
	if o.Token == "" {
		return nil, errors.New("home assistant: the token is empty")
	}
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	if o.MaxMessage <= 0 {
		o.MaxMessage = DefaultMaxMessage
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: o.Timeout}
	}
	return &Client{base: u, o: o}, nil
}

func (c *Client) log() *slog.Logger {
	if c.o.Log != nil {
		return c.o.Log
	}
	return slog.Default()
}

// Redact removes the token from an error, whatever produced it.
func (c *Client) Redact(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if !strings.Contains(msg, c.o.Token) {
		return err
	}
	return errors.New(strings.ReplaceAll(msg, c.o.Token, "[token]"))
}

// ErrAuth marks a refused token.
var ErrAuth = errors.New("home assistant refused the token")

// Error is a command Home Assistant answered with success false.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Unauthorized reports whether err is Home Assistant refusing a command
// to this user (a command that needs an admin).
func Unauthorized(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "unauthorized"
}

// UnknownCommand reports whether Home Assistant does not know a command
// (an older version).
func UnknownCommand(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Code == "unknown_command" || e.Code == "invalid_format")
}

// Connect opens the websocket and authenticates.
func (c *Client) Connect(ctx context.Context) (*Conn, error) {
	ws := *c.base
	ws.Scheme = map[string]string{"http": "ws", "https": "wss"}[c.base.Scheme]
	ws.Path = strings.TrimRight(c.base.Path, "/") + "/api/websocket"
	d := websocket.Dialer{HandshakeTimeout: c.o.Timeout, NetDialContext: c.o.Dial, TLSClientConfig: c.o.TLS, Proxy: nil}
	hctx, cancel := context.WithTimeout(ctx, c.o.Timeout)
	defer cancel()
	conn, resp, err := d.DialContext(hctx, ws.String(), nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		return nil, c.Redact(fmt.Errorf("home assistant websocket: %w", err))
	}
	conn.SetReadLimit(c.o.MaxMessage)
	dl, _ := hctx.Deadline()
	conn.SetReadDeadline(dl)
	conn.SetWriteDeadline(dl)
	fail := func(err error) (*Conn, error) {
		conn.Close()
		return nil, c.Redact(err)
	}
	var m Message
	if err := conn.ReadJSON(&m); err != nil {
		return fail(fmt.Errorf("home assistant websocket: %w", err))
	}
	if m.Type != "auth_required" {
		return fail(fmt.Errorf("home assistant websocket: expected auth_required, got %q", m.Type))
	}
	if err := conn.WriteJSON(map[string]string{"type": "auth", "access_token": c.o.Token}); err != nil {
		return fail(fmt.Errorf("home assistant websocket: %w", err))
	}
	m = Message{}
	if err := conn.ReadJSON(&m); err != nil {
		return fail(fmt.Errorf("home assistant websocket: %w", err))
	}
	if m.Type != "auth_ok" {
		return fail(fmt.Errorf("%w (%s)", ErrAuth, m.Type))
	}
	conn.SetReadDeadline(time.Time{})
	conn.SetWriteDeadline(time.Time{})
	return newConn(conn, m.HAVersion, c.Redact, c.o.Timeout, c.o.Log), nil
}

// Point is one recorded state.
type Point struct {
	At    time.Time
	State string
}

type histState struct {
	EntityID    Text `json:"entity_id"`
	State       Text `json:"state"`
	LastChanged Text `json:"last_changed"`
	LastUpdated Text `json:"last_updated"`
}

// History reads the recorded states of the entities from from to to
// through /api/history/period, oldest first. Twenty entities per request.
func (c *Client) History(ctx context.Context, entities []string, from, to time.Time) (map[string][]Point, error) {
	sorted := append([]string(nil), entities...)
	sort.Strings(sorted)
	out := map[string][]Point{}
	for i := 0; i < len(sorted); i += historyChunk {
		end := min(i+historyChunk, len(sorted))
		if err := c.historyChunk(ctx, sorted[i:end], from, to, out); err != nil {
			return nil, c.Redact(err)
		}
	}
	return out, nil
}

func (c *Client) historyChunk(ctx context.Context, entities []string, from, to time.Time, out map[string][]Point) error {
	ctx, cancel := context.WithTimeout(ctx, c.o.Timeout)
	defer cancel()
	u := *c.base
	u.Path = strings.TrimRight(c.base.Path, "/") + "/api/history/period/" + from.UTC().Format(time.RFC3339)
	q := url.Values{}
	q.Set("filter_entity_id", strings.Join(entities, ","))
	q.Set("end_time", to.UTC().Format(time.RFC3339))
	u.RawQuery = q.Encode() + "&minimal_response&no_attributes"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.o.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.o.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("home assistant history: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("home assistant history answered %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	var groups []json.RawMessage
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxHistoryBody)).Decode(&groups); err != nil {
		return fmt.Errorf("home assistant history: %w", err)
	}
	skipped := Skipped{}
	for _, raw := range groups {
		g, sk, err := DecodeList[histState](raw)
		if err != nil {
			sk = Skipped{Count: 1, First: err}
		}
		if sk.Count > 0 && skipped.Count == 0 {
			skipped.First = sk.First
		}
		skipped.Count += sk.Count
		if len(g) == 0 || g[0].EntityID == "" {
			continue
		}
		pts := make([]Point, 0, len(g))
		for _, s := range g {
			ts := s.LastChanged
			if ts == "" {
				ts = s.LastUpdated
			}
			at, err := time.Parse(time.RFC3339Nano, string(ts))
			if err != nil {
				continue
			}
			pts = append(pts, Point{At: at.UTC(), State: string(s.State)})
		}
		sort.SliceStable(pts, func(i, j int) bool { return pts[i].At.Before(pts[j].At) })
		out[string(g[0].EntityID)] = pts
	}
	if skipped.Count > 0 {
		c.log().Warn("home assistant: skipped unreadable history entries", "skipped", skipped.Count, "first", skipped.First)
	}
	return nil
}
