package api_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
)

// gateBody blocks the first Read until release is closed and tells entered
// that the handler reached the body.
type gateBody struct {
	entered chan<- struct{}
	release <-chan struct{}
	once    sync.Once
	r       io.Reader
}

func (g *gateBody) Read(p []byte) (int, error) {
	g.once.Do(func() { g.entered <- struct{}{}; <-g.release })
	return g.r.Read(p)
}

func TestWebhookEndpointRateLimitedBurst(t *testing.T) {
	r, m := hookRig(t)
	r.st.EnsureNode("host1", "host", "manual")
	var ok, limited int
	for i := 0; i < 60; i++ {
		w := r.hook("POST", "/api/integrations/hook/webhook", "wrong", "", hookBody)
		switch w.Code {
		case http.StatusUnauthorized:
			ok++
		case http.StatusTooManyRequests:
			limited++
		default:
			t.Fatalf("post %d: status %d", i, w.Code)
		}
	}
	if limited == 0 || ok > 25 {
		t.Fatalf("a burst of 60 posts: %d reached the instance, %d answered 429", ok, limited)
	}
	rc, err := m.Receipts("hook")
	if err != nil {
		t.Fatal(err)
	}
	if len(rc) != ok {
		t.Fatalf("%d receipts for %d posts that were not limited", len(rc), ok)
	}
	// Another instance has its own bucket.
	r.want(r.hook("POST", "/api/integrations/off/webhook", hookSecret, "", hookBody), http.StatusConflict)
}

func TestWebhookEndpointConcurrencyLimited(t *testing.T) {
	r, m := hookRig(t)
	r.st.EnsureNode("host1", "host", "manual")
	entered := make(chan struct{}, 16)
	release := make(chan struct{})
	var wg sync.WaitGroup
	const inFlight = 4
	for i := 0; i < inFlight; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest("POST", "/api/integrations/hook/webhook", nil)
			req.Body = io.NopCloser(&gateBody{entered: entered, release: release, r: strings.NewReader(hookBody)})
			req.Header.Set("X-Auth-Token", hookSecret)
			r.h.ServeHTTP(httptest.NewRecorder(), req)
		}()
	}
	for i := 0; i < inFlight; i++ {
		<-entered
	}
	before, _ := m.Receipts("hook")
	w := r.hook("POST", "/api/integrations/hook/webhook", hookSecret, "", hookBody)
	close(release)
	wg.Wait()
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("a post while %d others are in flight: status %d", inFlight, w.Code)
	}
	after, _ := m.Receipts("hook")
	if len(after) != len(before)+inFlight {
		t.Fatalf("receipts %d before the limited post, %d after the four finished", len(before), len(after))
	}
	// Once they are done the instance takes posts again.
	r.want(r.hook("POST", "/api/integrations/hook/webhook", hookSecret, "", hookBody), http.StatusAccepted)
}

func TestWebhookEndpointUnknownIdsDoNotDrainGlobalBudget(t *testing.T) {
	r, _ := hookRig(t)
	r.st.EnsureNode("host1", "host", "manual")
	for i := 0; i < 300; i++ {
		w := r.hook("POST", "/api/integrations/nope/webhook", hookSecret, "", hookBody)
		if w.Code != http.StatusNotFound {
			t.Fatalf("post %d to an unknown id: status %d", i, w.Code)
		}
		w = r.hook("POST", "/api/integrations/nas/webhook", hookSecret, "", hookBody)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("post %d to a push instance: status %d", i, w.Code)
		}
	}
	r.want(r.hook("POST", "/api/integrations/hook/webhook", hookSecret, "", hookBody), http.StatusAccepted)
}

func TestWebhookEndpointBadSecretFloodLeavesValidBudget(t *testing.T) {
	r, _ := hookRig(t)
	r.st.EnsureNode("host1", "host", "manual")
	limited := 0
	for i := 0; i < 200; i++ {
		if r.hook("POST", "/api/integrations/hook/webhook", "wrong", "", hookBody).Code == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("the bad-secret flood was never limited")
	}
	for i := 0; i < 20; i++ {
		if w := r.hook("POST", "/api/integrations/hook/webhook", hookSecret, "", hookBody); w.Code != http.StatusAccepted {
			t.Fatalf("valid post %d after the flood: status %d", i, w.Code)
		}
	}
}

func TestWebhookEndpointSlowBodyFreesItsSlot(t *testing.T) {
	defer api.SetWebhookReadTimeout(300 * time.Millisecond)()
	r, _ := hookRig(t)
	r.st.EnsureNode("host1", "host", "manual")
	srv := httptest.NewServer(r.h)
	defer srv.Close()
	// Four senders announce a body and never finish it, which fills the
	// instance's slots.
	var conns []net.Conn
	for i := 0; i < 4; i++ {
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		fmt.Fprintf(c, "POST /api/integrations/hook/webhook HTTP/1.1\r\nHost: x\r\nX-Auth-Token: %s\r\nContent-Length: 1000\r\n\r\n{", hookSecret)
		conns = append(conns, c)
	}
	for i, c := range conns {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.Read(make([]byte, 1)); err == nil {
			continue
		} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Fatalf("slow sender %d still holds its connection after the read deadline", i)
		}
	}
	req, err := http.NewRequest("POST", srv.URL+"/api/integrations/hook/webhook", strings.NewReader(hookBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Auth-Token", hookSecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("a post after the slow senders timed out: status %d, want 202", resp.StatusCode)
	}
}
