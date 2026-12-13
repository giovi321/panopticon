package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

// fakeTests is a TestResults with fixed answers.
type fakeTests map[string][]TestResult

func (f fakeTests) Recent(fp string) []TestResult { return f[fp] }

func oidcDraft() Effective {
	return Effective{Mode: "oidc", PublicURL: "https://panopticon.example.net", OIDC: &config.OIDC{
		Issuer: "https://idp.example.net", ClientID: "panopticon", ClientSecret: "s3cret",
		RedirectURL: "https://panopticon.example.net/auth/callback", AdminGroups: []string{"ops"}}}
}

func localCur() Effective { return Effective{Mode: "local"} }

func passed(d Effective, user, role string, allowed bool) fakeTests {
	return fakeTests{d.Fingerprint(): {{Draft: d.Fingerprint(), Username: user, Allowed: allowed, Role: role, At: time.Now()}}}
}

func okReauth() error { return nil }

var localAdmin = Principal{Name: "admin1", Role: "admin", Method: "local", SessionHash: "h"}

func wantRule(t *testing.T, err error, rule, words string) {
	t.Helper()
	var se *SwitchError
	if !errors.As(err, &se) {
		t.Fatalf("error = %v, want a SwitchError for rule %q", err, rule)
	}
	if se.Rule != rule || !strings.Contains(se.Error(), words) {
		t.Fatalf("rule %q: %q; want rule %q containing %q", se.Rule, se.Error(), rule, words)
	}
}

func TestCheckSwitchRule1DraftValidated(t *testing.T) {
	for name, mut := range map[string]func(*Effective){
		"no issuer":    func(e *Effective) { e.OIDC.Issuer = "" },
		"no client id": func(e *Effective) { e.OIDC.ClientID = "" },
		"no secret":    func(e *Effective) { e.OIDC.ClientSecret = "" },
		"no redirect":  func(e *Effective) { e.OIDC.RedirectURL = "" },
	} {
		d := oidcDraft()
		mut(&d)
		err := CheckSwitch(localCur(), d, localAdmin, passed(d, "admin1", "admin", true), AdminCounts{Env: 1}, okReauth)
		wantRule(t, err, "draft", "needs")
		_ = name
	}
	d := oidcDraft()
	d.OIDC.RedirectURL = "https://other.example.net/auth/callback"
	err := CheckSwitch(localCur(), d, localAdmin, passed(d, "admin1", "admin", true), AdminCounts{Env: 1}, okReauth)
	wantRule(t, err, "draft", "public URL")
	d.PublicURL = ""
	if err := CheckSwitch(localCur(), d, localAdmin, passed(d, "admin1", "admin", true), AdminCounts{Env: 1}, okReauth); err != nil {
		t.Fatalf("no public URL set, any redirect host: %v", err)
	}
}

func TestCheckSwitchRule2NeedsATestOfTheSameDraft(t *testing.T) {
	d := oidcDraft()
	err := CheckSwitch(localCur(), d, localAdmin, fakeTests{}, AdminCounts{Env: 1}, okReauth)
	wantRule(t, err, "test", "Test sign-in")

	// A test of other values does not count.
	other := oidcDraft()
	other.OIDC.AdminGroups = []string{"everyone"}
	err = CheckSwitch(localCur(), d, localAdmin, passed(other, "admin1", "admin", true), AdminCounts{Env: 1}, okReauth)
	wantRule(t, err, "test", "Test sign-in")

	// The same values, tested: the switch goes through.
	if err := CheckSwitch(localCur(), d, localAdmin, passed(d, "admin1", "admin", true), AdminCounts{Env: 1}, okReauth); err != nil {
		t.Fatalf("tested draft refused: %v", err)
	}
	// A user the test did not let in, or one who would be a viewer, is refused.
	err = CheckSwitch(localCur(), d, localAdmin, passed(d, "robin", "viewer", true), AdminCounts{Env: 1}, okReauth)
	wantRule(t, err, "test", "viewer")
	err = CheckSwitch(localCur(), d, localAdmin, passed(d, "robin", "", false), AdminCounts{Env: 1}, okReauth)
	wantRule(t, err, "test", "allowed group")
}

