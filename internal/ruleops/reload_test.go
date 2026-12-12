package ruleops

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/ruletest"
)

type namedSrc string

func (n namedSrc) Name() string { return string(n) }
func (n namedSrc) Fetch(context.Context, []history.ItemRef, time.Time, time.Time) (map[string]history.Series, map[string]string, error) {
	return nil, nil, nil
}

// Tests are off while the history fetcher has no source and on again as soon as
// one is set, for an Ops built before the change.
func TestTestsFollowTheHistorySources(t *testing.T) {
	fetch := &history.Fetcher{}
	o := &Ops{Tester: &ruletest.Tester{Fetch: fetch}}
	if _, err := o.TestDraft(context.Background(), TestRequest{}); !errors.Is(err, ErrNoTests) {
		t.Fatalf("no source: %v", err)
	}
	fetch.SetSources([]history.Source{namedSrc(history.SourceOwn)})
	if _, err := o.TestDraft(context.Background(), TestRequest{}); errors.Is(err, ErrNoTests) {
		t.Fatalf("with a source: %v", err)
	}
}
