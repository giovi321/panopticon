package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/demo"
	"github.com/giovi321/panopticon/internal/engine"
)

// Masked replaces a secret value in channel settings.
const Masked = "(hidden)"

var secretKey = regexp.MustCompile(`(?i)(token|secret|passw|pass$|key|auth|cred|cookie|signature)`)

// publicSettings masks what could be a secret: values of keys that sound
// like one, passwords in URLs and the values of URL query parameters.
// Settings ending in _env never reach here (config.Channel.Public).
func publicSettings(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if secretKey.MatchString(k) {
			out[k] = Masked
			continue
		}
		if str, ok := v.(string); ok {
			out[k] = maskURL(str)
			continue
		}
		out[k] = v
	}
	return out
}

func maskURL(s string) string {
	if !strings.Contains(s, "://") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return s
	}
	if u.User != nil {
		if _, set := u.User.Password(); set {
			u.User = url.UserPassword(u.User.Username(), "xxxxx")
		} else {
			u.User = url.User("xxxxx")
		}
	}
	if u.RawQuery != "" {
		q := u.Query()
		for k := range q {
			q[k] = []string{"xxxxx"}
		}
		u.RawQuery = q.Encode()
	}
	return u.String()
}

var urlInText = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)

// maskText masks the URLs in an error message, such as a webhook's
// Post "https://...?token=..." error.
func maskText(s string) string {
	return urlInText.ReplaceAllStringFunc(s, maskURL)
}

// MaskText is maskText for the callers outside the package, such as the MCP
// write tools.
func MaskText(s string) string { return maskText(s) }

// channelEvents lists the event names a channel's events list accepts.
func (s *Server) channelEvents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, channels.EventKinds())
}

// Channels lists the channels as GET /api/channels does: secrets are left
// out of their settings. The MCP tool list_channels calls it.
func (s *Server) Channels() []channels.Info { return s.channelInfos() }

func (s *Server) channelInfos() []channels.Info {
	list := s.Outbox.Channels()
	if s.Demo && len(list) == 0 {
		list = demo.Channels()
		for i := range list {
			list[i].Source = "db"
		}
	}
	for i := range list {
		list[i].Settings = publicSettings(list[i].Settings)
	}
	return list
}

func (s *Server) channelsList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.channelInfos())
}

// demoChannels reports whether the channel screens are served from the
// demo data: -demo with no channel in the config.
func (s *Server) demoChannels() bool {
	return s.Demo && len(s.Outbox.Channels()) == 0
}

const (
	defaultChannelLimit = 20
	maxChannelLimit     = 200
)

// channelDeliveries is a channel's outbox state and its newest messages.
func (s *Server) channelDeliveries(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	limit := defaultChannelLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > maxChannelLimit {
			badRequest(w, fmt.Sprintf("limit: a whole number from 0 to %d", maxChannelLimit))
			return
		}
		limit = n
	}
	if s.demoChannels() {
		out, ok := demo.ChannelOutbox(id, limit)
		if !ok {
			writeErr(w, fmt.Errorf("%w: channel %q", engine.ErrNotFound, id))
			return
		}
		writeJSON(w, out)
		return
	}
	if !s.Outbox.Known(id) {
		writeErr(w, fmt.Errorf("%w: channel %q", engine.ErrNotFound, id))
		return
	}
	out, err := s.Outbox.ChannelOutbox(id, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	for i := range out.Deliveries {
		out.Deliveries[i].LastError = maskText(out.Deliveries[i].LastError)
	}
	writeJSON(w, out)
}

func (s *Server) channelTest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var err error
	if s.demoChannels() {
		var ok bool
		if err, ok = demo.TestChannel(id); !ok {
			writeErr(w, fmt.Errorf("%w: channel %q", engine.ErrNotFound, id))
			return
		}
	} else {
		if s.Outbox == nil || !s.Outbox.Known(id) {
			writeErr(w, fmt.Errorf("%w: channel %q", engine.ErrNotFound, id))
			return
		}
		err = s.Outbox.Test(r.Context(), id)
	}
	if errors.Is(err, channels.ErrUnknownChannel) {
		writeErr(w, fmt.Errorf("%w: channel %q", engine.ErrNotFound, id))
		return
	}
	out := struct {
		OK    bool   `json:"ok"`
		Error string `json:"error,omitempty"`
	}{OK: err == nil}
	if err != nil {
		out.Error = maskText(err.Error())
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		writeJSONBody(w, out)
		return
	}
	writeJSON(w, out)
}

func (s *Server) issueDeliveries(w http.ResponseWriter, r *http.Request) {
	ds, err := s.IssueDeliveries(r.PathValue("ref"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, ds)
}

// IssueDeliveries lists the deliveries of an issue's events, as
// GET /api/issues/{ref}/deliveries does; the MCP tool list_issue_deliveries
// calls it too.
func (s *Server) IssueDeliveries(ref string) ([]channels.Record, error) {
	if s.Engine == nil {
		return nil, unavailable("rule engine is off")
	}
	id, err := s.Engine.Resolve(ref)
	if err != nil {
		return nil, err
	}
	if _, err := s.Engine.Issue(id); err != nil {
		return nil, err
	}
	if s.Outbox == nil {
		return []channels.Record{}, nil
	}
	ds, err := s.Outbox.Deliveries(id)
	if err != nil {
		return nil, err
	}
	s.gateDeliveries(ds)
	for i := range ds {
		ds[i].LastError = maskText(ds[i].LastError)
		for j := range ds[i].Attempts {
			ds[i].Attempts[j].Error = maskText(ds[i].Attempts[j].Error)
		}
	}
	return ds, nil
}
