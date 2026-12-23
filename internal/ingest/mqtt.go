package ingest

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type MQTTOptions struct {
	Broker   string
	Username string
	Password string
	ClientID string
	// Topics are subscribed after each connect, in this order, one
	// SUBSCRIBE each, before the watches. Each waits for its
	// acknowledgement, so the retained replay of a topic is under way before
	// the next topic adds its own: put the small topics whose retained
	// copies must not be lost first. A message that matches several of them
	// is handed to the handler once per copy the broker sends.
	Topics []string
	// RetryInterval is the pause between connect attempts while the broker
	// is unreachable. Zero means 10 seconds; tests set it short.
	RetryInterval time.Duration
	// OnConnected, when set, runs after each connect, after the subscribe
	// was attempted. It must not block.
	OnConnected func()
	// Dial, when set, opens the network connection (the outbound guard);
	// an ssl:// broker then gets a verified TLS session on top of it.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// OnError, when set, gets every failed connect and every lost
	// connection. It must not block.
	OnError func(err error)
	// OnMessage, when set, runs for every message received, on any
	// subscription. It must not block.
	OnMessage func()
	// ProtocolVersion pins the MQTT version (4 for 3.1.1); zero lets the
	// client fall back to 3.1.
	ProtocolVersion uint
	// SubscribeTimeout bounds the wait for a subscription's acknowledgement
	// (Watch, resubscribe on connect). Zero means 10 seconds.
	SubscribeTimeout time.Duration
	// OnSubscribeFailed, when set, runs when a watch could not be
	// subscribed again after a connect; RetryFailed retries it. It must not
	// block.
	OnSubscribeFailed func()
}

// OpenConn returns a paho connection opener that dials through dial and
// wraps an ssl:// (or tls://, mqtts://) broker in verified TLS. The broker
// URL must carry a port.
func OpenConn(dial func(ctx context.Context, network, address string) (net.Conn, error)) mqtt.OpenConnectionFunc {
	return func(u *url.URL, _ mqtt.ClientOptions) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		c, err := dial(ctx, "tcp", u.Host)
		if err != nil {
			return nil, err
		}
		switch u.Scheme {
		case "ssl", "tls", "mqtts", "tcps":
			tc := tls.Client(c, &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12})
			if err := tc.HandshakeContext(ctx); err != nil {
				c.Close()
				return nil, err
			}
			return tc, nil
		}
		return c, nil
	}
}

// ClientOptions are the paho options of o without the handlers: broker,
// credentials, client id, the guarded opener and the protocol version.
func (o MQTTOptions) ClientOptions() *mqtt.ClientOptions {
	opts := mqtt.NewClientOptions().
		AddBroker(o.Broker).
		SetClientID(o.ClientID).
		SetKeepAlive(30 * time.Second).
		SetCleanSession(true)
	if o.Username != "" {
		opts.SetUsername(o.Username).SetPassword(o.Password)
	}
	if o.Dial != nil {
		opts.SetCustomOpenConnectionFn(OpenConn(o.Dial))
	}
	if o.ProtocolVersion != 0 {
		opts.SetProtocolVersion(o.ProtocolVersion)
	}
	return opts
}

// MQTT is a subscriber that hands every message to a handler. It reconnects
// on its own and resubscribes after each connect.
type MQTT struct {
	client mqtt.Client
	// PublishTimeout bounds how long Publish waits for the broker's
	// acknowledgement. Zero means 10 seconds.
	PublishTimeout time.Duration
	// SubscribeTimeout bounds how long Watch waits for the broker's
	// acknowledgement of a subscription. Zero means 10 seconds.
	SubscribeTimeout time.Duration

	mu          sync.Mutex
	nextID      int
	watches     map[int]*watch
	q           *msgQueue
	connectedAt time.Time
	// now and sleep are the clock of WaitReplayed; tests replace them.
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration)

	onMessage         func()
	onSubscribeFailed func()
	closeOnce         sync.Once
}

type watch struct {
	filter string
	h      mqtt.MessageHandler
	// failed is set when the subscription made on the last connect was
	// not granted; RetryFailed tries it again.
	failed bool
}

func (o MQTTOptions) retryInterval() time.Duration {
	if o.RetryInterval > 0 {
		return o.RetryInterval
	}
	return 10 * time.Second
}

