package brokers

import (
	"context"
	"errors"
	"net/url"
	"sync/atomic"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/giovi321/panopticon/internal/ingest"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/mqttbroker"
)

// probeQuiet ends the agent wait early once messages arrived and none
// followed for this long.
const probeQuiet = time.Second

// ProbeBroker connects once with c, without retrying, and reports whether
// the broker accepted the login. With c.Agents set it then listens on
// <base topic>/# for up to wait and counts the messages.
func (m *Manager) ProbeBroker(ctx context.Context, c integrations.BrokerConfig, wait time.Duration) integrations.BrokerProbe {
	return Probe(ctx, c, wait)
}

// Probe is ProbeBroker without a Manager.
func Probe(ctx context.Context, c integrations.BrokerConfig, wait time.Duration) integrations.BrokerProbe {
	host := c.Broker
	if u, err := url.Parse(c.Broker); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	if err := mqttbroker.CheckBroker(c.Broker); err != nil {
		return integrations.BrokerProbe{Problem: "The broker address " + err.Error() + "."}
	}
	o := ingest.MQTTOptions{Broker: c.Broker, Username: c.Username, Password: c.Password, ClientID: c.ClientID,
		Dial: c.Dial, ProtocolVersion: 4}
	opts := o.ClientOptions().SetAutoReconnect(false).SetConnectRetry(false).SetConnectTimeout(10 * time.Second)
	cl := mqtt.NewClient(opts)
	tok := cl.Connect()
	done := make(chan struct{})
	go func() {
		tok.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		cl.Disconnect(0)
		return integrations.BrokerProbe{Problem: "Connecting to " + host + " timed out."}
	}
	if err := tok.Error(); err != nil {
		return integrations.BrokerProbe{Problem: mqttbroker.Describe(host, err)}
	}
	defer cl.Disconnect(250)
	res := integrations.BrokerProbe{Accepted: true}
	if !c.Agents || wait <= 0 {
		return res
	}
	var n atomic.Int64
	var last atomic.Int64
	sub := cl.Subscribe(c.BaseTopic+"/#", 0, func(_ mqtt.Client, _ mqtt.Message) {
		n.Add(1)
		last.Store(time.Now().UnixNano())
	})
	if !sub.WaitTimeout(5*time.Second) || sub.Error() != nil {
		err := sub.Error()
		if err == nil {
			err = errors.New("timed out")
		}
		res.Problem = "Subscribing to " + c.BaseTopic + "/# failed: " + err.Error()
		return res
	}
	start := time.Now()
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			res.Messages, res.Waited = int(n.Load()), time.Since(start)
			return res
		case <-deadline.C:
			res.Messages, res.Waited = int(n.Load()), time.Since(start)
			return res
		case <-tick.C:
			if l := last.Load(); l != 0 && time.Since(time.Unix(0, l)) >= probeQuiet {
				res.Messages, res.Waited = int(n.Load()), time.Since(start)
				return res
			}
		}
	}
}
