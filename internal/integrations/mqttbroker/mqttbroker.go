// Package mqttbroker is the integration type "mqtt": one MQTT broker
// Panopticon connects to. The connection itself lives in the broker host
// (internal/brokers), so consumers find it by instance id and a save
// replaces it without a restart.
package mqttbroker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

// ID is the type id.
const ID = "mqtt"

// Config keys.
const (
	FBroker          = "broker"
	FUsername        = "username"
	FPassword        = "password"
	FClientID        = "client_id"
	FAgents          = "agents"
	FBaseTopic       = "base_topic"
	FDiscoveryPrefix = "discovery_prefix"
	FShutdownGrace   = "shutdown_grace"
)

// Defaults of the agent fields.
const (
	DefaultBaseTopic       = "server-status"
	DefaultDiscoveryPrefix = "homeassistant"
	DefaultShutdownGrace   = "10m"
)

// AgentWait is how long Test listens for agent messages.
const AgentWait = 5 * time.Second

const agentsGroup = "Server-status agents"

type mqttType struct{}

func init() { integrations.Register(mqttType{}) }

func (mqttType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            ID,
		Name:          "MQTT broker",
		Description:   "An MQTT broker Panopticon connects to: server-status agents, MQTT JSON listeners, the mqtt channel and the stack light use it",
		Version:       "1.0",
		Docs:          "integrations/mqtt-broker/",
		Mode:          integrations.ModePush,
		Capabilities:  []string{integrations.CapAvailability},
		KeyPrefix:     "mqttbroker",
		SchemaVersion: 1,
		Icon:          "radio-tower",
		NoObjects:     true,
	}
}

func (mqttType) Schema() integrations.Schema {
	return integrations.Schema{URLField: FBroker, Fields: []integrations.Field{
		{Key: FBroker, Label: "Broker address", Type: integrations.FieldURL, Required: true, Schemes: []string{"tcp", "ssl"},
			Placeholder: "tcp://host1:1883", Help: "tcp://host:1883, or ssl://host:8883 for TLS (the certificate is verified)"},
		{Key: FUsername, Label: "User name", Type: integrations.FieldString, Default: ""},
		{Key: FPassword, Label: "Password", Type: integrations.FieldSecret, Default: ""},
		{Key: FClientID, Label: "Client id", Type: integrations.FieldString, Default: "", Placeholder: "panopticon-<instance id>",
			Help: "Unique per broker connection; empty means panopticon-<instance id>", Advanced: true},
		{Key: FAgents, Label: "Listen to server-status agents", Type: integrations.FieldBool, Default: true, Group: agentsGroup},
		{Key: FBaseTopic, Label: "Base topic", Type: integrations.FieldString, Default: DefaultBaseTopic, Group: agentsGroup},
		{Key: FDiscoveryPrefix, Label: "Home Assistant discovery prefix", Type: integrations.FieldString, Default: DefaultDiscoveryPrefix, Group: agentsGroup},
		{Key: FShutdownGrace, Label: "Shutdown grace", Type: integrations.FieldDuration, Default: DefaultShutdownGrace, Group: agentsGroup,
			Help: "How long an offline that follows an agent's shutdown reads unknown instead of down; 0s switches it off. The default broker's value applies"},
	}}
}

// validTopic checks a topic prefix: not empty, no wildcards, no leading or
// trailing slash.
func validTopic(s string) error {
	switch {
	case s == "":
		return errors.New("is required")
	case len(s) > 256:
		return errors.New("longer than 256 characters")
	case strings.ContainsAny(s, "#+\x00"):
		return errors.New("must not contain + or #")
	case strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/"):
		return errors.New("must not start or end with /")
	}
	return nil
}

// CheckBroker checks a broker address: tcp:// or ssl://, a host and a port.
func CheckBroker(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return errors.New("must be like tcp://host1:1883 or ssl://host1:8883")
	}
	if u.Scheme != "tcp" && u.Scheme != "ssl" {
		return errors.New("scheme must be tcp or ssl")
	}
	if u.Port() == "" {
		return errors.New("needs a port, like tcp://host1:1883")
	}
	if u.Path != "" && u.Path != "/" || u.RawQuery != "" {
		return errors.New("must be only scheme, host and port")
	}
	return nil
}

func (mqttType) Validate(cfg integrations.Config) error {
	var errs []error
	if err := CheckBroker(cfg.String(FBroker)); err != nil {
		errs = append(errs, fmt.Errorf("config.%s: %v", FBroker, err))
	}
	if id := cfg.String(FClientID); len(id) > 128 || strings.ContainsAny(id, " \t\r\n") {
		errs = append(errs, fmt.Errorf("config.%s: at most 128 characters, no spaces", FClientID))
	}
	if cfg.String(FPassword) != "" && cfg.String(FUsername) == "" {
		errs = append(errs, fmt.Errorf("config.%s: a password needs a user name", FUsername))
	}
	if cfg.Bool(FAgents) {
		for _, k := range []string{FBaseTopic, FDiscoveryPrefix} {
			if err := validTopic(cfg.String(k)); err != nil {
				errs = append(errs, fmt.Errorf("config.%s: %v", k, err))
			}
		}
	}
	return errors.Join(errs...)
}

// ClientID is the client id an instance connects with: its own, or
// panopticon-<instance id>.
func ClientID(id string, cfg integrations.Config) string {
	if c := cfg.String(FClientID); c != "" {
		return c
	}
	return "panopticon-" + id
}

