package integrations

import (
	"context"
	"net"
	"time"
)

// BrokerHost owns the live MQTT broker connections. Instances of the mqtt
// type run their connection through it, so the consumers of a broker find
// the current connection by instance id.
type BrokerHost interface {
	// ServeBroker opens the connection of instance id and keeps it until ctx
	// ends; it then closes it before returning.
	ServeBroker(ctx context.Context, id string, c BrokerConfig) error
	// BrokerState is the connection state of instance id.
	BrokerState(id string) BrokerState
	// ProbeBroker connects once with c, without retrying, and reports
	// whether the broker accepted the login. With c.Agents set it then waits
	// up to wait for messages on the agents' base topic.
	ProbeBroker(ctx context.Context, c BrokerConfig, wait time.Duration) BrokerProbe
}

// BrokerConfig is one broker connection.
type BrokerConfig struct {
	Broker   string
	Username string
	Password string
	ClientID string
	// Agents subscribes the server-status agent topics under BaseTopic and
	// DiscoveryPrefix on this broker.
	Agents          bool
	BaseTopic       string
	DiscoveryPrefix string
	ShutdownGrace   time.Duration
	// Dial opens the network connection through the outbound guard.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// BrokerState is the state of one broker connection.
type BrokerState struct {
	Connected     bool
	LastMessageAt time.Time
	LastError     string
	LastErrorAt   time.Time
}

// BrokerProbe is the answer of BrokerHost.ProbeBroker.
type BrokerProbe struct {
	// Accepted says the broker accepted the login.
	Accepted bool
	// Problem says in words why the connection failed; empty when accepted.
	Problem string
	// Messages counts the agent messages received in the wait.
	Messages int
	// Waited is how long the probe listened for agent messages.
	Waited time.Duration
}
