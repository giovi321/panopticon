package api_test

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/store"
)

const (
	swPassword = "correct horse battery staple"
	swSecret   = "idp-secret-value-123"
)

// testIdP is a minimal OpenID provider: discovery, keys, authorize, token. It
// signs in "alex" with the groups it was made with.
type testIdP struct {
	srv   *httptest.Server
	codes map[string]string
}

func newTestIdP(t *testing.T, groups []string) *testIdP {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &testIdP{codes: map[string]string{}}
	mux := http.NewServeMux()
	p.srv = httptest.NewServer(mux)
	iss := p.srv.URL
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": iss, "authorization_endpoint": iss + "/authorize", "token_endpoint": iss + "/token",
			"jwks_uri": iss + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &k.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		code := "code-" + q.Get("state")[:8]
		p.codes[code] = q.Get("nonce")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code="+code+"&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		nonce, ok := p.codes[r.PostForm.Get("code")]
		if !ok {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		sig, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: k}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
		raw, _ := jwt.Signed(sig).Claims(map[string]any{"iss": iss, "aud": "panopticon", "sub": "u1", "nonce": nonce,
			"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "preferred_username": "alex", "groups": groups}).Serialize()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": raw, "expires_in": 3600})
	})
	t.Cleanup(p.srv.Close)
	return p
}

type swEnv struct {
	*cfgRig
	srv    *httptest.Server
	idp    *testIdP
	client *http.Client
}

