package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

const acctPassword = "correct horse battery staple"

// acctRig serves the real Handler with sign-in on, a database and the users
// alex (admin), sam (viewer) and, optionally, the environment user ops.
type acctRig struct {
	t      *testing.T
	db     *store.Store
	a      *auth.Authenticator
	h      http.Handler
	cookie map[string]*http.Cookie
	hash   string
}

func newAcctRig(t *testing.T, env bool, mut func(*config.Auth)) *acctRig {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := config.Auth{SessionTTL: config.Duration{Duration: time.Hour}, SessionMax: config.Duration{Duration: 3 * time.Hour}}
	if env {
		b, _ := bcrypt.GenerateFromPassword([]byte(acctPassword), bcrypt.MinCost)
		cfg.Basic.Users = []config.BasicUser{{Name: "ops", PasswordHash: string(b)}}
	}
	if mut != nil {
		mut(&cfg)
	}
	a, err := auth.New(t.Context(), cfg, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.Hash(acctPassword)
	if err != nil {
		t.Fatal(err)
	}
	r := &acctRig{t: t, db: db, a: a, cookie: map[string]*http.Cookie{}, hash: hash}
	for name, role := range map[string]string{"alex": "admin", "sam": "viewer"} {
		if _, err := db.CreateUser(store.User{Username: name, Source: "local", Role: role, PasswordHash: hash}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now
	srv := &Server{State: state.New(now, 5*time.Minute), Now: now, Auth: a, Accounts: db}
	r.h = srv.Handler()
	return r
}

// login starts a session for user and returns its cookie.
func (r *acctRig) login(user string) *http.Cookie {
	r.t.Helper()
	w := httptest.NewRecorder()
	if err := r.a.StartSession(w, httptest.NewRequest("POST", "/", nil), user, "local"); err != nil {
		r.t.Fatal(err)
	}
	return w.Result().Cookies()[0]
}

func (r *acctRig) as(user string) *http.Cookie {
	if r.cookie[user] == nil {
		r.cookie[user] = r.login(user)
	}
	return r.cookie[user]
}

func (r *acctRig) doCookie(ck *http.Cookie, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	if body == "" {
		body = "{}"
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if ck != nil {
		req.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value})
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func (r *acctRig) do(user, method, path, body string) *httptest.ResponseRecorder {
	r.t.Helper()
	return r.doCookie(r.as(user), method, path, body, nil)
}

func (r *acctRig) id(name string) string {
	r.t.Helper()
	u, ok, err := r.db.UserByName(name)
	if err != nil || !ok {
		r.t.Fatalf("user %s: %v %v", name, ok, err)
	}
	return id64(u.ID)
}

func id64(n int64) string { b, _ := json.Marshal(n); return string(b) }

func (r *acctRig) wantCode(w *httptest.ResponseRecorder, code int) {
	r.t.Helper()
	if w.Code != code {
		r.t.Fatalf("status %d, want %d: %s", w.Code, code, w.Body)
	}
}

type userJSON struct {
	ID                 string `json:"id"`
	Username           string `json:"username"`
	Source             string `json:"source"`
	Role               string `json:"role"`
	Disabled           bool   `json:"disabled"`
	MustChangePassword bool   `json:"mustChangePassword"`
	Locked             bool   `json:"locked"`
	ReadOnly           bool   `json:"readOnly"`
	HasPassword        bool   `json:"hasPassword"`
	Password           string `json:"password"`
}

func (r *acctRig) users() map[string]userJSON {
	r.t.Helper()
	w := r.do("alex", "GET", "/api/users", "")
	r.wantCode(w, 200)
	var list []userJSON
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		r.t.Fatalf("%v: %s", err, w.Body)
	}
	m := map[string]userJSON{}
	for _, u := range list {
		m[u.Username] = u
	}
	return m
}

func (r *acctRig) alive(user string) bool {
	return r.doCookie(r.as(user), "GET", "/api/me", "", nil).Code == 200
}

func TestUsersNeverReturnHash(t *testing.T) {
	r := newAcctRig(t, true, nil)
	hashLike := regexp.MustCompile(`(?i)hash|argon2|\$2[aby]\$`)
	check := func(what string, w *httptest.ResponseRecorder) {
		t.Helper()
		if loc := hashLike.FindString(w.Body.String()); loc != "" {
			t.Errorf("%s answers with %q: %s", what, loc, w.Body)
		}
		if strings.Contains(w.Body.String(), r.hash) {
			t.Errorf("%s carries a password hash", what)
		}
	}
	check("list", r.do("alex", "GET", "/api/users", ""))
	w := r.do("alex", "POST", "/api/users", `{"username":"kim","role":"viewer","password":"`+acctPassword+`x"}`)
	r.wantCode(w, 201)
	check("create", w)
	w = r.do("alex", "PATCH", "/api/users/"+r.id("sam"), `{"role":"admin"}`)
	r.wantCode(w, 200)
	check("patch", w)
	check("me", r.do("alex", "GET", "/api/me", ""))
	check("events", r.do("alex", "GET", "/api/auth/events", ""))
	check("reset", r.do("alex", "POST", "/api/users/"+r.id("sam")+"/reset-password", ""))
}

func TestResetShowsPasswordOnce(t *testing.T) {
	r := newAcctRig(t, false, nil)
	w := r.do("alex", "POST", "/api/users/"+r.id("sam")+"/reset-password", "")
	r.wantCode(w, 200)
	var out struct{ Password string }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Password) != 20 {
		t.Fatalf("generated password has %d characters, want 20: %s", len(out.Password), w.Body)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	u, _, _ := r.db.UserByName("sam")
	if !u.MustChangePassword {
		t.Error("reset must set must_change_password")
	}
	if ok, _, err := auth.Verify(u.PasswordHash, out.Password); err != nil || !ok {
		t.Errorf("the stored hash does not match the generated password: %v", err)
	}
	for _, path := range []string{"/api/users", "/api/auth/events"} {
		g := r.do("alex", "GET", path, "")
		r.wantCode(g, 200)
		if strings.Contains(g.Body.String(), out.Password) {
			t.Errorf("GET %s shows the generated password again", path)
		}
	}
	if us := r.users(); us["sam"].Password != "" {
		t.Error("the list carries a password field")
	}
}

func TestOwnPasswordChangeEndsOtherSessions(t *testing.T) {
	r := newAcctRig(t, false, nil)
	cur := r.as("sam")
	other := r.login("sam")
	post := func(body string) *httptest.ResponseRecorder {
		return r.doCookie(cur, "POST", "/api/me/password", body, nil)
	}
	r.wantCode(post(`{"current":"wrong password here","new":"a brand new long passphrase"}`), 403)
	r.wantCode(post(`{"current":"`+acctPassword+`","new":"short"}`), 400)
	r.wantCode(post(`{"current":"`+acctPassword+`","new":"`+acctPassword+`"}`), 400)
	if r.doCookie(other, "GET", "/api/me", "", nil).Code != 200 {
		t.Fatal("a refused change must end nothing")
	}
	w := post(`{"current":"` + acctPassword + `","new":"a brand new long passphrase"}`)
	if w.Code != 200 && w.Code != 204 {
		t.Fatalf("change = %d %s", w.Code, w.Body)
	}
	if c := r.doCookie(other, "GET", "/api/me", "", nil).Code; c != 401 {
		t.Errorf("the other session answers %d after a password change, want 401", c)
	}
	if c := r.doCookie(cur, "GET", "/api/me", "", nil).Code; c != 200 {
		t.Errorf("the session that changed the password answers %d, want 200", c)
	}
	u, _, _ := r.db.UserByName("sam")
	if ok, _, _ := auth.Verify(u.PasswordHash, "a brand new long passphrase"); !ok {
		t.Error("the new password is not stored")
	}
	if u.MustChangePassword {
		t.Error("must_change_password stays set")
	}
	evs, _ := r.db.AuthEvents(store.AuthEventFilter{User: "sam", Event: auth.EventPasswordChange})
	if len(evs) != 1 || evs[0].Actor != "sam" {
		t.Errorf("password_changed events = %+v", evs)
	}
}

func TestOwnPasswordChangeRefusedForNonLocal(t *testing.T) {
	r := newAcctRig(t, true, nil)
	w := r.doCookie(nil, "POST", "/api/me/password", `{"current":"`+acctPassword+`","new":"a brand new long passphrase"}`,
		map[string]string{"Authorization": "Basic " + basic("ops", acctPassword)})
	if w.Code != 403 {
		t.Fatalf("env user changes password: %d %s", w.Code, w.Body)
	}
}

func basic(u, p string) string {
	return base64.StdEncoding.EncodeToString([]byte(u + ":" + p))
}

func TestDisableEndsSessions(t *testing.T) {
	r := newAcctRig(t, false, nil)
	_ = r.as("sam")
	if !r.alive("sam") {
		t.Fatal("setup: session should work")
	}
	w := r.do("alex", "PATCH", "/api/users/"+r.id("sam"), `{"disabled":true}`)
	r.wantCode(w, 200)
	if r.alive("sam") {
		t.Error("a disabled user keeps a working session")
	}
	s, _ := r.db.UserSessions("sam", "local")
	for _, x := range s {
		if !x.Revoked() {
			t.Error("a session of the disabled user is not revoked")
		}
	}
	evs, _ := r.db.AuthEvents(store.AuthEventFilter{User: "sam", Event: auth.EventUserDisabled})
	if len(evs) != 1 || evs[0].Actor != "alex" || evs[0].Subject != "sam" {
		t.Errorf("user_disabled events = %+v", evs)
	}
}

func TestRoleChangeResetAndDeleteEndSessions(t *testing.T) {
	steps := []struct {
		name, method, path, body string
	}{
		{"role", "PATCH", "", `{"role":"admin"}`},
		{"reset", "POST", "/reset-password", ""},
		{"revoke", "POST", "/revoke-sessions", ""},
		{"delete", "DELETE", "", ""},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			r := newAcctRig(t, false, nil)
			_ = r.as("sam")
			r.wantCode(r.do("alex", st.method, "/api/users/"+r.id("sam")+st.path, st.body), 200)
			if r.alive("sam") {
				t.Errorf("%s leaves the target's session working", st.name)
			}
		})
	}
}

func TestDeletedNameDoesNotInheritSession(t *testing.T) {
	r := newAcctRig(t, false, nil)
	ck := r.as("sam")
	r.wantCode(r.do("alex", "DELETE", "/api/users/"+r.id("sam"), ""), 200)
	if _, err := r.db.CreateUser(store.User{Username: "sam", Source: "local", Role: "admin", PasswordHash: r.hash}); err != nil {
		t.Fatal(err)
	}
	if c := r.doCookie(ck, "GET", "/api/me", "", nil).Code; c != 401 {
		t.Errorf("a new user named like a deleted one inherits the old session: %d", c)
	}
}

func TestLastAdminProtected(t *testing.T) {
	r := newAcctRig(t, false, nil)
	alex := r.id("alex")
	for _, c := range []struct{ method, body string }{
		{"PATCH", `{"disabled":true}`},
		{"PATCH", `{"role":"viewer"}`},
		{"DELETE", ""},
	} {
		w := r.do("alex", c.method, "/api/users/"+alex, c.body)
		if w.Code != 409 || !strings.Contains(w.Body.String(), "last enabled administrator") {
			t.Errorf("%s %s on the last admin = %d %s", c.method, c.body, w.Code, w.Body)
		}
	}
	if !r.alive("alex") {
		t.Fatal("a refused change ended the admin's session")
	}
	// A second admin lifts the protection.
	r.wantCode(r.do("alex", "PATCH", "/api/users/"+r.id("sam"), `{"role":"admin"}`), 200)
	r.wantCode(r.do("alex", "PATCH", "/api/users/"+alex, `{"role":"viewer"}`), 200)
}

func TestEnvUserCountsAsAdminForLastAdmin(t *testing.T) {
	r := newAcctRig(t, true, nil)
	r.wantCode(r.do("alex", "PATCH", "/api/users/"+r.id("alex"), `{"disabled":true}`), 200)
}

func TestEnvUsersListedReadOnly(t *testing.T) {
	r := newAcctRig(t, true, nil)
	us := r.users()
	ops, ok := us["ops"]
	if !ok {
		t.Fatalf("env user missing from the list: %+v", us)
	}
	if ops.Source != "environment" || !ops.ReadOnly || ops.Role != "admin" || ops.HasPassword {
		t.Errorf("env user = %+v", ops)
	}
	for _, c := range [][2]string{{"PATCH", `{"disabled":true}`}, {"DELETE", ""}} {
		w := r.do("alex", c[0], "/api/users/"+ops.ID, c[1])
		if w.Code != 400 && w.Code != 403 && w.Code != 409 {
			t.Errorf("%s on an env user = %d %s", c[0], w.Code, w.Body)
		}
	}
	for _, p := range []string{"/reset-password", "/revoke-sessions"} {
		if w := r.do("alex", "POST", "/api/users/"+ops.ID+p, ""); w.Code < 400 || w.Code >= 500 {
			t.Errorf("POST %s on an env user = %d", p, w.Code)
		}
	}
	if _, ok, _ := r.db.UserByName("ops"); ok {
		t.Error("an env user became a database row")
	}
}

func TestCreateRefusesEnvUserNameInAnyCase(t *testing.T) {
	r := newAcctRig(t, true, nil)
	for _, n := range []string{"ops", "OPS", "Ops"} {
		w := r.do("alex", "POST", "/api/users", `{"username":"`+n+`","password":"`+acctPassword+`x"}`)
		if w.Code != 409 {
			t.Errorf("create %q = %d %s, want 409", n, w.Code, w.Body)
		}
	}
}

func TestCreateUserRules(t *testing.T) {
	r := newAcctRig(t, false, nil)
	cases := []struct {
		name, body string
		code       int
	}{
		{"bad characters", `{"username":"a b","password":"` + acctPassword + `x"}`, 400},
		{"empty", `{"username":"","password":"` + acctPassword + `x"}`, 400},
		{"too long", `{"username":"` + strings.Repeat("a", 65) + `","password":"` + acctPassword + `x"}`, 400},
		{"short password", `{"username":"kim","password":"short"}`, 400},
		{"password is the name", `{"username":"kimkimkimkimkim","password":"kimkimkimkimkim"}`, 400},
		{"bad role", `{"username":"kim","role":"root","password":"` + acctPassword + `x"}`, 400},
		{"no password, no generate", `{"username":"kim"}`, 400},
		{"unknown field", `{"username":"kim","password":"` + acctPassword + `x","passwordHash":"x"}`, 400},
		{"taken in another case", `{"username":"SAM","password":"` + acctPassword + `x"}`, 409},
		{"ok", `{"username":"kim.l@example.net","role":"viewer","password":"` + acctPassword + `x"}`, 201},
	}
	for _, c := range cases {
		if w := r.do("alex", "POST", "/api/users", c.body); w.Code != c.code {
			t.Errorf("%s: status %d, want %d: %s", c.name, w.Code, c.code, w.Body)
		}
	}
	// Generated: shown once, must change.
	w := r.do("alex", "POST", "/api/users", `{"username":"gen","generate":true}`)
	r.wantCode(w, 201)
	var out userJSON
	json.Unmarshal(w.Body.Bytes(), &out)
	if len(out.Password) != 20 || !out.MustChangePassword || out.Role != "viewer" {
		t.Errorf("generated user = %+v", out)
	}
	if r.users()["gen"].Password != "" {
		t.Error("the list shows the generated password")
	}
	evs, _ := r.db.AuthEvents(store.AuthEventFilter{User: "gen", Event: auth.EventUserAdded})
	if len(evs) != 1 || evs[0].Actor != "alex" {
		t.Errorf("user_added events = %+v", evs)
	}
}

func TestUnlock(t *testing.T) {
	r := newAcctRig(t, false, nil)
	u, _, _ := r.db.UserByName("sam")
	until, n := time.Now().Add(10*time.Minute), 6
	if err := r.db.UpdateUser(u.ID, store.UserPatch{FailedCount: &n, LockedUntil: &until}); err != nil {
		t.Fatal(err)
	}
	if !r.users()["sam"].Locked {
		t.Fatal("setup: sam should show as locked")
	}
	r.wantCode(r.do("alex", "PATCH", "/api/users/"+id64(u.ID), `{"unlock":true}`), 200)
	if r.users()["sam"].Locked {
		t.Error("unlock leaves the account locked")
	}
}

func TestViewerCannotReachUserAdmin(t *testing.T) {
	r := newAcctRig(t, false, nil)
	for _, c := range [][2]string{{"GET", "/api/users"}, {"POST", "/api/users"}, {"GET", "/api/auth/events"}} {
		if w := r.do("sam", c[0], c[1], ""); w.Code != 403 {
			t.Errorf("viewer %s %s = %d", c[0], c[1], w.Code)
		}
	}
}

func TestAuthEventsFilterAndPaging(t *testing.T) {
	r := newAcctRig(t, false, nil)
	for i := 0; i < 5; i++ {
		r.db.AddAuthEvent(store.AuthEvent{Event: "sign_in", Subject: "sam", Actor: "sam", Outcome: "ok"})
	}
	r.db.AddAuthEvent(store.AuthEvent{Event: "sign_in", Subject: "kim", Actor: "kim", Outcome: "failed"})
	type evs struct {
		Events []struct {
			ID      int64  `json:"id"`
			Event   string `json:"event"`
			Subject string `json:"subject"`
			Hash    string `json:"hash"`
		} `json:"events"`
		Next int64 `json:"next"`
	}
	get := func(q string) evs {
		w := r.do("alex", "GET", "/api/auth/events"+q, "")
		r.wantCode(w, 200)
		var e evs
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
			t.Fatalf("%v: %s", err, w.Body)
		}
		return e
	}
	all := get("?event=sign_in")
	if len(all.Events) != 6 || all.Events[0].Subject != "kim" {
		t.Errorf("newest first: %+v", all.Events)
	}
	if got := get("?user=sam&event=sign_in"); len(got.Events) != 5 {
		t.Errorf("filter by user: %d events", len(got.Events))
	}
	p1 := get("?event=sign_in&limit=4")
	if len(p1.Events) != 4 || p1.Next == 0 {
		t.Fatalf("page 1 = %+v", p1)
	}
	p2 := get("?event=sign_in&limit=4&before=" + id64(p1.Next))
	if len(p2.Events) != 2 || p2.Next != 0 {
		t.Errorf("page 2 = %+v", p2)
	}
	if w := r.do("alex", "GET", "/api/auth/events?limit=abc", ""); w.Code != 400 {
		t.Errorf("bad limit = %d", w.Code)
	}
}