func StartMQTT(ctx context.Context, o MQTTOptions, handle func(topic string, payload []byte, retained bool), log *slog.Logger) *MQTT {
	m := &MQTT{watches: map[int]*watch{}, onMessage: o.OnMessage, SubscribeTimeout: o.SubscribeTimeout, onSubscribeFailed: o.OnSubscribeFailed}
	opts := o.ClientOptions().
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(o.retryInterval()).
		SetMaxReconnectInterval(60 * time.Second)
	if o.OnError != nil {
		opts.SetConnectionNotificationHandler(func(_ mqtt.Client, n mqtt.ConnectionNotification) {
			switch e := n.(type) {
			case mqtt.ConnectionNotificationFailed:
				o.OnError(e.Reason)
			case mqtt.ConnectionNotificationLost:
				if e.Reason != nil {
					o.OnError(e.Reason)
				}
			}
		})
	}
	// paho runs handlers in one goroutine and stops reading acknowledgements
	// when its message buffer fills. A slow handler (the retained backlog at
	// connect) would then time out every publish. The queue keeps the order
	// and returns at once.
	q := newMsgQueue(handle)
	q.now = m.clock
	m.q = q
	go q.run(ctx)
	topics := uniqueTopics(o.Topics)
	routed := routedTopics(topics)
	handler := func(_ mqtt.Client, msg mqtt.Message) {
		m.seen()
		q.push(msg.Topic(), msg.Payload(), msg.Retained())
	}
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		if o.OnConnected != nil {
			defer o.OnConnected()
		}
		m.mu.Lock()
		m.connectedAt = m.clock()
		m.mu.Unlock()
		ok := m.subscribeTopics(c, topics, routed, handler, o.OnError, log)
		m.resubscribe(c, log)
		if ok {
			log.Info("mqtt connected", "broker", o.Broker, "topics", o.Topics)
		}
	})
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		log.Warn("mqtt connection lost", "err", err)
	})
	m.client = mqtt.NewClient(opts)
	m.client.Connect() // retries in the background
	go func() {
		<-ctx.Done()
		m.Close()
	}()
	return m
}

// Close disconnects and stops reconnecting; it returns once the client is
// stopped, so another client with the same id can connect right after.
// Calling it again does nothing.
func (m *MQTT) Close() {
	m.closeOnce.Do(func() { m.client.Disconnect(250) })
}

func (m *MQTT) seen() {
	if m.onMessage != nil {
		m.onMessage()
	}
}

