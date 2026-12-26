package config

import (
	"fmt"
	"time"
)

// Storage configures the nightly snapshot and the retention of resolved
// issues. Both run once a day at snapshot.at, in digest.timezone.
type Storage struct {
	Snapshot  Snapshot  `yaml:"snapshot"`
	Retention Retention `yaml:"retention"`
}

type Snapshot struct {
	// Keep is how many snapshots stay. Default 7; 0 switches snapshots off.
	Keep *int `yaml:"keep"`
	// At is the time of day, "HH:MM". Default 03:30.
	At string `yaml:"at"`
	// Dir is the snapshot folder. Default: "snapshots" next to the database.
	Dir string `yaml:"dir"`
}

type Retention struct {
	// ResolvedDays deletes resolved issues, with their events, this many
	// days after they resolved. Default 400; 0 keeps everything.
	ResolvedDays *int `yaml:"resolved_days"`
	// NoticesDays, MCPAuditDays, SpendDays and SettingsAuditDays delete the
	// rows of notices, MCP activity, triage spend and the settings audit
	// older than this many days. Default 0 keeps everything.
	NoticesDays       *int `yaml:"notices_days"`
	MCPAuditDays      *int `yaml:"mcp_audit_days"`
	SpendDays         *int `yaml:"spend_days"`
	SettingsAuditDays *int `yaml:"settings_audit_days"`
	// AuthEventsDays deletes sign-in events older than this many days;
	// default 365. SessionsDays deletes expired and revoked sessions this
	// many days after they ended; default 7. 0 keeps everything.
	AuthEventsDays *int `yaml:"auth_events_days"`
	SessionsDays   *int `yaml:"sessions_days"`
	// SmartPayloadDays clears the smartctl payload of SMART test results
	// older than this many days, except on the 3 newest tests per disk; the
	// rows stay. Default 730; 0 keeps every payload.
	SmartPayloadDays *int `yaml:"smart_payload_days"`
	// GateDays deletes notification gate decisions and their feedback older
	// than this many days. Default 400; 0 keeps everything.
	GateDays *int `yaml:"gate_days"`
	// CheckResultsDays deletes raw probe check results older than this many
	// days, default 7. CheckRollupsDays deletes the hourly rollups and state
	// changes of checks, default 400. 0 keeps everything.
	CheckResultsDays *int `yaml:"check_results_days"`
	CheckRollupsDays *int `yaml:"check_rollups_days"`
}

// newRetention lists the keys of Retention that default to 0, by yaml name.
func (r *Retention) newRetention() map[string]**int {
	return map[string]**int{
		"notices_days":        &r.NoticesDays,
		"mcp_audit_days":      &r.MCPAuditDays,
		"spend_days":          &r.SpendDays,
		"settings_audit_days": &r.SettingsAuditDays,
	}
}

// accountRetention lists the keys of Retention for the account tables, with
// their default in days.
func (r *Retention) accountRetention() map[string]struct {
	p   **int
	def int
} {
	return map[string]struct {
		p   **int
		def int
	}{
		"auth_events_days": {&r.AuthEventsDays, 365},
		"sessions_days":    {&r.SessionsDays, 7},
	}
}

func (s *Storage) applyDefaults() {
	if s.Snapshot.Keep == nil {
		v := 7
		s.Snapshot.Keep = &v
	}
	if s.Snapshot.At == "" {
		s.Snapshot.At = "03:30"
	}
	if s.Retention.ResolvedDays == nil {
		v := 400
		s.Retention.ResolvedDays = &v
	}
	if s.Retention.SmartPayloadDays == nil {
		v := 730
		s.Retention.SmartPayloadDays = &v
	}
	if s.Retention.GateDays == nil {
		v := 400
		s.Retention.GateDays = &v
	}
	if s.Retention.CheckResultsDays == nil {
		v := 7
		s.Retention.CheckResultsDays = &v
	}
	if s.Retention.CheckRollupsDays == nil {
		v := 400
		s.Retention.CheckRollupsDays = &v
	}
	for _, p := range s.Retention.newRetention() {
		if *p == nil {
			v := 0
			*p = &v
		}
	}
	for _, a := range s.Retention.accountRetention() {
		if *a.p == nil {
			v := a.def
			*a.p = &v
		}
	}
}

func (s *Storage) validate() error {
	if *s.Snapshot.Keep < 0 {
		return fmt.Errorf("storage.snapshot.keep: must not be negative; 0 switches snapshots off")
	}
	if _, err := time.Parse("15:04", s.Snapshot.At); err != nil || len(s.Snapshot.At) != 5 {
		return fmt.Errorf("storage.snapshot.at %q: want HH:MM, for example 03:30", s.Snapshot.At)
	}
	if *s.Retention.ResolvedDays < 0 {
		return fmt.Errorf("storage.retention.resolved_days: must not be negative; 0 keeps everything")
	}
	if *s.Retention.SmartPayloadDays < 0 {
		return fmt.Errorf("storage.retention.smart_payload_days: must not be negative; 0 keeps every payload")
	}
	if *s.Retention.GateDays < 0 {
		return fmt.Errorf("storage.retention.gate_days: must not be negative; 0 keeps everything")
	}
	if *s.Retention.CheckResultsDays < 0 {
		return fmt.Errorf("storage.retention.check_results_days: must not be negative; 0 keeps everything")
	}
	if *s.Retention.CheckRollupsDays < 0 {
		return fmt.Errorf("storage.retention.check_rollups_days: must not be negative; 0 keeps everything")
	}
	for name, p := range s.Retention.newRetention() {
		if **p < 0 {
			return fmt.Errorf("storage.retention.%s: must not be negative; 0 keeps everything", name)
		}
	}
	for name, a := range s.Retention.accountRetention() {
		if **a.p < 0 {
			return fmt.Errorf("storage.retention.%s: must not be negative; 0 keeps everything", name)
		}
	}
	return nil
}