func TestMeFields(t *testing.T) {
	r := newAcctRig(t, true, nil)
	type me struct {
		Name               string `json:"name"`
		Method             string `json:"method"`
		Role               string `json:"role"`
		MustChangePassword bool   `json:"mustChangePassword"`
		CanChangePassword  bool   `json:"canChangePassword"`
		Mode               string `json:"mode"`
		ProxyWarning       *bool  `json:"proxyWarning"`
	}
	get := func(ck *http.Cookie, hdr map[string]string) me {
		w := r.doCookie(ck, "GET", "/api/me", "", hdr)
		r.wantCode(w, 200)
		var m me
		json.Unmarshal(w.Body.Bytes(), &m)
		return m
	}
	if m := get(r.as("alex"), nil); m.Role != "admin" || !m.CanChangePassword || m.Mode != "local" || m.Name != "alex" || m.ProxyWarning == nil {
		t.Errorf("admin me = %+v", m)
	}
	if m := get(r.as("sam"), nil); m.Role != "viewer" || !m.CanChangePassword || m.ProxyWarning != nil {
		t.Errorf("viewer me = %+v", m)
	}
	m := get(nil, map[string]string{"Authorization": "Basic " + basic("ops", acctPassword)})
	if m.Role != "admin" || m.CanChangePassword || m.Name != "ops" {
		t.Errorf("env me = %+v", m)
	}
}

