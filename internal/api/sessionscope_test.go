package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

func (r *acctRig) startAs(user, method string) *http.Cookie {
	r.t.Helper()
	w := httptest.NewRecorder()
	if err := r.a.StartSession(w, httptest.NewRequest("POST", "/", nil), user, method); err != nil {
		r.t.Fatal(err)
	}
	return w.Result().Cookies()[0]
}

// A provider user may carry the name of an environment user, but the two never
// share sessions, in either direction.
func TestEnvAndProviderUserOfOneNameShareNoSessions(t *testing.T) {
	r := newAcctRig(t, true, func(c *config.Auth) {
		c.Mode = "both"
		c.OIDC = &config.OIDC{Issuer: "http://127.0.0.1:1", ClientID: "panopticon", RedirectURL: "http://127.0.0.1/auth/callback"}
	})
	if _, err := r.db.CreateUser(store.User{Username: "Ops", Source: "oidc", Role: "viewer", CreatedBy: "oidc"}); err != nil {
		t.Fatal(err)
	}
	envC := r.startAs("ops", "env")
	oidcC := r.startAs("Ops", "oidc")

	// The provider user lists only their own session and cannot end the other.
	w := r.doCookie(oidcC, "GET", "/api/me/sessions", "", nil)
	r.wantCode(w, 200)
	var mine []struct{ ID, Method string }
	json.Unmarshal(w.Body.Bytes(), &mine)
	if len(mine) != 1 || mine[0].Method != "oidc" {
		t.Fatalf("provider user sees %+v", mine)
	}
	w = r.doCookie(envC, "GET", "/api/me/sessions", "", nil)
	var envList []struct{ ID, Method string }
	json.Unmarshal(w.Body.Bytes(), &envList)
	if len(envList) != 1 || envList[0].Method != "env" {
		t.Fatalf("env user sees %+v", envList)
	}
	if w := r.doCookie(oidcC, "DELETE", "/api/me/sessions/"+envList[0].ID, "", nil); w.Code != 404 {
		t.Errorf("provider user ending an env session = %d", w.Code)
	}
	r.wantCode(r.doCookie(oidcC, "POST", "/api/me/sessions/revoke-all", "", nil), 200)
	r.wantCode(r.doCookie(envC, "GET", "/api/me", "", nil), 200)

	// An administrator acting on the provider row ends only its sessions.
	oidcC = r.startAs("Ops", "oidc")
	r.wantCode(r.doCookie(envC, "POST", "/api/users/"+r.id("Ops")+"/revoke-sessions", "", nil), 200)
	if r.doCookie(oidcC, "GET", "/api/me", "", nil).Code != 401 {
		t.Error("the provider session survived")
	}
	r.wantCode(r.doCookie(envC, "GET", "/api/me", "", nil), 200)
	oidcC = r.startAs("Ops", "oidc")
	r.wantCode(r.doCookie(envC, "PATCH", "/api/users/"+r.id("Ops"), `{"disabled":true}`, nil), 200)
	r.wantCode(r.doCookie(envC, "GET", "/api/me", "", nil), 200)
	_ = oidcC
}
