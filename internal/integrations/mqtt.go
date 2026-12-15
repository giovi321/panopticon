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

// BusProblem is implemented by an MQTTBus that can say why its broker is
// unusable (it does not exist, or it is disabled); nil when it is fine.
type BusProblem interface {
	Problem() error
}

type busHolder struct {
	bus MQTTBus
	of  func(broker string) MQTTBus
}

// SetMQTT sets the shared MQTT connection, the default broker. The broker
// connection starts after the manager, so instances ask for it through
// Env.MQTT.
func (m *Manager) SetMQTT(b MQTTBus) { m.mqtt.Store(&busHolder{bus: b}) }

// SetMQTTBrokers sets the function that gives the connection of a broker by
// integration id ("" is the default broker). The connection it returns
// resolves the broker at every use, so a replaced connection is followed.
// Env.MQTT is the default broker through it.
func (m *Manager) SetMQTTBrokers(of func(broker string) MQTTBus) {
	m.mqtt.Store(&busHolder{bus: of(""), of: of})
}

func (m *Manager) currentMQTT() MQTTBus {
	if h := m.mqtt.Load(); h != nil {
		return h.bus
	}
	return nil
}

// currentMQTTFor is currentMQTT for the broker with integration id id.
func (m *Manager) currentMQTTFor(id string) MQTTBus {
	h := m.mqtt.Load()
	switch {
	case h == nil:
		return nil
	case h.of != nil:
		return h.of(id)
	case id == "":
		return h.bus
	}
	return nil
}