func TestProxyWarning(t *testing.T) {
	warn := func(r *acctRig, user string, hdr map[string]string) bool {
		t.Helper()
		w := r.doCookie(r.as(user), "GET", "/api/me", "", hdr)
		r.wantCode(w, 200)
		var m struct {
			ProxyWarning *bool `json:"proxyWarning"`
		}
		json.Unmarshal(w.Body.Bytes(), &m)
		return m.ProxyWarning != nil && *m.ProxyWarning
	}
	fwd := map[string]string{"X-Forwarded-For": "198.51.100.9", "X-Forwarded-Proto": "https"}
	t.Run("no forwarded headers", func(t *testing.T) {
		r := newAcctRig(t, false, nil)
		if warn(r, "alex", nil) {
			t.Error("warning without forwarded headers")
		}
	})
	t.Run("forwarded from one address, none trusted", func(t *testing.T) {
		r := newAcctRig(t, false, nil)
		r.doCookie(r.as("sam"), "GET", "/api/hosts", "", fwd)
		r.doCookie(r.as("sam"), "GET", "/api/hosts", "", map[string]string{"X-Forwarded-Proto": "https"})
		if !warn(r, "alex", nil) {
			t.Error("no warning, though forwarded headers arrived from one address")
		}
	})
	t.Run("proxies trusted", func(t *testing.T) {
		r := newAcctRig(t, false, func(c *config.Auth) { c.TrustedProxies = []string{"192.0.2.0/24"} })
		r.doCookie(r.as("sam"), "GET", "/api/hosts", "", fwd)
		if warn(r, "alex", fwd) {
			t.Error("warning although trusted_proxies is set")
		}
	})
	t.Run("viewer gets no field", func(t *testing.T) {
		r := newAcctRig(t, false, nil)
		r.doCookie(r.as("sam"), "GET", "/api/hosts", "", fwd)
		if warn(r, "sam", fwd) {
			t.Error("a viewer is told about the proxy")
		}
	})
}

