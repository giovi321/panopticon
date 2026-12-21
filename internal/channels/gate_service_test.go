package channels_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/engine"
	gatesvc "github.com/giovi321/panopticon/internal/gate"
)

// decideRunner answers every event of a request with one decision.
type decideRunner struct {
	decision string
	calls    atomic.Int32
}

func (d *decideRunner) Run(_ context.Context, _ string, req ai.Request) (ai.Answer, string, error) {
	d.calls.Add(1)
	var items []map[string]any
	for _, id := range req.Fields["events"].([]int64) {
		items = append(items, map[string]any{"event": id, "decision": d.decision, "reason": "because", "confidence": "high"})
	}
	b, _ := json.Marshal(items)
	return ai.Answer{Status: ai.StatusOK, Text: string(b)}, "runner", nil
}

// The outbox writes a gated row and pokes the worker; the worker decides it on
// the same store and clock, and the next dispatch sends or keeps it.
func TestGatedDispatchPokesAndWorkerDecides(t *testing.T) {
	for _, decision := range []string{"notify", "hold"} {
		t.Run(decision, func(t *testing.T) {
			p := newGateParity(t)
			run := &decideRunner{decision: decision}
			svc := &gatesvc.Service{Store: p.db, Router: run, Now: p.clock,
				Config: func() gatesvc.Config {
					return gatesvc.Config{Enabled: true, Timeout: gateTimeout, AvailTimeout: availWait, RunnerDeadline: 90 * time.Second,
						BatchWindow: 30 * time.Second, MaxBundleBytes: 16000}
				},
				Notes: func(id int64, text string) error { return p.eng.AddNote(id, engine.EvGateHold, "gate", text) }}
			var pokes atomic.Int32
			p.o.SetOnGated(func() { pokes.Add(1); svc.Poke() })

			p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
			p.feed("a", "disk", "95")
			p.step()
			is := p.only()
			if pokes.Load() != 1 {
				t.Fatalf("%d pokes after a dispatch that wrote a gated row, want 1", pokes.Load())
			}
			p.advance(29 * time.Second)
			if svc.Step(context.Background()) || run.calls.Load() != 0 {
				t.Fatalf("the worker decided one tick before the window")
			}
			p.advance(time.Second)
			if !svc.Step(context.Background()) || run.calls.Load() != 1 {
				t.Fatalf("the worker did not decide at the window (%d calls)", run.calls.Load())
			}
			p.step()
			switch decision {
			case "notify":
				if got := p.tg.kinds(); got != "raised" {
					t.Errorf("tg got %q, want raised", got)
				}
			case "hold":
				if got := p.tg.kinds(); got != "" {
					t.Errorf("tg got %q for a held event", got)
				}
				cur, err := p.eng.Issue(is.ID)
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, e := range cur.Events {
					found = found || (e.Kind == engine.EvGateHold && strings.HasPrefix(e.Text, "Held: because"))
				}
				if !found {
					t.Errorf("no gate_hold thread event: %+v", cur.Events)
				}
			}
		})
	}
}
