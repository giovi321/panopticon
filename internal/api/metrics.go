package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// metrics serves the health values in the Prometheus text format. It sits
// behind the sign-in; see DECISIONS.md, 2026-12-07 (M7).
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	gauge := func(name, help string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n", name, help, name)
	}
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	flag := func(ok bool) string {
		if ok {
			return "1"
		}
		return "0"
	}
	now := s.Now()

	gauge("panopticon_build_info", "Build version, always 1.")
	fmt.Fprintf(&b, "panopticon_build_info{version=%s} 1\n", quote(s.Version))

	if s.Ping != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		gauge("panopticon_database_up", "1 when the database answers.")
		fmt.Fprintf(&b, "panopticon_database_up %s\n", flag(s.Ping(ctx) == nil))
	}
	if status, _, on := s.mqttHealth(); on {
		gauge("panopticon_mqtt_connected", "1 when every enabled MQTT broker connection is up.")
		fmt.Fprintf(&b, "panopticon_mqtt_connected %s\n", flag(status == "connected"))
	}
	if list := s.brokerStates(); len(list) > 0 {
		gauge("panopticon_mqtt_broker_connected", "1 when the MQTT broker integration's connection is up.")
		for _, br := range list {
			fmt.Fprintf(&b, "panopticon_mqtt_broker_connected{broker=%s} %s\n", quote(br.ID), flag(br.Connected))
		}
	}

	ages := s.ingestAges()
	gauge("panopticon_ingest_age_seconds", "Seconds since the last value per ingest path. A configured path that never reported has no sample.")
	paths := make([]string, 0, len(ages))
	for p := range ages {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if ages[p] != nil {
			fmt.Fprintf(&b, "panopticon_ingest_age_seconds{source=%s} %s\n", quote(p), num(*ages[p]))
		}
	}

	if s.Backlog != nil {
		if n, oldest, err := s.Backlog(); err == nil {
			gauge("panopticon_outbox_pending", "Pending deliveries and notices.")
			fmt.Fprintf(&b, "panopticon_outbox_pending %d\n", n)
			gauge("panopticon_outbox_oldest_pending_age_seconds", "Age of the oldest pending delivery or notice, 0 when none.")
			age := 0.0
			if !oldest.IsZero() {
				age = now.Sub(oldest).Seconds()
			}
			fmt.Fprintf(&b, "panopticon_outbox_oldest_pending_age_seconds %s\n", num(age))
		}
	}

	if s.GateCounts != nil {
		if c, err := s.GateCounts(now); err == nil {
			gauge("panopticon_gate_fail_open", "Gate decisions kept (gate retention) that paged because the gate failed, did not decide in time or reached its budget.")
			fmt.Fprintf(&b, "panopticon_gate_fail_open %d\n", c.FailOpen)
			gauge("panopticon_gate_gated", "Deliveries waiting for the notification gate.")
			fmt.Fprintf(&b, "panopticon_gate_gated %d\n", c.Gated)
			gauge("panopticon_gate_held_open", "Unresolved issues whose newest gate decision is a hold.")
			fmt.Fprintf(&b, "panopticon_gate_held_open %d\n", c.HeldOpen)
		}
	}

	if t, _ := s.snapshot(); !t.IsZero() {
		gauge("panopticon_last_snapshot_timestamp_seconds", "Unix time of the last database snapshot.")
		fmt.Fprintf(&b, "panopticon_last_snapshot_timestamp_seconds %d\n", t.Unix())
	}

	if s.Engine != nil {
		if ps, err := s.Engine.Issues(false); err == nil {
			gauge("panopticon_open_issues", "Open and snoozed issues, without those of informational rules.")
			n := 0
			for _, p := range ps {
				if !p.Informational {
					n++
				}
			}
			fmt.Fprintf(&b, "panopticon_open_issues %d\n", n)
			gauge("panopticon_informational_issues", "Open and snoozed issues of informational rules (image updates), not counted above.")
			fmt.Fprintf(&b, "panopticon_informational_issues %d\n", len(ps)-n)
		}
	}

	if s.Triage != nil {
		gauge("panopticon_triage_target_up", "1 unless the target's last run failed; a target that never ran counts as 1.")
		for _, t := range s.Triage.TargetStates() {
			fmt.Fprintf(&b, "panopticon_triage_target_up{target=%s} %s\n", quote(t.Name), flag(t.State != "unavailable"))
		}
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprint(w, b.String())
}

// quote is a Prometheus label value in double quotes.
func quote(v string) string {
	v = strings.NewReplacer(`\`, `\`, `"`, `\"`, "\n", `\n`).Replace(v)
	return `"` + v + `"`
}
