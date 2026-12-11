package push_test

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/inttest"
	"github.com/giovi321/panopticon/internal/integrations/push"
)

func TestStaleAfterIsDegradedUntilAPush(t *testing.T) {
	r := inttest.New(t, nil)
	if _, err := r.M.Create(integrations.Input{ID: "nas", Type: push.ID,
		Config: integrations.Config{"sender": "nas-reporter", "stale_after": "10m"}}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.Eventually("running", func() bool { v, _ := r.M.Get("nas"); return v.Health.Status == integrations.StatusOK })
	// Nine minutes of silence is fine, eleven is not.
	r.Clock.Advance(9 * time.Minute)
	if v, _ := r.M.Get("nas"); v.Health.Status != integrations.StatusOK {
		t.Fatalf("after 9 min: %+v", v.Health)
	}
	r.Clock.Advance(2 * time.Minute)
	v, _ := r.M.Get("nas")
	if v.Health.Status != integrations.StatusDegraded || !strings.Contains(v.Health.Detail, "no push for") {
		t.Fatalf("after 11 min: %+v", v.Health)
	}
	if _, err := r.M.Push("nas", "nas-reporter", []byte(`{"v":1,"nodes":[{"ext":"a"}]}`)); err != nil {
		t.Fatal(err)
	}
	if v, _ := r.M.Get("nas"); v.Health.Status != integrations.StatusOK {
		t.Fatalf("after a push: %+v", v.Health)
	}
}

func TestValidateAndTest(t *testing.T) {
	ty, _ := integrations.Lookup(push.ID)
	if err := ty.Validate(integrations.Config{}); err == nil {
		t.Error("no sender accepted")
	}
	if err := ty.Validate(integrations.Config{"sender": "x"}); err != nil {
		t.Error(err)
	}
}

func TestParseKeepsNumbersAsWritten(t *testing.T) {
	_, vals, err := push.Parse([]byte(`{"v":1,"items":[{"node":"a","key":"k","value":71.50},{"node":"a","key":"b","value":true},{"node":"a","key":"s","value":"x"}]}`), inttest.T0)
	if err != nil {
		t.Fatal(err)
	}
	if vals[0].Raw != "71.5" || vals[0].Kind != "number" || vals[1].Kind != "bool" || vals[2].Kind != "" || !vals[0].At.Equal(inttest.T0) {
		t.Fatalf("%+v", vals)
	}
}
