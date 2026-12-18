package main

import (
	"errors"
	"testing"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/integrations"
)

type fakeNoticeTo struct {
	err  error
	kind string
}

func (f *fakeNoticeTo) NoticeTo(node string, to []string, kind, title, body, ref string) error {
	f.kind = kind
	return f.err
}

func TestForwardNotifierMapsHeld(t *testing.T) {
	f := &fakeNoticeTo{err: channels.ErrHeld}
	fn := forwardNotifier(f)
	if err := fn("n", nil, "t", "b", "r"); !errors.Is(err, integrations.ErrNoticeHeld) {
		t.Fatalf("held mapped to %v", err)
	}
	if f.kind != channels.KindWebhookForward {
		t.Fatalf("kind %q", f.kind)
	}
	boom := errors.New("boom")
	f.err = boom
	if err := fn("n", nil, "t", "b", "r"); err != boom {
		t.Fatalf("other error became %v", err)
	}
	f.err = nil
	if err := fn("n", nil, "t", "b", "r"); err != nil {
		t.Fatal(err)
	}
}
