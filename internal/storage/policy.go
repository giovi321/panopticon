package storage

import (
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

// PolicyFrom reads from a config how long each registered store keeps its
// rows (the stores beyond issues and snapshots): every store that gives a
// Retention function, by store id. 0 keeps everything.
func PolicyFrom(cfg config.Config) map[string]time.Duration {
	return store.RetentionPolicy(cfg)
}
