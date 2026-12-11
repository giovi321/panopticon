package triage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/giovi321/panopticon/internal/channels"
)

// Reply is the JSON a webhook or MQTT receiver answers with.
type Reply struct {
	Session string  `json:"session,omitempty"`
	Answer  string  `json:"answer"`
	Error   string  `json:"error,omitempty"`
	CostUSD float64 `json:"cost_usd,omitempty"`
}

func (r Reply) answer(session string) (Answer, error) {
	a := Answer{Text: clip(strings.TrimSpace(r.Answer), maxAnswer), CostUSD: r.CostUSD, Session: session}
	if r.Error != "" {
		return a, fmt.Errorf("receiver: %s", clip(r.Error, 300))
	}
	if a.Text == "" {
		return a, fmt.Errorf("receiver answered without text")
	}
	return a, nil
}

// Webhook POSTs the payload, HMAC-signed like the webhook channel. A 200
// with a Reply is the answer; a 202 means the receiver answers later through
// POST /api/issues/{ref}/notes.
type Webhook struct {
	URL    string
	Secret string
	Client *http.Client
}

func (w *Webhook) Name() string { return "webhook" }

func (w *Webhook) Run(ctx context.Context, req Request) (Answer, error) {
	body, err := json.Marshal(NewPayload(req, "", true))
	if err != nil {
		return Answer{}, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
	if err != nil {
		return Answer{}, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("X-Panopticon-Event", "triage")
	hr.Header.Set("X-Panopticon-Signature", channels.Sign(w.Secret, body))
	c := w.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(hr)
	if err != nil {
		return Answer{}, ctxErr(ctx, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusAccepted:
		return Answer{Session: req.Session}, ErrDeferred
	case resp.StatusCode/100 != 2:
		return Answer{}, fmt.Errorf("webhook answered %s: %s", resp.Status, clip(string(raw), 200))
	}
	var r Reply
	if err := json.Unmarshal(raw, &r); err != nil {
		return Answer{}, fmt.Errorf("webhook reply is not JSON: %s", clip(string(raw), 200))
	}
	return r.answer(req.Session)
}

// PubSub is the MQTT connection the MQTT target needs.
type PubSub interface {
	Publish(topic string, payload []byte, retained bool) error
	Subscribe(topic string, fn func(payload []byte)) (func(), error)
}

// MQTT publishes the payload on <prefix>/requests/<issue id> and waits
// for a Reply on <prefix>/replies/<session>.
type MQTT struct {
	Prefix string
	Conn   PubSub
}

func (m *MQTT) Name() string { return "mqtt" }

func (m *MQTT) Run(ctx context.Context, req Request) (Answer, error) {
	if m.Conn == nil {
		return Answer{}, fmt.Errorf("mqtt is not connected")
	}
	replies := make(chan []byte, 1)
	unsub, err := m.Conn.Subscribe(m.Prefix+"/replies/"+req.Session, func(p []byte) {
		select {
		case replies <- append([]byte(nil), p...):
		default:
		}
	})
	if err != nil {
		return Answer{}, fmt.Errorf("mqtt subscribe: %w", err)
	}
	defer unsub()
	body, err := json.Marshal(NewPayload(req, "", true))
	if err != nil {
		return Answer{}, err
	}
	if err := m.Conn.Publish(fmt.Sprintf("%s/requests/%d", m.Prefix, req.Bundle.Issue.ID), body, false); err != nil {
		return Answer{}, fmt.Errorf("mqtt publish: %w", err)
	}
	select {
	case <-ctx.Done():
		return Answer{}, fmt.Errorf("no reply on %s/replies/%s: %w", m.Prefix, req.Session, ctx.Err())
	case raw := <-replies:
		var r Reply
		if err := json.Unmarshal(raw, &r); err != nil {
			return Answer{}, fmt.Errorf("mqtt reply is not JSON")
		}
		return r.answer(req.Session)
	}
}