func (e *swEnv) session(h, user, method string, created time.Time) {
	e.t.Helper()
	if err := e.db.CreateSession(store.Session{IDHash: h, User: user, Method: method, CreatedAt: created, LastSeenAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *swEnv) revoked(h string) bool {
	s, _, _ := e.db.SessionByHash(h)
	return s.Revoked()
}

// draft is the provider values the test and the save carry.
func (e *swEnv) draft(adminGroup string, withMode bool) string {
	m := map[string]any{
		"auth.oidc.issuer": e.idp.srv.URL, "auth.oidc.client_id": "panopticon", "auth.oidc.redirect_url": e.srv.URL + "/auth/callback",
		"auth.oidc.allowed_groups": []string{"monitoring-users"}, "auth.oidc.admin_groups": []string{adminGroup},
	}
	if withMode {
		m["auth.mode"] = "oidc"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// runTest starts a test with the draft and signs in at the provider, as the
// browser would, and returns the test id.
func (e *swEnv) runTest(body string) string {
	e.t.Helper()
	resp, err := e.client.Post(e.srv.URL+"/api/auth/oidc/test", "application/json", strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	var out struct{ ID, URL string }
	raw := new(strings.Builder)
	dec := json.NewDecoder(resp.Body)
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	b, _ := json.Marshal(m)
	raw.Write(b)
	json.Unmarshal(b, &out)
	if resp.StatusCode != 200 || out.ID == "" || out.URL == "" {
		e.t.Fatalf("start test = %d %s", resp.StatusCode, b)
	}
	if strings.Contains(string(b), swSecret) {
		e.t.Fatalf("the answer carries the client secret: %s", b)
	}
	r2, err := e.client.Get(out.URL)
	if err != nil {
		e.t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != 200 {
		e.t.Fatalf("callback = %d", r2.StatusCode)
	}
	return out.ID
}

func newSwitchEnv(t *testing.T, groups []string) *swEnv {
	t.Helper()
	return newSwitchEnvWith(t, groups, map[string]string{"PANOPTICON_OIDC_CLIENT_SECRET": swSecret, sealing.KeyEnv: secretKeyVal})
}

// newSwitchEnvWith is newSwitchEnv with its own environment: without the
// client secret variable the secret is the one stored in the database.
func newSwitchEnvWith(t *testing.T, groups []string, env map[string]string) *swEnv {
	t.Helper()
	r := newCfgRig(t, signedIn, signedInEnv(env))
	h, err := auth.Hash(swPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.CreateUser(store.User{Username: "admin1", Source: "local", PasswordHash: h, Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	r.authn.Routes(mux)
	mux.Handle("/", r.h)
	jar, _ := cookiejar.New(nil)
	e := &swEnv{cfgRig: r, srv: httptest.NewServer(mux), idp: newTestIdP(t, groups), client: &http.Client{Jar: jar}}
	t.Cleanup(e.srv.Close)
	e.session("admin-session", "admin1", "local", time.Now())
	r.signInAs(auth.Principal{Name: "admin1", Role: "admin", Method: "local", SessionHash: "admin-session"})
	return e
}

func (e *swEnv) put(body, password string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/config/sign-in", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if password != "" {
		req.Header.Set("X-Current-Password", password)
	}
	e.h.ServeHTTP(w, req)
	return w
}

func errorOf(w *httptest.ResponseRecorder) string {
	var m struct{ Error string }
	json.Unmarshal(w.Body.Bytes(), &m)
	return m.Error
}

func TestSaveModeNeedsATestFirst(t *testing.T) {
	e := newSwitchEnv(t, []string{"monitoring-users", "ops"})
	w := e.put(e.draft("ops", true), swPassword)
	if w.Code != 409 || !strings.Contains(errorOf(w), "Test sign-in") {
		t.Fatalf("untested save = %d %s", w.Code, w.Body)
	}
	if v := e.get().Values["auth.mode"]; v.Value == "oidc" || v.Source == "db" {
		t.Fatalf("refused save was written: %+v", v)
	}
	// A dry run runs the same rules, without asking for the password.
	w = e.do("PUT", "/api/config/sign-in?dry_run=1", e.draft("ops", true))
	if w.Code != 409 || !strings.Contains(errorOf(w), "Test sign-in") {
		t.Fatalf("dry run = %d %s", w.Code, w.Body)
	}
}

func TestSaveModeAfterATestOfTheSameDraft(t *testing.T) {
	e := newSwitchEnv(t, []string{"monitoring-users", "ops"})
	e.session("oidc-session", "alex", "oidc", time.Now())
	e.session("env-session", "alex", "env", time.Now())
	id := e.runTest(e.draft("ops", false))

	// The status endpoint says who signed in and what they would be.
	w := e.do("GET", "/api/auth/oidc/test/"+id, "")
	var st struct {
		Done     bool
		Username string
		Groups   []string
		Allowed  bool
		Role     string
	}
	json.Unmarshal(w.Body.Bytes(), &st)
	if w.Code != 200 || !st.Done || st.Username != "alex" || !st.Allowed || st.Role != "admin" || len(st.Groups) != 2 {
		t.Fatalf("status = %d %s", w.Code, w.Body)
	}
	// The test created neither a session for alex through the provider nor a user row.
	oidcSS, _ := e.db.UserSessions("alex", "oidc")
	envSS, _ := e.db.UserSessions("alex", "env")
	if ss := append(oidcSS, envSS...); len(ss) != 2 {
		t.Fatalf("sessions of alex: %+v (only the two set up above)", ss)
	}
	if us, _ := e.db.Users(); len(us) != 1 {
		t.Fatalf("users: %+v", us)
	}

	// A different draft needs its own test.
	w = e.put(e.draft("other-group", true), swPassword)
	if w.Code != 409 || !strings.Contains(errorOf(w), "Test sign-in") {
		t.Fatalf("other draft = %d %s", w.Code, w.Body)
	}
	// The password is checked: none, then a wrong one (counted and audited).
	if w = e.put(e.draft("ops", true), ""); w.Code != 403 || !strings.Contains(errorOf(w), "current password") {
		t.Fatalf("no password = %d %s", w.Code, w.Body)
	}
	if w = e.put(e.draft("ops", true), "not the password"); w.Code != 403 {
		t.Fatalf("wrong password = %d %s", w.Code, w.Body)
	}
	if ev, _ := e.db.AuthEvents(store.AuthEventFilter{Event: auth.EventReauthFailed}); len(ev) != 1 || ev[0].Subject != "admin1" {
		t.Fatalf("auth events: %+v", ev)
	}
	if e.get().Values["auth.mode"].Source == "db" {
		t.Fatal("a refused save was written")
	}

	// The right password saves, and ends the sessions oidc mode refuses.
	w = e.put(e.draft("ops", true), swPassword)
	if w.Code != 200 {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	var out struct {
		Changed         []string
		RevokedSessions int  `json:"revokedSessions"`
		SignedOut       bool `json:"signedOut"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.RevokedSessions != 1 || !out.SignedOut {
		t.Fatalf("response = %s", w.Body)
	}
	if !e.revoked("admin-session") || e.revoked("oidc-session") || e.revoked("env-session") {
		t.Fatalf("revoked: local %v oidc %v env %v", e.revoked("admin-session"), e.revoked("oidc-session"), e.revoked("env-session"))
	}
	if v := e.get().Values["auth.mode"]; v.Value != "oidc" || v.Source != "db" {
		t.Fatalf("mode = %+v", v)
	}
	if ev, _ := e.db.AuthEvents(store.AuthEventFilter{Event: auth.EventModeChanged}); len(ev) != 1 {
		t.Fatalf("mode change events: %+v", ev)
	}
}

func TestSaveRefusedWhenTestedUserWouldBeViewer(t *testing.T) {
	// The provider puts alex in monitoring-users only, so with admin_groups
	// set to ops they would be a viewer.
	e := newSwitchEnv(t, []string{"monitoring-users"})
	e.runTest(e.draft("ops", false))
	w := e.put(e.draft("ops", true), swPassword)
	if w.Code != 409 || !strings.Contains(errorOf(w), "viewer") {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	// Review focus 1: signed in through the provider, tested as myself.
	e.session("alex-oidc", "alex", "oidc", time.Now())
	e.signInAs(auth.Principal{Name: "alex", Role: "admin", Method: "oidc", SessionHash: "alex-oidc"})
	e.runTest(e.draft("ops", false))
	w = e.put(e.draft("ops", true), "")
	if w.Code != 409 || !strings.Contains(errorOf(w), "viewer") {
		t.Fatalf("oidc admin demoting themselves = %d %s", w.Code, w.Body)
	}
}

func TestTestEndpointRefusesBadDrafts(t *testing.T) {
	e := newSwitchEnv(t, []string{"monitoring-users"})
	for name, body := range map[string]string{
		"not json":    `x`,
		"bad issuer":  `{"auth.oidc.issuer":"not a url","auth.oidc.client_id":"panopticon","auth.oidc.redirect_url":"http://127.0.0.1/auth/callback"}`,
		"unreachable": `{"auth.oidc.issuer":"http://127.0.0.1:1","auth.oidc.client_id":"panopticon","auth.oidc.redirect_url":"http://127.0.0.1/auth/callback"}`,
		"no client":   `{"auth.oidc.issuer":"` + e.idp.srv.URL + `","auth.oidc.redirect_url":"http://127.0.0.1/auth/callback"}`,
	} {
		w := e.do("POST", "/api/auth/oidc/test", body)
		if w.Code != 400 || strings.Contains(w.Body.String(), swSecret) {
			t.Errorf("%s = %d %s", name, w.Code, w.Body)
		}
	}
	if w := e.do("GET", "/api/auth/oidc/test/nope", ""); w.Code != 404 {
		t.Errorf("unknown id = %d", w.Code)
	}
}

// oidcRig is a rig in provider mode, with the client secret stored in the
// database.
func oidcRig(t *testing.T, extraRows []store.SettingRow, stored bool) *cfgRig {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	rows := append([]store.SettingRow{
		{Key: "auth.mode", Value: json.RawMessage(`"oidc"`)},
		{Key: "auth.oidc.issuer", Value: json.RawMessage(`"http://127.0.0.1:1"`)},
		{Key: "auth.oidc.client_id", Value: json.RawMessage(`"panopticon"`)},
		{Key: "auth.oidc.redirect_url", Value: json.RawMessage(`"https://panopticon.example.net/auth/callback"`)},
	}, extraRows...)
	if err := db.PutSettings(rows, "t", "ui"); err != nil {
		t.Fatal(err)
	}
	env := signedInEnv(map[string]string{sealing.KeyEnv: secretKeyVal})
	if stored {
		sealer, _ := sealing.FromEnv(func(string) string { return secretKeyVal })
		sealed, err := sealer.Seal("auth.oidc.client_secret_env", []byte(swSecret))
		if err != nil {
			t.Fatal(err)
		}
		if err := db.PutSecret("auth.oidc.client_secret_env", sealed, "t", "ui"); err != nil {
			t.Fatal(err)
		}
	} else {
		env["PANOPTICON_OIDC_CLIENT_SECRET"] = swSecret
	}
	return newCfgRigWithDB(t, signedIn, env, db)
}

func TestDeletingTheStoredClientSecretRunsTheCheck(t *testing.T) {
	r := oidcRig(t, nil, true)
	w := r.do("DELETE", "/api/config/secrets/auth.oidc.client_secret_env", "")
	if w.Code != 409 || !strings.Contains(errorOf(w), "client secret") {
		t.Fatalf("delete = %d %s", w.Code, w.Body)
	}
	if metas, _ := r.db.SecretsMeta(); len(metas) != 1 {
		t.Fatalf("the secret was deleted: %+v", metas)
	}
	// A new secret value changes the provider values: it needs a test too.
	w = r.do("PUT", "/api/config/secrets/auth.oidc.client_secret_env", `{"value":"another-secret"}`)
	if w.Code != 409 || !strings.Contains(errorOf(w), "Test sign-in") || strings.Contains(w.Body.String(), "another-secret") {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	sealer, _ := sealing.FromEnv(func(string) string { return secretKeyVal })
	got, found, _ := r.db.Secret("auth.oidc.client_secret_env")
	if b, err := sealer.Open("auth.oidc.client_secret_env", got); !found || err != nil || b.Reveal() != swSecret {
		t.Fatalf("stored secret changed: %v %v", found, err)
	}
}

func TestClearingAStoredSignInSettingRunsTheCheck(t *testing.T) {
	r := oidcRig(t, []store.SettingRow{{Key: "auth.oidc.admin_groups", Value: json.RawMessage(`["ops"]`)}}, false)
	// Clearing the admin groups changes who is an admin: it needs a test.
	w := r.do("DELETE", "/api/config/auth.oidc.admin_groups", "")
	if w.Code != 409 || !strings.Contains(errorOf(w), "Test sign-in") {
		t.Fatalf("clear admin groups = %d %s", w.Code, w.Body)
	}
	if v := r.get().Values["auth.oidc.admin_groups"]; v.Source != "db" {
		t.Fatalf("the admin groups were cleared: %+v", v)
	}
	// Clearing the stored mode goes back to local: a legal switch (an
	// environment user exists), and the provider sessions end.
	if err := r.db.CreateSession(store.Session{IDHash: "o1", User: "alex", Method: "oidc", CreatedAt: time.Now(), LastSeenAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if w = r.do("DELETE", "/api/config/auth.mode", ""); w.Code != 204 {
		t.Fatalf("clear mode = %d %s", w.Code, w.Body)
	}
	if s, _, _ := r.db.SessionByHash("o1"); !s.Revoked() {
		t.Fatal("provider session survived the switch to local")
	}
}

func TestImportThatSwitchesToOIDCRunsTheCheck(t *testing.T) {
	r := newCfgRig(t, signedIn, signedInEnv(map[string]string{"PANOPTICON_OIDC_CLIENT_SECRET": swSecret}))
	doc := "auth:\n  mode: oidc\n  oidc:\n    issuer: http://127.0.0.1:1\n    client_id: panopticon\n    redirect_url: https://panopticon.example.net/auth/callback\n"
	for _, p := range []string{"/api/config/import", "/api/config/import?dry_run=1"} {
		w := r.do("POST", p, doc)
		if w.Code != 409 || !strings.Contains(errorOf(w), "Test sign-in") {
			t.Fatalf("%s = %d %s", p, w.Code, w.Body)
		}
	}
	if v := r.get().Values["auth.mode"]; v.Source == "db" {
		t.Fatalf("a refused import was written: %+v", v)
	}
	// An import that leaves sign-in alone is not held up.
	if w := r.do("POST", "/api/config/import", "digest:\n  timezone: Europe/Zurich\n"); w.Code != 200 {
		t.Fatalf("plain import = %d %s", w.Code, w.Body)
	}
}

// ---- key export re-authentication ----

func exportAs(e *swEnv, body string) *httptest.ResponseRecorder {
	return e.doExport(body, sameOrigin)
}

func TestKeyExportNeedsThePasswordOfALocalAdmin(t *testing.T) {
	e := newSwitchEnv(t, nil)
	if w := exportAs(e, `{"confirm": true}`); w.Code != 403 || strings.Contains(w.Body.String(), secretKeyVal) {
		t.Fatalf("no password = %d %s", w.Code, w.Body)
	}
	w := exportAs(e, `{"confirm": true, "currentPassword": "wrong password here"}`)
	if w.Code != 403 || strings.Contains(w.Body.String(), secretKeyVal) {
		t.Fatalf("wrong password = %d %s", w.Code, w.Body)
	}
	if ev, _ := e.db.AuthEvents(store.AuthEventFilter{Event: auth.EventReauthFailed}); len(ev) != 1 || ev[0].Subject != "admin1" || ev[0].Outcome != "failed" {
		t.Fatalf("auth events: %+v", ev)
	}
	if n := len(auditKeys(t, e.cfgRig)); n != 0 {
		t.Fatalf("a refused export wrote %d audit rows", n)
	}
	w = exportAs(e, `{"confirm": true, "currentPassword": "`+swPassword+`"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), secretKeyVal) {
		t.Fatalf("right password = %d %s", w.Code, w.Body)
	}
}

func TestKeyExportWrongPasswordsLockTheAccount(t *testing.T) {
	e := newSwitchEnv(t, nil)
	for i := 0; i < 5; i++ {
		exportAs(e, `{"confirm": true, "currentPassword": "wrong password here"}`)
	}
	if w := exportAs(e, `{"confirm": true, "currentPassword": "`+swPassword+`"}`); w.Code != 429 || strings.Contains(w.Body.String(), secretKeyVal) {
		t.Fatalf("after five failures = %d %s", w.Code, w.Body)
	}
}

func TestKeyExportForAProviderAdminNeedsARecentSignIn(t *testing.T) {
	e := newSwitchEnv(t, nil)
	e.session("old", "alex", "oidc", time.Now().Add(-20*time.Minute))
	e.session("fresh", "alex", "oidc", time.Now().Add(-5*time.Minute))
	e.signInAs(auth.Principal{Name: "alex", Role: "admin", Method: "oidc", SessionHash: "old"})
	if w := exportAs(e, `{"confirm": true}`); w.Code != 403 || !strings.Contains(errorOf(w), "Sign in again") {
		t.Fatalf("old sign-in = %d %s", w.Code, w.Body)
	}
	e.signInAs(auth.Principal{Name: "alex", Role: "admin", Method: "oidc", SessionHash: "fresh"})
	if w := exportAs(e, `{"confirm": true}`); w.Code != 200 {
		t.Fatalf("recent sign-in = %d %s", w.Code, w.Body)
	}
}

func TestKeyExportForBasicCredentialsNeedsNoPassword(t *testing.T) {
	r := keyedRig(t) // requests carry a basic-auth user
	if w := r.doExport(`{"confirm": true}`, sameOrigin); w.Code != 200 {
		t.Fatalf("basic admin = %d %s", w.Code, w.Body)
	}
}

// A test counts for the administrator who started it only.
func TestAnotherAdminsTestDoesNotCount(t *testing.T) {
	e := newSwitchEnv(t, []string{"monitoring-users", "ops"})
	id := e.runTest(e.draft("ops", false))
	h, _ := auth.Hash(swPassword)
	if _, err := e.db.CreateUser(store.User{Username: "admin2", Source: "local", PasswordHash: h, Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	e.session("admin2-session", "admin2", "local", time.Now())
	e.signInAs(auth.Principal{Name: "admin2", Role: "admin", Method: "local", SessionHash: "admin2-session"})
	if w := e.put(e.draft("ops", true), swPassword); w.Code != 409 || !strings.Contains(errorOf(w), "Test sign-in") {
		t.Fatalf("save on another admin's test = %d %s", w.Code, w.Body)
	}
	if w := e.do("GET", "/api/auth/oidc/test/"+id, ""); w.Code != 404 {
		t.Fatalf("status of another admin's test = %d", w.Code)
	}
}

// The base config (a config file not imported yet) names a variable that is
// empty: the stored secret is the one in use.
func TestStoredSecretBehindAnEmptyBaseVariableIsGated(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	sealer, _ := sealing.FromEnv(func(string) string { return secretKeyVal })
	sealed, _ := sealer.Seal("auth.oidc.client_secret_env", []byte(swSecret))
	if err := db.PutSecret("auth.oidc.client_secret_env", sealed, "t", "ui"); err != nil {
		t.Fatal(err)
	}
	yaml := "auth:\n  mode: oidc\n  basic: {users: [{name: alex, password_hash_env: TEST_PW}]}\n" +
		"  oidc: {issuer: \"http://127.0.0.1:1\", client_id: panopticon, client_secret_env: IDP_SECRET, redirect_url: \"https://panopticon.example.net/auth/callback\"}\n"
	r := newCfgRigWithDB(t, yaml, signedInEnv(map[string]string{sealing.KeyEnv: secretKeyVal}), db)
	if v := r.get().Secrets["auth.oidc.client_secret_env"]; !v.Set {
		t.Fatalf("setup: the stored secret should be in use: %+v", v)
	}
	w := r.do("DELETE", "/api/config/secrets/auth.oidc.client_secret_env", "")
	if w.Code != 409 || !strings.Contains(errorOf(w), "client secret") {
		t.Fatalf("delete = %d %s", w.Code, w.Body)
	}
	w = r.do("PUT", "/api/config/secrets/auth.oidc.client_secret_env", `{"value":"another-secret"}`)
	if w.Code != 409 || !strings.Contains(errorOf(w), "Test sign-in") {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	if metas, _ := db.SecretsMeta(); len(metas) != 1 {
		t.Fatalf("the stored secret changed: %+v", metas)
	}
	// With the fixed variable set, the stored value is shadowed and changes
	// nothing.
	r2 := newCfgRigWithDB(t, yaml, signedInEnv(map[string]string{sealing.KeyEnv: secretKeyVal, "PANOPTICON_OIDC_CLIENT_SECRET": swSecret}), db)
	if w := r2.do("DELETE", "/api/config/secrets/auth.oidc.client_secret_env", ""); w.Code != 204 {
		t.Fatalf("shadowed secret delete = %d %s", w.Code, w.Body)
	}
}

// A client secret that comes with the provider values is judged with them:
// the test of the same values and secret lets the one save store both.
func TestSaveStoresTheClientSecretWithTheProviderValues(t *testing.T) {
	const fresh = "a-brand-new-client-secret"
	e := newSwitchEnvWith(t, []string{"monitoring-users", "ops"}, map[string]string{sealing.KeyEnv: secretKeyVal})
	body := func(secret string) string {
		var m map[string]any
		json.Unmarshal([]byte(e.draft("ops", false)), &m)
		m["auth.oidc.client_secret"] = secret
		b, _ := json.Marshal(m)
		return string(b)
	}
	withMode := func(secret string) string {
		var m map[string]any
		json.Unmarshal([]byte(body(secret)), &m)
		m["auth.mode"] = "oidc"
		b, _ := json.Marshal(m)
		return string(b)
	}
	e.runTest(body(fresh))

	// A test of another secret does not count.
	if w := e.put(withMode("some-other-secret"), swPassword); w.Code != 409 || !strings.Contains(errorOf(w), "Test sign-in") {
		t.Fatalf("mismatched secret = %d %s", w.Code, w.Body)
	}
	if metas, _ := e.db.SecretsMeta(); len(metas) != 0 {
		t.Fatalf("a refused save stored a secret: %+v", metas)
	}
	// The same values and secret pass, and the secret is stored in the same save.
	w := e.put(withMode(fresh), swPassword)
	if w.Code != 200 {
		t.Fatalf("combined save = %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), fresh) {
		t.Fatalf("the answer carries the client secret: %s", w.Body)
	}
	if metas, _ := e.db.SecretsMeta(); len(metas) != 1 || metas[0].Name != "auth.oidc.client_secret_env" {
		t.Fatalf("stored secrets: %+v", metas)
	}
	if v := e.get().Values["auth.mode"]; v.Value != "oidc" || v.Source != "db" {
		t.Fatalf("mode = %+v", v)
	}
	if s := e.get().Secrets["auth.oidc.client_secret_env"]; !s.Set || s.Source != "db" {
		t.Fatalf("secret state = %+v", s)
	}
	if a := e.do("GET", "/api/config/audit", "").Body.String(); !strings.Contains(a, "secret:auth.oidc.client_secret_env") || strings.Contains(a, fresh) {
		t.Fatalf("settings audit: %s", a)
	}
}

func TestSaveWithAClientSecretNeedsTheSecretsKey(t *testing.T) {
	e := newSwitchEnvWith(t, []string{"monitoring-users", "ops"}, map[string]string{})
	var m map[string]any
	json.Unmarshal([]byte(e.draft("ops", false)), &m)
	m["auth.oidc.client_secret"] = "a-brand-new-client-secret"
	b, _ := json.Marshal(m)
	w := e.put(string(b), swPassword)
	if w.Code != 412 || strings.Contains(w.Body.String(), "a-brand-new-client-secret") {
		t.Fatalf("no key = %d %s", w.Code, w.Body)
	}
	if v := e.get().Values["auth.oidc.issuer"]; v.Source == "db" {
		t.Fatalf("a refused save was written: %+v", v)
	}
}

// A combined save that fails after the secret was stored puts the secret back
// as it was: no stored secret stays behind a refused save, and an old one is
// restored.
func TestFailedCombinedSaveRestoresTheClientSecret(t *testing.T) {
	const fresh, old = "a-brand-new-client-secret", "the-old-client-secret"
	e := newSwitchEnvWith(t, []string{"monitoring-users", "ops"}, map[string]string{sealing.KeyEnv: secretKeyVal})
	var m map[string]any
	json.Unmarshal([]byte(e.draft("ops", false)), &m)
	m["auth.oidc.client_secret"] = fresh
	m["auth.mode"] = "oidc"
	b, _ := json.Marshal(m)
	e.runTest(string(b))
	e.failSettings.Store(true)

	// No stored secret before: none after.
	if w := e.put(string(b), swPassword); w.Code != 500 {
		t.Fatalf("failed save = %d %s", w.Code, w.Body)
	}
	if metas, _ := e.db.SecretsMeta(); len(metas) != 0 {
		t.Fatalf("a failed save left a secret: %+v", metas)
	}

	// A stored secret before: the same one after.
	sealer, _ := sealing.FromEnv(func(k string) string { return map[string]string{sealing.KeyEnv: secretKeyVal}[k] })
	sealed, _ := sealer.Seal("auth.oidc.client_secret_env", []byte(old))
	if err := e.db.PutSecret("auth.oidc.client_secret_env", sealed, "t", "ui"); err != nil {
		t.Fatal(err)
	}
	if w := e.put(string(b), swPassword); w.Code != 500 {
		t.Fatalf("failed save = %d %s", w.Code, w.Body)
	}
	got, found, _ := e.db.Secret("auth.oidc.client_secret_env")
	if open, err := sealer.Open("auth.oidc.client_secret_env", got); !found || err != nil || open.Reveal() != old {
		t.Fatalf("the old secret was not restored: found %v err %v", found, err)
	}
}
