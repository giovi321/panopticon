package integrations

// MQTTBus is the shared MQTT connection, for types that listen to topics
// (mqtt_json). Subscriptions survive a reconnect.
type MQTTBus interface {
	// Watch subscribes to a topic filter; fn gets every message. The
	// returned function unsubscribes.
	Watch(filter string, fn func(topic string, payload []byte)) (func(), error)
	// Connected reports whether the broker is reachable now.
	Connected() bool
}

// RunStarter is implemented by the Sink Panopticon hands to instances: it
// forgets what earlier runs declared, so the next Complete only sees the
// declarations that follow. A push instance calls it before it applies a
// complete snapshot.
type RunStarter interface {
	NewRun()
}

type busHolder struct{ bus MQTTBus }

// SetMQTT sets the shared MQTT connection. The broker connection starts
// after the manager, so instances ask for it through Env.MQTT.
func (m *Manager) SetMQTT(b MQTTBus) { m.mqtt.Store(&busHolder{b}) }

func (m *Manager) currentMQTT() MQTTBus {
	if h := m.mqtt.Load(); h != nil {
		return h.bus
	}
	return nil
}
