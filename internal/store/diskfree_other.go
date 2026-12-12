//go:build !linux && !darwin && !freebsd && !windows

package store

import "errors"

// freeDisk cannot tell on this platform, so Compact refuses to run.
func freeDisk(string) (uint64, error) {
	return 0, errors.New("free disk space cannot be read on this platform")
}