func TestMeSessions(t *testing.T) {
	r := newAcctRig(t, false, nil)
	cur := r.as("sam")
	other := r.login("sam")
	_ = r.as("alex")
	w := r.doCookie(cur, "GET", "/api/me/sessions", "", nil)
	r.wantCode(w, 200)
	var list []struct {
		ID      string `json:"id"`
		Current bool   `json:"current"`
		Method  string `json:"method"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	if len(list) != 2 {
		t.Fatalf("sessions = %+v", list)
	}
	var cs, oth string
	for _, s := range list {
		if s.Current {
			cs = s.ID
		} else {
			oth = s.ID
		}
	}
	if cs == "" || oth == "" {
		t.Fatalf("one current and one other expected: %+v", list)
	}
	if strings.Contains(w.Body.String(), cur.Value) || strings.Contains(w.Body.String(), other.Value) {
		t.Error("the list carries a session id")
	}
	r.wantCode(r.doCookie(cur, "DELETE", "/api/me/sessions/"+oth, "", nil), 200)
	if r.doCookie(other, "GET", "/api/me", "", nil).Code != 401 {
		t.Error("the revoked session still works")
	}
	// Another user's session id is not found.
	ids := r.doCookie(r.as("alex"), "GET", "/api/me/sessions", "", nil)
	var al []struct{ ID string }
	json.Unmarshal(ids.Body.Bytes(), &al)
	if w := r.doCookie(cur, "DELETE", "/api/me/sessions/"+al[0].ID, "", nil); w.Code != 404 {
		t.Errorf("revoking another user's session = %d", w.Code)
	}
	third := r.login("sam")
	w = r.doCookie(cur, "POST", "/api/me/sessions/revoke-all", "", nil)
	r.wantCode(w, 200)
	if r.doCookie(third, "GET", "/api/me", "", nil).Code != 401 || r.doCookie(cur, "GET", "/api/me", "", nil).Code != 401 {
		t.Error("sign out everywhere must end every session, this one included")
	}
	cleared := false
	for _, c := range w.Result().Cookies() {
		if c.Name == "panopticon_session" && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("the session cookie is not cleared")
	}
}

func TestAccountsOffAnswers503(t *testing.T) {
	r := newAcctRig(t, false, nil)
	srv := &Server{State: state.New(time.Now, time.Minute), Now: time.Now, Auth: r.a}
	req := httptest.NewRequest("GET", "/api/users", nil)
	req.AddCookie(&http.Cookie{Name: r.as("alex").Name, Value: r.as("alex").Value})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != 503 {
		t.Errorf("without a user store: %d", w.Code)
	}
}