func (m *MQTT) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *MQTT) nap(ctx context.Context, d time.Duration) {
	if m.sleep != nil {
		m.sleep(ctx, d)
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// WaitReplayed blocks until the broker is connected and the retained replay
// after the last connect has been handled: nothing queued and no inbound
// message for quiet. It gives up after max since the connect, or when ctx
// ends, and reports whether the replay drained. The broker sends its
// retained messages right after the subscribe, so a client that publishes in
// that window competes with the flood for the connection and waits long for
// its acknowledgements.
func (m *MQTT) WaitReplayed(ctx context.Context, quiet, max time.Duration) bool {
	if m == nil || m.q == nil {
		return true
	}
	const poll = 100 * time.Millisecond
	for ctx.Err() == nil {
		if m.Connected() {
			m.mu.Lock()
			at := m.connectedAt
			m.mu.Unlock()
			if !at.IsZero() {
				now := m.clock()
				if pending, last := m.q.state(); !pending && now.Sub(laterOf(last, at)) >= quiet {
					return true
				}
				if now.Sub(at) >= max {
					return false
				}
			}
		}
		m.nap(ctx, poll)
	}
	return false
}

func laterOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (m *MQTT) Connected() bool { return m != nil && m.client.IsConnectionOpen() }

// Publish sends one message on the subscriber's connection (QoS 1), for the
// MQTT channel. It fails at once when the broker is not connected; the
// outbox retries.
func (m *MQTT) Publish(topic string, payload []byte, retained bool) error {
	if !m.Connected() {
		return fmt.Errorf("mqtt: not connected")
	}
	tok := m.client.Publish(topic, 1, retained, payload)
	if !tok.WaitTimeout(m.publishTimeout()) {
		return fmt.Errorf("mqtt: publish to %s timed out", topic)
	}
	return tok.Error()
}

// Subscribe adds a subscription on the running connection (QoS 1), for the
// MQTT triage target's reply topic. It does not survive a reconnect; the
// waiting request then times out. The returned function unsubscribes.
func (m *MQTT) Subscribe(topic string, fn func(payload []byte)) (func(), error) {
	if !m.Connected() {
		return nil, fmt.Errorf("mqtt: not connected")
	}
	tok := m.client.Subscribe(topic, 1, func(_ mqtt.Client, msg mqtt.Message) { m.seen(); fn(msg.Payload()) })
	if !tok.WaitTimeout(10 * time.Second) {
		return nil, fmt.Errorf("mqtt: subscribe to %s timed out", topic)
	}
	if err := tok.Error(); err != nil {
		return nil, err
	}
	return func() { m.client.Unsubscribe(topic).WaitTimeout(5 * time.Second) }, nil
}

func (m *MQTT) publishTimeout() time.Duration {
	if m.PublishTimeout > 0 {
		return m.PublishTimeout
	}
	return 10 * time.Second
}

type queuedMsg struct {
	topic    string
	payload  []byte
	retained bool
}

// msgQueue is an unbounded FIFO drained by one worker, so messages reach the
// handler in arrival order without ever blocking the paho router.
type msgQueue struct {
	handle func(topic string, payload []byte, retained bool)
	mu     sync.Mutex
	items  []queuedMsg
	wake   chan struct{}
	// inflight counts messages taken from items and not yet handled; last is
	// the time of the latest push or completed handler call.
	inflight int
	last     time.Time
	now      func() time.Time
}

func newMsgQueue(handle func(topic string, payload []byte, retained bool)) *msgQueue {
	return &msgQueue{handle: handle, wake: make(chan struct{}, 1), now: time.Now}
}

// state reports whether messages are waiting or being handled, and when the
// queue last saw activity.
func (q *msgQueue) state() (pending bool, last time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items) > 0 || q.inflight > 0, q.last
}

func (q *msgQueue) push(topic string, payload []byte, retained bool) {
	q.mu.Lock()
	q.items = append(q.items, queuedMsg{topic, append([]byte(nil), payload...), retained})
	q.last = q.now()
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *msgQueue) run(ctx context.Context) {
	for {
		q.mu.Lock()
		batch := q.items
		q.items = nil
		q.inflight = len(batch)
		q.mu.Unlock()
		if len(batch) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-q.wake:
			}
			continue
		}
		for _, m := range batch {
			q.handle(m.topic, m.payload, m.retained)
			q.mu.Lock()
			q.inflight--
			q.last = q.now()
			q.mu.Unlock()
		}
	}
}

// Watch subscribes to a topic filter for an integration: fn gets the topic
// and payload of every message, in order, on its own goroutine so a slow
// mapping never blocks the broker connection. Unlike Subscribe it is kept
// across reconnects and may be called before the broker is up; the
// subscription is then made on connect. The returned function unsubscribes.
func (m *MQTT) Watch(filter string, fn func(topic string, payload []byte)) (func(), error) {
	ctx, cancel := context.WithCancel(context.Background())
	q := newMsgQueue(func(topic string, payload []byte, _ bool) { fn(topic, payload) })
	go q.run(ctx)
	h := func(_ mqtt.Client, msg mqtt.Message) { m.seen(); q.push(msg.Topic(), msg.Payload(), msg.Retained()) }
	m.mu.Lock()
	m.nextID++
	id := m.nextID
	m.watches[id] = &watch{filter: filter, h: h}
	m.mu.Unlock()
	stop := func() {
		cancel()
		m.mu.Lock()
		delete(m.watches, id)
		others := false
		for _, w := range m.watches {
			if w.filter == filter {
				others = true
			}
		}
		m.mu.Unlock()
		if !others && m.Connected() {
			m.client.Unsubscribe(filter).WaitTimeout(5 * time.Second)
		}
	}
	if m.Connected() {
		tok := m.client.Subscribe(filter, 1, h)
		if err := subscribeResult(tok, filter, m.subscribeTimeout()); err != nil {
			cancel()
			m.mu.Lock()
			delete(m.watches, id)
			m.mu.Unlock()
			return nil, err
		}
	}
	return stop, nil
}

// subAckFailure is the SUBACK return code of a refused subscription.
const subAckFailure = 0x80

// refused reports whether the broker answered the subscription to filter
// with the failure code (for example an ACL that denies it).
func refused(tok mqtt.Token, filter string) bool {
	st, ok := tok.(*mqtt.SubscribeToken)
	if !ok {
		return false
	}
	code, ok := st.Result()[filter]
	return ok && code == subAckFailure
}