func TestCheckSwitchTestBoundToEveryOIDCField(t *testing.T) {
	base := oidcDraft()
	fp := base.Fingerprint()
	for name, mut := range map[string]func(*Effective){
		"issuer":    func(e *Effective) { e.OIDC.Issuer = "https://idp2.example.net" },
		"client id": func(e *Effective) { e.OIDC.ClientID = "x" },
		"secret":    func(e *Effective) { e.OIDC.ClientSecret = "other" },
		"redirect":  func(e *Effective) { e.OIDC.RedirectURL = "https://panopticon.example.net/auth/cb" },
		"scopes":    func(e *Effective) { e.OIDC.Scopes = []string{"openid"} },
		"allowed":   func(e *Effective) { e.OIDC.AllowedGroups = []string{"a"} },
		"admin":     func(e *Effective) { e.OIDC.AdminGroups = []string{"b"} },
	} {
		d := oidcDraft()
		mut(&d)
		if d.Fingerprint() == fp {
			t.Errorf("changing %s keeps the fingerprint", name)
		}
	}
	d := oidcDraft()
	d.OIDC.Name = "Company SSO"
	if d.Fingerprint() != fp {
		t.Error("the label on the sign-in page must not need a new test")
	}
}

func TestCheckSwitchRule3ToOIDCNeedsWayBack(t *testing.T) {
	d := oidcDraft()
	err := CheckSwitch(localCur(), d, localAdmin, passed(d, "admin1", "admin", true), AdminCounts{Admins: 2}, okReauth)
	wantRule(t, err, "way_back", "environment user")
	// An enabled admin with a password, or an env user, is a way back.
	for _, c := range []AdminCounts{{Env: 1}, {Admins: 1, WithPassword: 1}} {
		if err := CheckSwitch(localCur(), d, localAdmin, passed(d, "admin1", "admin", true), c, okReauth); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestCheckSwitchRule4ToLocalNeedsFormAdmin(t *testing.T) {
	cur := oidcDraft()
	oidcActor := Principal{Name: "alex", Role: "admin", Method: "oidc", SessionHash: "h"}
	err := CheckSwitch(cur, localCur(), oidcActor, fakeTests{}, AdminCounts{Admins: 1}, okReauth)
	wantRule(t, err, "way_back", "password")
	if err := CheckSwitch(cur, localCur(), oidcActor, fakeTests{}, AdminCounts{Admins: 2, WithPassword: 1}, okReauth); err != nil {
		t.Fatalf("a local admin exists: %v", err)
	}
	// Switching to local needs no test.
}

func TestCheckSwitchRule5Reauth(t *testing.T) {
	d := oidcDraft()
	wrong := errors.New("Current password is wrong")
	err := CheckSwitch(localCur(), d, localAdmin, passed(d, "admin1", "admin", true), AdminCounts{Env: 1}, func() error { return wrong })
	if !errors.Is(err, wrong) {
		t.Fatalf("reauth error lost: %v", err)
	}
	// A dry run passes no check (nil): the other rules still run.
	if err := CheckSwitch(localCur(), d, localAdmin, passed(d, "admin1", "admin", true), AdminCounts{Env: 1}, nil); err != nil {
		t.Fatal(err)
	}
	// A reauth that fails is not run when an earlier rule already refused.
	called := false
	err = CheckSwitch(localCur(), d, localAdmin, fakeTests{}, AdminCounts{Env: 1}, func() error { called = true; return nil })
	wantRule(t, err, "test", "Test sign-in")
	if called {
		t.Error("the password was checked although the draft was already refused")
	}
}

func TestCheckSwitchNothingToCheckWhenUnchanged(t *testing.T) {
	d := oidcDraft()
	boom := func() error { return errors.New("must not run") }
	if err := CheckSwitch(d, d, localAdmin, fakeTests{}, AdminCounts{}, boom); err != nil {
		t.Fatalf("no change: %v", err)
	}
	// A change that leaves OIDC off needs no test and no password.
	a, b := localCur(), localCur()
	b.OIDC = &config.OIDC{Issuer: "https://idp.example.net"}
	if err := CheckSwitch(a, b, localAdmin, fakeTests{}, AdminCounts{}, boom); err != nil {
		t.Fatalf("draft values in local mode: %v", err)
	}
	// both to oidc keeps the same provider values: no new test.
	cur := oidcDraft()
	cur.Mode = "both"
	if err := CheckSwitch(cur, oidcDraft(), localAdmin, fakeTests{}, AdminCounts{Env: 1}, okReauth); err != nil {
		t.Fatalf("both to oidc: %v", err)
	}
}

// Review focus 1: switching to oidc while signed in through the provider as a
// user who would end up a viewer is refused, so the owner cannot demote
// themselves out.
func TestSwitchToOIDCRefusedWhenSignedInOIDCUserWouldBeViewer(t *testing.T) {
	cur := oidcDraft()
	cur.Mode = "both"
	cur.OIDC.AdminGroups = nil // everyone is an admin today
	d := oidcDraft()           // admin_groups: ops
	me := Principal{Name: "alex", Role: "admin", Method: "oidc", SessionHash: "h"}
	err := CheckSwitch(cur, d, me, passed(d, "alex", "viewer", true), AdminCounts{Env: 1}, okReauth)
	wantRule(t, err, "test", "viewer")
	// The test was made by somebody else (an admin): the signed-in OIDC user
	// has not been shown to keep admin.
	err = CheckSwitch(cur, d, me, passed(d, "robin", "admin", true), AdminCounts{Env: 1}, okReauth)
	wantRule(t, err, "test", "your own account")
	// Tested as themselves, an admin: allowed.
	if err := CheckSwitch(cur, d, me, passed(d, "alex", "admin", true), AdminCounts{Env: 1}, okReauth); err != nil {
		t.Fatalf("%v", err)
	}
	// Any one of several results may be the admin one.
	tests := fakeTests{d.Fingerprint(): {
		{Username: "alex", Role: "viewer", Allowed: true}, {Username: "alex", Role: "admin", Allowed: true}}}
	if err := CheckSwitch(cur, d, me, tests, AdminCounts{Env: 1}, okReauth); err != nil {
		t.Fatalf("%v", err)
	}
}

func TestCheckLastAdmin(t *testing.T) {
	admin := store.User{Username: "admin1", Source: "local", Role: "admin"}
	viewer := store.User{Username: "v", Source: "local", Role: "viewer"}
	off := store.User{Username: "gone", Source: "local", Role: "admin", Disabled: true}
	for _, ch := range []AdminChange{ChangeDisable, ChangeDelete, ChangeDemote} {
		if err := CheckLastAdmin(AdminCounts{Admins: 1}, admin, ch); err == nil || !strings.Contains(err.Error(), "last") {
			t.Errorf("change %d of the only admin: %v", ch, err)
		}
		if err := CheckLastAdmin(AdminCounts{Admins: 2}, admin, ch); err != nil {
			t.Errorf("change %d with a second admin: %v", ch, err)
		}
		// An environment user counts as an admin.
		if err := CheckLastAdmin(AdminCounts{Env: 1, Admins: 1}, admin, ch); err != nil {
			t.Errorf("change %d with an env user: %v", ch, err)
		}
		// A viewer or an already disabled admin is not the last one.
		for _, u := range []store.User{viewer, off} {
			if err := CheckLastAdmin(AdminCounts{Admins: 1}, u, ch); err != nil {
				t.Errorf("change %d of %s: %v", ch, u.Username, err)
			}
		}
	}
}

func TestAdminCountsCountsEnvAndDatabaseAdmins(t *testing.T) {
	a, st, _ := formApp(t, func(c *config.Auth) {
		c.Basic.Users = []config.BasicUser{{Name: "root1", PasswordHash: mustBcrypt(t, "pw")}}
	})
	addUser(t, st, "admin1", nil)
	addUser(t, st, "admin2", func(u *store.User) { u.Disabled = true })
	addUser(t, st, "viewer1", func(u *store.User) { u.Role = "viewer" })
	addUser(t, st, "sso1", func(u *store.User) { u.Source = "oidc"; u.PasswordHash = "" })
	got, err := a.AdminCounts()
	if err != nil {
		t.Fatal(err)
	}
	if want := (AdminCounts{Env: 1, Admins: 1, WithPassword: 1, Mode: "local"}); got != want {
		t.Fatalf("counts = %+v, want %+v", got, want)
	}
}

func TestSwitchRevokesRefusedMethods(t *testing.T) {
	a, st, _ := formApp(t, nil)
	now := time.Now()
	mk := func(h, user, method string) {
		if err := st.CreateSession(store.Session{IDHash: h, User: user, Method: method, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	mk("o1", "alex", "oidc")
	mk("l1", "admin1", "local")
	mk("e1", "root1", "env")

	// To local: provider sessions end, the others stay.
	me := Principal{Name: "alex", Role: "admin", Method: "oidc", SessionHash: "o1"}
	n, out, err := a.ApplySwitch(Effective{Mode: "oidc"}, Effective{Mode: "local"}, me)
	if err != nil || n != 1 || !out {
		t.Fatalf("to local: %d signedOut=%v %v", n, out, err)
	}
	for h, want := range map[string]bool{"o1": true, "l1": false, "e1": false} {
		if s, _, _ := st.SessionByHash(h); s.Revoked() != want {
			t.Errorf("after local: %s revoked = %v", h, s.Revoked())
		}
	}
	// To oidc: local-account sessions end; the environment user's stays (the
	// form still takes environment users in every mode).
	mk("o2", "alex", "oidc")
	me = Principal{Name: "admin1", Role: "admin", Method: "local", SessionHash: "l1"}
	n, out, err = a.ApplySwitch(Effective{Mode: "local"}, Effective{Mode: "oidc"}, me)
	if err != nil || n != 1 || !out {
		t.Fatalf("to oidc: %d signedOut=%v %v", n, out, err)
	}
	for h, want := range map[string]bool{"o2": false, "l1": true, "e1": false} {
		if s, _, _ := st.SessionByHash(h); s.Revoked() != want {
			t.Errorf("after oidc: %s revoked = %v", h, s.Revoked())
		}
	}
	// To both: nothing is refused. A save that keeps the mode revokes nothing.
	n, out, err = a.ApplySwitch(Effective{Mode: "oidc"}, Effective{Mode: "both"}, me)
	if err != nil || n != 0 || out {
		t.Fatalf("to both: %d %v %v", n, out, err)
	}
	mk("l2", "admin1", "local")
	if n, _, _ := a.ApplySwitch(Effective{Mode: "oidc"}, Effective{Mode: "oidc"}, me); n != 0 {
		t.Fatalf("same mode revoked %d", n)
	}
	// The switch is in the audit log.
	ev, _ := st.AuthEvents(store.AuthEventFilter{Event: EventModeChanged})
	if len(ev) != 3 {
		t.Fatalf("mode change events: %+v", ev)
	}
}

func TestSwitchRevokesCurrentSessionOnlyWhenRefused(t *testing.T) {
	a, st, _ := formApp(t, nil)
	now := time.Now()
	st.CreateSession(store.Session{IDHash: "l1", User: "admin1", Method: "local", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)})
	me := Principal{Name: "admin1", Role: "admin", Method: "local", SessionHash: "l1"}
	if _, out, _ := a.ApplySwitch(Effective{Mode: "oidc"}, Effective{Mode: "local"}, me); out {
		t.Error("a local session is still accepted in local mode")
	}
}

// ---- the test flow ----

func flowApp(t *testing.T, mode string) (*Authenticator, *store.Store, *httptest.Server, *fakeIdP) {
	t.Helper()
	idp := newIdP(t, []string{"monitoring-users", "ops"})
	st := testStore(t)
	a, err := New(t.Context(), config.Auth{Mode: mode, SessionTTL: config.Duration{Duration: time.Hour}}, st, quiet)
	if err != nil {
		t.Fatal(err)
	}
	var app *httptest.Server
	mux := http.NewServeMux()
	a.Routes(mux)
	mux.HandleFunc("/auth/start-test", func(w http.ResponseWriter, r *http.Request) {
		d := config.OIDC{Issuer: idp.srv.URL, ClientID: "panopticon", ClientSecret: "s", RedirectURL: app.URL + "/auth/callback",
			AllowedGroups: strings.Split(r.URL.Query().Get("allowed"), ","), AdminGroups: strings.Split(r.URL.Query().Get("admin"), ",")}
		id, u, err := a.StartOIDCTest(w, r, d, "admin1")
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		io_ := id + "\n" + u
		w.Write([]byte(io_))
	})
	app = httptest.NewServer(a.Middleware(mux))
	t.Cleanup(app.Close)
	return a, st, app, idp
}

func runTest(t *testing.T, app *httptest.Server, query string) (id string, code int, body string) {
	t.Helper()
	c := browser()
	resp, err := c.Get(app.URL + "/auth/start-test?" + query)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 4096)
	n, _ := resp.Body.Read(b)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("start: %d %s", resp.StatusCode, b[:n])
	}
	parts := strings.SplitN(string(b[:n]), "\n", 2)
	code, body = get(t, c, parts[1])
	return parts[0], code, body
}

func TestTestFlowCreatesNoSession(t *testing.T) {
	a, st, app, _ := flowApp(t, "local")
	id, code, body := runTest(t, app, "allowed=monitoring-users&admin=ops")
	if code != 200 || !strings.Contains(body, "Test finished") {
		t.Fatalf("callback: %d %q", code, body)
	}
	res, ok := a.TestStatus(id)
	if !ok || !res.Done || res.Username != "alex" || !res.Allowed || res.Role != "admin" || len(res.Groups) != 2 {
		t.Fatalf("result: %+v %v", res, ok)
	}
	// No session, no cookie that signs in, no user row.
	if ss, _ := st.UserSessions("alex", "oidc"); len(ss) != 0 {
		t.Fatalf("test flow created sessions: %+v", ss)
	}
	if us, _ := st.Users(); len(us) != 0 {
		t.Fatalf("test flow created users: %+v", us)
	}
	// The mode is local, so the provider sign-in itself stays off.
	if w := do(a.Middleware(http.NotFoundHandler()), "GET", "/auth/login", nil); w.Code != 404 {
		t.Errorf("login while local = %d", w.Code)
	}
}

func TestTestFlowRecordsViewerAndNotAllowed(t *testing.T) {
	a, st, app, _ := flowApp(t, "local")
	id, _, _ := runTest(t, app, "allowed=monitoring-users&admin=nobody")
	if res, _ := a.TestStatus(id); !res.Done || res.Role != "viewer" || !res.Allowed {
		t.Fatalf("viewer: %+v", res)
	}
	id, _, _ = runTest(t, app, "allowed=finance&admin=ops")
	if res, _ := a.TestStatus(id); !res.Done || res.Allowed {
		t.Fatalf("not allowed: %+v", res)
	}
	if us, _ := st.Users(); len(us) != 0 {
		t.Fatalf("users: %+v", us)
	}
}

func TestTestResultIsBoundToTheDraftAndExpires(t *testing.T) {
	a, _, app, _ := flowApp(t, "local")
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return now }
	id, _, _ := runTest(t, app, "allowed=monitoring-users&admin=ops")
	res, _ := a.TestStatus(id)

	if got := a.Recent(res.Draft); len(got) != 1 {
		t.Fatalf("recent for the tested draft: %+v", got)
	}
	if got := a.Recent("another-draft"); len(got) != 0 {
		t.Fatalf("recent for another draft: %+v", got)
	}
	now = now.Add(9 * time.Minute)
	if got := a.Recent(res.Draft); len(got) != 1 {
		t.Fatalf("still valid at 9 minutes: %+v", got)
	}
	now = now.Add(2 * time.Minute)
	if got := a.Recent(res.Draft); len(got) != 0 {
		t.Fatalf("valid after 10 minutes: %+v", got)
	}
	if _, ok := a.TestStatus(id); ok {
		t.Fatal("the entry outlives its 10 minutes")
	}
}

func TestTestFlowUnfinishedAndUnreachable(t *testing.T) {
	a, _, app, idp := flowApp(t, "local")
	c := browser()
	resp, _ := c.Get(app.URL + "/auth/start-test?allowed=x&admin=y")
	b := make([]byte, 1024)
	n, _ := resp.Body.Read(b)
	resp.Body.Close()
	id := strings.SplitN(string(b[:n]), "\n", 2)[0]
	if res, ok := a.TestStatus(id); !ok || res.Done {
		t.Fatalf("before the provider answers: %+v %v", res, ok)
	}
	if _, ok := a.TestStatus("nope"); ok {
		t.Fatal("unknown id found")
	}
	idp.srv.Close()
	if resp, _ := c.Get(app.URL + "/auth/start-test?allowed=x&admin=y"); resp.StatusCode != 400 {
		t.Fatalf("unreachable provider: %d", resp.StatusCode)
	}
}

func TestTestFlowCallbackNeedsItsCookie(t *testing.T) {
	a, _, app, _ := flowApp(t, "local")
	c := browser()
	resp, _ := c.Get(app.URL + "/auth/start-test?allowed=monitoring-users&admin=ops")
	b := make([]byte, 4096)
	n, _ := resp.Body.Read(b)
	resp.Body.Close()
	parts := strings.SplitN(string(b[:n]), "\n", 2)
	// Another browser (no cookie) follows the provider URL: refused.
	code, body := get(t, browser(), parts[1])
	if code != 400 || !strings.Contains(body, "expired") {
		t.Fatalf("other browser: %d %q", code, body)
	}
	if res, _ := a.TestStatus(parts[0]); res.Done {
		t.Fatal("test finished without its cookie")
	}
}

// ---- re-authentication ----

func reauthReq(addr string) *http.Request {
	r := httptest.NewRequest("POST", "/api/config/x", nil)
	r.RemoteAddr = addr + ":4000"
	return r
}

func TestReauthLocalPassword(t *testing.T) {
	a, st, _ := formApp(t, nil)
	addUser(t, st, "admin1", nil)
	me := Principal{Name: "admin1", Role: "admin", Method: "local", SessionHash: "h"}
	if err := a.Reauth(reauthReq("192.0.2.10"), me, goodPW); err != nil {
		t.Fatalf("right password: %v", err)
	}
	if err := a.Reauth(reauthReq("192.0.2.10"), me, ""); !errors.Is(err, ErrPasswordNeeded) {
		t.Fatalf("empty password: %v", err)
	}
	err := a.Reauth(reauthReq("192.0.2.10"), me, "not the password")
	if !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	ev, _ := st.AuthEvents(store.AuthEventFilter{Event: EventReauthFailed})
	if len(ev) != 1 || ev[0].Subject != "admin1" || ev[0].Outcome != "failed" || ev[0].Remote != "192.0.2.10" || strings.Contains(ev[0].Detail, "not the password") {
		t.Fatalf("auth event: %+v", ev)
	}
}

func TestReauthWrongPasswordCountsTowardsLockout(t *testing.T) {
	a, st, h := formApp(t, nil)
	addUser(t, st, "admin1", nil)
	me := Principal{Name: "admin1", Role: "admin", Method: "local", SessionHash: "h"}
	for i := 0; i < 5; i++ {
		a.Reauth(reauthReq("192.0.2.10"), me, "wrong password here")
	}
	// The account is locked now: the right password fails the form and the check.
	if w := signInForm(h, "192.0.2.77", "admin1", goodPW); w.Code != 401 {
		t.Fatalf("locked account signed in: %d", w.Code)
	}
	if err := a.Reauth(reauthReq("192.0.2.11"), me, goodPW); err == nil {
		t.Fatal("locked account passed re-authentication")
	}
	ev, _ := st.AuthEvents(store.AuthEventFilter{Event: EventAccountLocked})
	if len(ev) != 1 {
		t.Fatalf("lock events: %+v", ev)
	}
}

func TestReauthWrongPasswordCountsTowardsAddressLimit(t *testing.T) {
	a, st, _ := formApp(t, nil)
	addUser(t, st, "admin1", nil)
	me := Principal{Name: "admin1", Role: "admin", Method: "local", SessionHash: "h"}
	addr := "192.0.2.50"
	for i := 0; i < addrMaxFails; i++ {
		a.addrs.reserve(netip.MustParseAddr(addr), a.Now()) // earlier sign-in failures from this address
	}
	err := a.Reauth(reauthReq(addr), me, goodPW)
	if !errors.Is(err, ErrReauthBlocked) {
		t.Fatalf("blocked address: %v", err)
	}
}

func TestReauthEnvAndOIDC(t *testing.T) {
	a, st, _ := formApp(t, func(c *config.Auth) {
		c.Basic.Users = []config.BasicUser{{Name: "root1", PasswordHash: mustBcrypt(t, "env-pw")}}
	})
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return now }
	// Basic credentials on the request already proved the password.
	if err := a.Reauth(reauthReq("192.0.2.10"), Principal{Name: "root1", Role: "admin", Method: "env"}, ""); err != nil {
		t.Fatalf("basic env admin: %v", err)
	}
	// An env user signed in with the form needs the password.
	envSess := Principal{Name: "root1", Role: "admin", Method: "env", SessionHash: "e"}
	if err := a.Reauth(reauthReq("192.0.2.10"), envSess, "env-pw"); err != nil {
		t.Fatalf("env session right password: %v", err)
	}
	if err := a.Reauth(reauthReq("192.0.2.10"), envSess, "bad"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("env session wrong password: %v", err)
	}
	// An OIDC user must have signed in in the last 15 minutes.
	st.CreateSession(store.Session{IDHash: "o1", User: "alex", Method: "oidc", CreatedAt: now.Add(-14 * time.Minute), LastSeenAt: now, ExpiresAt: now.Add(time.Hour)})
	st.CreateSession(store.Session{IDHash: "o2", User: "alex", Method: "oidc", CreatedAt: now.Add(-16 * time.Minute), LastSeenAt: now, ExpiresAt: now.Add(time.Hour)})
	if err := a.Reauth(reauthReq("192.0.2.10"), Principal{Name: "alex", Role: "admin", Method: "oidc", SessionHash: "o1"}, ""); err != nil {
		t.Fatalf("recent oidc sign-in: %v", err)
	}
	if err := a.Reauth(reauthReq("192.0.2.10"), Principal{Name: "alex", Role: "admin", Method: "oidc", SessionHash: "o2"}, ""); !errors.Is(err, ErrSignInStale) {
		t.Fatalf("old oidc sign-in: %v", err)
	}
}

