package api_test

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/tracker"
)

func TestIssueNumbersAPI(t *testing.T) {
	r := newRig(t, nil)
	var gotActor string
	var gotSeen int
	srv := &api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng,
		Reserve: func(actor string, seen int) (tracker.Reservation, error) {
			gotActor, gotSeen = actor, seen
			return tracker.Reservation{Number: 251, Actor: actor, ReservedAt: r.now, ExpiresAt: r.now.Add(tracker.ReserveFor)}, nil
		}}
	h := srv.Handler()
	do := func(body string, user string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/issue-numbers", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if user != "" {
			req = req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: user, Method: "basic"}))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	w := do(`{"seen":255}`, "alex")
	r.want(w, 200)
	got := decode[struct {
		Number    int       `json:"number"`
		Actor     string    `json:"actor"`
		ExpiresAt time.Time `json:"expiresAt"`
	}](t, w)
	if got.Number != 251 || got.Actor != "alex" || !got.ExpiresAt.Equal(r.now.Add(time.Hour)) || gotActor != "alex" || gotSeen != 255 {
		t.Fatalf("%+v actor %q seen %d", got, gotActor, gotSeen)
	}
	r.want(do(``, "alex"), 200) // seen is optional
	if gotSeen != 0 {
		t.Fatalf("seen %d", gotSeen)
	}
	r.want(do(`{"seen":-1}`, "alex"), 400)
	r.want(do(`{"seen":1000000000}`, "alex"), 400)
	r.want(do(`{"seen":"x"}`, "alex"), 400)
	r.want(do(`{}`, ""), 401)

	off := (&api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng}).Handler()
	req := httptest.NewRequest("POST", "/api/issue-numbers", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: "alex"}))
	w = httptest.NewRecorder()
	off.ServeHTTP(w, req)
	r.want(w, 503)
	if !strings.Contains(w.Body.String(), `"error":"the vault channel is off"`) {
		t.Fatal(w.Body.String())
	}
}
