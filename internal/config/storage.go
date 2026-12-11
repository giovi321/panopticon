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
	return nil
}
