package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

const maxTests = 50

// oidcTest is a provider test: a sign-in at the provider with draft values
// that creates no session and no user. It lives in memory for 10 minutes.
type oidcTest struct {
	id       string
	by       string
	fp       string
	draft    config.OIDC
	provider *oidc.Provider
	created  time.Time
	res      TestResult
	done     bool
	errMsg   string
}

// expires is 10 minutes after the test finished, or after it started while it
// waits for the provider.
func (t *oidcTest) expires() time.Time {
	if t.done {
		return t.res.At.Add(testValidFor)
	}
	return t.created.Add(testValidFor)
}

// TestStatus is what GET /api/auth/oidc/test/{id} shows. Error is set when the
// provider refused or the answer could not be used.
type TestStatus struct {
	Done     bool     `json:"done"`
	Username string   `json:"username,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	Allowed  bool     `json:"allowed"`
	Role     string   `json:"role,omitempty"`
	Error    string   `json:"error,omitempty"`
	// By is who started the test.
	By string `json:"-"`
	// Draft is the fingerprint of the tested values.
	Draft string `json:"-"`
}

// purgeTests drops the tests whose 10 minutes are over. The caller holds a.mu.
func (a *Authenticator) purgeTests(now time.Time) {
	for id, t := range a.tests {
		if now.After(t.expires()) {
			delete(a.tests, id)
		}
	}
}

func (a *Authenticator) testEntry(id string) *oidcTest {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgeTests(a.Now())
	return a.tests[id]
}

// StartOIDCTest begins a provider test with the draft values: it reads the
// provider's discovery document, sets the cookie that ties the test to this
// browser, and returns the test id and the provider's sign-in address. The
// provider sends the browser back to /auth/callback, which records the result
// and creates no session. by names the administrator who started it.
func (a *Authenticator) StartOIDCTest(w http.ResponseWriter, r *http.Request, draft config.OIDC, by string) (id, authURL string, err error) {
	if err := (Effective{Mode: "oidc", OIDC: &draft}).Validate(); err != nil {
		return "", "", err
	}
	dctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(dctx, draft.Issuer)
	if err != nil {
		a.log.Warn("oidc test: provider not reachable", "issuer", draft.Issuer, "err", err)
		return "", "", fmt.Errorf("The provider at %s cannot be reached, or it does not publish an OpenID configuration", draft.Issuer)
	}
	now := a.Now()
	id, state := random(), random()
	f := flowData{Nonce: random(), Verifier: oauth2.GenerateVerifier(), Next: "/", Exp: now.Add(flowTTL), Test: id}
	a.mu.Lock()
	a.purgeTests(now)
	for k, v := range a.flows {
		if now.After(v.Exp) {
			delete(a.flows, k)
		}
	}
	if len(a.tests) >= maxTests || len(a.flows) >= maxFlows {
		a.mu.Unlock()
		return "", "", errors.New("Too many tests in progress. Try again in a few minutes")
	}
	a.tests[id] = &oidcTest{id: id, by: by, fp: fingerprint(&draft), draft: draft, provider: p, created: now}
	a.flows[state] = f
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: state, Path: "/", MaxAge: int(flowTTL.Seconds()),
		HttpOnly: true, Secure: a.secure(r), SameSite: http.SameSiteLaxMode})
	return id, oauthConfig(p, &draft).AuthCodeURL(state, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier)), nil
}

// finishTest records the answer of a test, or the reason it failed.
func (a *Authenticator) finishTest(id string, res TestResult, errMsg string) {
	a.mu.Lock()
	t := a.tests[id]
	if t == nil || t.done {
		a.mu.Unlock()
		return
	}
	res.Draft, res.At, res.By = t.fp, a.Now(), t.by
	t.res, t.done, t.errMsg = res, true, errMsg
	by := t.by
	a.mu.Unlock()
	detail := fmt.Sprintf("allowed=%v role=%s", res.Allowed, res.Role)
	if errMsg != "" {
		detail = errMsg
	}
	a.audit(store.AuthEvent{Event: EventOIDCTest, Actor: auditName(by), Subject: auditName(res.Username), Method: "oidc", Outcome: outcome(errAs(errMsg)), Detail: detail})
}

func errAs(msg string) error {
	if msg == "" {
		return nil
	}
	return errors.New(msg)
}

// TestStatus reports a test: ok is false for an id that is unknown or whose
// 10 minutes are over.
func (a *Authenticator) TestStatus(id string) (TestStatus, bool) {
	t := a.testEntry(id)
	if t == nil {
		return TestStatus{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return TestStatus{Done: t.done, Username: t.res.Username, Groups: slices.Clone(t.res.Groups),
		Allowed: t.res.Allowed, Role: t.res.Role, Error: t.errMsg, Draft: t.fp, By: t.by}, true
}

// Recent returns the finished tests of the draft with this fingerprint that
// are still valid, newest first. A test that failed is not a result.
func (a *Authenticator) Recent(fp string) []TestResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgeTests(a.Now())
	var out []TestResult
	for _, t := range a.tests {
		if t.done && t.errMsg == "" && t.fp == fp {
			out = append(out, t.res)
		}
	}
	slices.SortFunc(out, func(x, y TestResult) int { return y.At.Compare(x.At) })
	return out
}

var _ TestResults = (*Authenticator)(nil)