// subscribeResult waits for a subscribe token: nil when the broker granted
// the subscription, an error when it timed out, failed or was refused.
func subscribeResult(tok mqtt.Token, filter string, timeout time.Duration) error {
	if !tok.WaitTimeout(timeout) {
		return fmt.Errorf("mqtt: subscribe to %s timed out", filter)
	}
	if err := tok.Error(); err != nil {
		return err
	}
	if refused(tok, filter) {
		return fmt.Errorf("mqtt: the broker refused the subscription to %s", filter)
	}
	return nil
}

func (m *MQTT) subscribeTimeout() time.Duration {
	if m.SubscribeTimeout > 0 {
		return m.SubscribeTimeout
	}
	return 10 * time.Second
}

// subscribeTopics subscribes topics in order, one SUBSCRIBE each, and
// reports whether every one was granted. A broker sends the retained
// messages of a subscription in one burst and may drop what does not fit in
// the queue it keeps for the client. One SUBSCRIBE with every filter would
// make that burst as large as all of them together, in an order the client
// does not choose (paho builds the packet from a map). The routes are in place before the first SUBSCRIBE, so a
// retained copy that arrives before its own filter's acknowledgement is
// handled.
func (m *MQTT) subscribeTopics(c mqtt.Client, topics, routed []string, h mqtt.MessageHandler, onError func(error), log *slog.Logger) bool {
	for _, t := range routed {
		c.AddRoute(t, h)
	}
	ok := true
	for _, t := range topics {
		// No callback: the route of the topic, or of the topic that covers
		// it, is already registered.
		if err := subscribeResult(c.Subscribe(t, 0, nil), t, m.subscribeTimeout()); err != nil {
			ok = false
			log.Error("mqtt subscribe", "filter", t, "err", err)
			if onError != nil {
				onError(fmt.Errorf("subscribe %s: %w", t, err))
			}
		}
	}
	return ok
}

// uniqueTopics drops repeated topics, keeping the first of each.
func uniqueTopics(topics []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(topics))
	for _, t := range topics {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// routedTopics lists the topics that get a route: those no other topic
// covers. The client hands a message to every route that matches it, so a
// covered topic with a route of its own would handle each copy twice.
func routedTopics(topics []string) []string {
	var out []string
	for i, t := range topics {
		covered := false
		for j, o := range topics {
			if i != j && filterCovers(o, t) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, t)
		}
	}
	return out
}

// filterCovers reports whether every topic that filter b matches also
// matches filter a.
func filterCovers(a, b string) bool {
	al, bl := strings.Split(a, "/"), strings.Split(b, "/")
	for i, x := range al {
		if x == "#" {
			return true
		}
		if i >= len(bl) || bl[i] == "#" {
			return false
		}
		if x != "+" && x != bl[i] {
			return false
		}
	}
	return len(al) == len(bl)
}

func (m *MQTT) resubscribe(c mqtt.Client, log *slog.Logger) {
	m.mu.Lock()
	list := make([]*watch, 0, len(m.watches))
	for _, w := range m.watches {
		list = append(list, w)
	}
	m.mu.Unlock()
	failed := false
	for _, w := range list {
		err := subscribeResult(c.Subscribe(w.filter, 1, w.h), w.filter, m.subscribeTimeout())
		m.mu.Lock()
		w.failed = err != nil
		m.mu.Unlock()
		if err != nil {
			failed = true
			log.Error("mqtt subscribe", "filter", w.filter, "err", err)
		}
	}
	if failed && m.onSubscribeFailed != nil {
		m.onSubscribeFailed()
	}
}

// RetryFailed subscribes again the watches whose subscription was not
// granted on the last connect, and returns how many are still not
// subscribed. Not connected, it tries nothing.
func (m *MQTT) RetryFailed() int {
	m.mu.Lock()
	var list []*watch
	for _, w := range m.watches {
		if w.failed {
			list = append(list, w)
		}
	}
	m.mu.Unlock()
	if len(list) == 0 || !m.Connected() {
		return len(list)
	}
	left := 0
	for _, w := range list {
		err := subscribeResult(m.client.Subscribe(w.filter, 1, w.h), w.filter, m.subscribeTimeout())
		m.mu.Lock()
		w.failed = err != nil
		m.mu.Unlock()
		if err != nil {
			left++
		}
	}
	return left
}
