// Package brokerref holds the check that a consumer's broker setting names an
// MQTT broker integration. The consumers (channels, the stack light, AI
// targets, mqtt_json) cannot import the broker manager, so the program sets
// the check once the manager exists.
package brokerref

import (
	"fmt"
	"sync/atomic"
)

var check atomic.Pointer[func(id string) bool]

// SetCheck sets the function that says whether id is an MQTT broker
// integration. nil removes it. Until it is set every id passes, since the
// instances are not loaded yet.
func SetCheck(f func(id string) bool) {
	if f == nil {
		check.Store(nil)
		return
	}
	check.Store(&f)
}

// Check returns nil for the empty id (the default broker) and for an id of an
// MQTT broker integration, and an error that names the id otherwise.
func Check(id string) error {
	if id == "" {
		return nil
	}
	f := check.Load()
	if f == nil || (*f)(id) {
		return nil
	}
	return fmt.Errorf("broker %q is not an MQTT broker integration", id)
}
