package integrations

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Limits of the public webhook route. A script posts a few times a run, so
// these are generous for one script per instance and small next to what a
// flood needs. A post over a limit is refused before its body is read and
// leaves no receipt. A post to an id that is not a webhook instance spends no
// token.
const (
	// WebhookInstanceBurst and WebhookInstanceRate are the token bucket of one
	// instance: a burst of posts, refilled at this many posts per second.
	WebhookInstanceBurst = 20
	WebhookInstanceRate  = 1.0
	// WebhookInstanceConcurrent is how many posts one instance handles at once.
	WebhookInstanceConcurrent = 4
	// WebhookFailedBurst, WebhookFailedRate and WebhookFailedConcurrent are the
	// small bucket of one instance for posts whose secret in the headers is
	// wrong, so a flood of bad posts does not use up the budget of the script.
	WebhookFailedBurst      = 10
	WebhookFailedRate       = 0.2
	WebhookFailedConcurrent = 4
	// WebhookGlobalBurst, WebhookGlobalRate and WebhookGlobalConcurrent are the
	// same limits over all posts together, including posts to ids that are not
	// webhook instances.
	WebhookGlobalBurst      = 100
	WebhookGlobalRate       = 10.0
	WebhookGlobalConcurrent = 16
)

type hookBucket struct {
	tokens float64
	at     time.Time
	active int
}

// take refills the bucket and spends one token, or says it is empty or that
// too many posts are in flight.
func (b *hookBucket) take(now time.Time, burst int, rate float64, maxActive int) bool {
	if b.at.IsZero() {
		b.tokens = float64(burst)
	} else if d := now.Sub(b.at).Seconds(); d > 0 {
		b.tokens += d * rate
		if b.tokens > float64(burst) {
			b.tokens = float64(burst)
		}
	}
	b.at = now
	if b.tokens < 1 || b.active >= maxActive {
		return false
	}
	b.tokens--
	b.active++
	return true
}

type hookEntry struct {
	ok, bad hookBucket
}

type webhookLimiter struct {
	mu   sync.Mutex
	all  hookBucket
	each map[string]*hookEntry
}

// drop forgets the buckets of a deleted instance.
func (l *webhookLimiter) drop(id string) {
	l.mu.Lock()
	delete(l.each, id)
	l.mu.Unlock()
}

// HeaderAuthorizer is implemented by a webhook instance that can check the
// secret from the headers alone. decided is false for a signature over the
// body.
type HeaderAuthorizer interface {
	AuthorizeHeaders(h http.Header) (ok, decided bool)
}

// AllowWebhook says whether a post to instance id may proceed. When it may,
// the caller must call release once the post is handled. A post to an id that
// is unknown or not a webhook instance gets the error Webhook would give and
// spends no token. A post whose secret in the headers is wrong spends from a
// small bucket of the instance, not from the instance's main bucket; a
// signature needs the body, so it counts on the main bucket. Every admitted
// post also counts against the global limit.
func (m *Manager) AllowWebhook(id string, h http.Header) (release func(), err error) {
	r, gerr := m.get(id)
	if gerr != nil {
		return nil, gerr
	}
	if _, ok := r.typ.(WebhookType); !ok || !r.known {
		return nil, fmt.Errorf("%w: %s", ErrNotWebhook, id)
	}
	r.mu.Lock()
	inst := r.inst
	r.mu.Unlock()
	bad := false
	if a, ok := inst.(HeaderAuthorizer); ok {
		if good, decided := a.AuthorizeHeaders(h); decided && !good {
			bad = true
		}
	}
	now := m.clock.Now()
	m.hooks.mu.Lock()
	defer m.hooks.mu.Unlock()
	if m.hooks.each == nil {
		m.hooks.each = map[string]*hookEntry{}
	}
	e := m.hooks.each[id]
	if e == nil {
		e = &hookEntry{}
		m.hooks.each[id] = e
	}
	b, burst, rate, limit := &e.ok, WebhookInstanceBurst, WebhookInstanceRate, WebhookInstanceConcurrent
	if bad {
		b, burst, rate, limit = &e.bad, WebhookFailedBurst, WebhookFailedRate, WebhookFailedConcurrent
	}
	if !b.take(now, burst, rate, limit) {
		return nil, ErrRateLimited
	}
	if !m.hooks.all.take(now, WebhookGlobalBurst, WebhookGlobalRate, WebhookGlobalConcurrent) {
		b.active--
		b.tokens++
		return nil, ErrRateLimited
	}
	return func() {
		m.hooks.mu.Lock()
		defer m.hooks.mu.Unlock()
		m.hooks.all.active--
		b.active--
	}, nil
}