// ValidatePeers refuses a client id another mqtt instance uses: the broker
// would drop one of the two connections.
func (mqttType) ValidatePeers(id string, cfg integrations.Config, peers []integrations.Record) error {
	if id == "" {
		return nil
	}
	mine := ClientID(id, cfg)
	for _, p := range peers {
		if ClientID(p.ID, p.Config) == mine {
			return fmt.Errorf("config.%s: %q is the client id of MQTT broker %q; each connection needs its own", FClientID, mine, p.ID)
		}
	}
	return nil
}

// BrokerConfig is the connection of an instance, with its password
// resolved from secrets.
func BrokerConfig(id string, cfg integrations.Config, secrets map[string]string) integrations.BrokerConfig {
	return integrations.BrokerConfig{
		Broker:          cfg.String(FBroker),
		Username:        cfg.String(FUsername),
		Password:        secrets[FPassword],
		ClientID:        ClientID(id, cfg),
		Agents:          cfg.Bool(FAgents),
		BaseTopic:       orDefault(cfg.String(FBaseTopic), DefaultBaseTopic),
		DiscoveryPrefix: orDefault(cfg.String(FDiscoveryPrefix), DefaultDiscoveryPrefix),
		ShutdownGrace:   cfg.Duration(FShutdownGrace, 10*time.Minute),
	}
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func brokerHost(broker string) string {
	if u, err := url.Parse(broker); err == nil {
		return u.Hostname()
	}
	return broker
}

func (mqttType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	if env.Brokers == nil {
		return integrations.TestResult{Summary: "MQTT brokers are not available in this Panopticon."}
	}
	c := BrokerConfig(env.ID, cfg, env.Secrets)
	c.ClientID += "-test"
	c.Dial = env.Dial
	p := env.Brokers.ProbeBroker(ctx, c, AgentWait)
	host := brokerHost(c.Broker)
	if !p.Accepted {
		return integrations.TestResult{Summary: p.Problem}
	}
	res := integrations.TestResult{OK: true, Summary: fmt.Sprintf("The broker at %s accepted the login.", host)}
	if c.Agents {
		res.Counts = map[string]int{"agentMessages": p.Messages}
		if p.Messages == 0 {
			res.Summary += fmt.Sprintf(" No agent message on %s/# in %d s: check the base topic, or that an agent runs.", c.BaseTopic, int(p.Waited.Seconds()))
		} else {
			res.Summary += fmt.Sprintf(" %d agent messages on %s/# in %d s.", p.Messages, c.BaseTopic, max(1, int(p.Waited.Seconds())))
		}
	}
	return res
}

func (mqttType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	if env.Brokers == nil {
		return nil, errors.New("MQTT brokers are not available in this Panopticon")
	}
	c := BrokerConfig(env.ID, cfg, env.Secrets)
	c.Dial = env.Dial
	return &instance{env: env, cfg: c}, nil
}

type instance struct {
	env integrations.Env
	cfg integrations.BrokerConfig
}

func (i *instance) Run(ctx context.Context, _ integrations.Sink) error {
	return i.env.Brokers.ServeBroker(ctx, i.env.ID, i.cfg)
}

func (i *instance) Discover(context.Context) (integrations.Inventory, error) {
	return integrations.Inventory{Nodes: []integrations.ExtNode{}}, nil
}

func (i *instance) Health() integrations.InstanceHealth {
	s := i.env.Brokers.BrokerState(i.env.ID)
	h := integrations.InstanceHealth{Connected: s.Connected, LastMessageAt: s.LastMessageAt, LastError: s.LastError, LastErrorAt: s.LastErrorAt}
	return h
}

func (i *instance) Close(context.Context) error { return nil }

// Describe says in words why a broker connection failed, for Test and
// for the health detail. host is the broker's host.
func Describe(host string, err error) string {
	return describe(host, err)
}

func describe(host string, err error) string {
	msg := err.Error()
	var nerr net.Error
	switch {
	case errors.Is(err, integrations.ErrRefused):
		return fmt.Sprintf("%s is not in network.allow, so Panopticon may not connect to it: %v. Add the host to network.allow, or its address to this broker's allow_networks.", host, err)
	case strings.Contains(msg, "bad user name or password"):
		return fmt.Sprintf("The broker at %s refused the login: bad user name or password.", host)
	case strings.Contains(strings.ToLower(msg), "not authorized") || strings.Contains(strings.ToLower(msg), "not authorised"):
		return fmt.Sprintf("The broker at %s says this client is not authorised.", host)
	case strings.Contains(msg, "identifier rejected"):
		return fmt.Sprintf("The broker at %s rejected the client id.", host)
	case strings.Contains(strings.ToLower(msg), "server unavailable"):
		return fmt.Sprintf("The broker at %s is unavailable.", host)
	case strings.Contains(msg, "x509:") || strings.Contains(msg, "tls:"):
		return fmt.Sprintf("TLS with %s failed: %v.", host, err)
	case errors.As(err, &nerr) || strings.Contains(msg, "network Error") || strings.Contains(msg, "connection refused"):
		return fmt.Sprintf("Cannot reach the broker at %s: %v.", host, err)
	}
	return fmt.Sprintf("Connecting to %s failed: %v.", host, err)
}