func TestCountAdminsPerMode(t *testing.T) {
	users := []store.User{
		{Username: "l1", Source: "local", Role: "admin", PasswordHash: "h"},
		{Username: "l2", Source: "local", Role: "admin"}, // no password
		{Username: "l3", Source: "local", Role: "admin", PasswordHash: "h", Disabled: true},
		{Username: "o1", Source: "oidc", Role: "admin"},
		{Username: "o2", Source: "oidc", Role: "admin", Disabled: true},
		{Username: "v1", Source: "oidc", Role: "viewer"},
	}
	for mode, want := range map[string]AdminCounts{
		"local": {Env: 1, Admins: 1, WithPassword: 1, Mode: "local"},
		"oidc":  {Env: 1, Admins: 1, WithPassword: 1, Mode: "oidc"},
		"both":  {Env: 1, Admins: 3, WithPassword: 1, Mode: "both"},
	} {
		if got := CountAdmins(mode, 1, users); got != want {
			t.Errorf("%s: %+v, want %+v", mode, got, want)
		}
	}
}

func TestCheckLastAdminCountsOnlyThoseWhoCanSignIn(t *testing.T) {
	local := store.User{Username: "l1", Source: "local", Role: "admin", PasswordHash: "h"}
	sso := store.User{Username: "o1", Source: "oidc", Role: "admin"}
	users := []store.User{local, sso}
	// local mode: the provider admin cannot sign in, so the local one is the last.
	c := CountAdmins("local", 0, users)
	if err := CheckLastAdmin(c, local, ChangeDisable); err == nil {
		t.Error("local mode: the only local admin may be disabled")
	}
	if err := CheckLastAdmin(c, sso, ChangeDelete); err != nil {
		t.Errorf("local mode: a provider admin is not usable, deleting is fine: %v", err)
	}
	// oidc mode: the reverse.
	c = CountAdmins("oidc", 0, users)
	if err := CheckLastAdmin(c, sso, ChangeDemote); err == nil {
		t.Error("oidc mode: the only provider admin may be demoted")
	}
	if err := CheckLastAdmin(c, local, ChangeDisable); err != nil {
		t.Errorf("oidc mode: a local admin is not usable: %v", err)
	}
	// both: either one can go while the other stays.
	c = CountAdmins("both", 0, users)
	if err := CheckLastAdmin(c, local, ChangeDisable); err != nil {
		t.Errorf("both: %v", err)
	}
	// An environment user keeps every mode safe.
	if err := CheckLastAdmin(CountAdmins("oidc", 1, users), sso, ChangeDelete); err != nil {
		t.Errorf("env user present: %v", err)
	}
}
