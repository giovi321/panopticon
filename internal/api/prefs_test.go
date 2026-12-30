package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
)

func TestPrefsAPI(t *testing.T) {
	r := newRig(t, nil)
	r.h = (&api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Map: r.m, Prefs: r.db}).Handler()
	const path = "/api/prefs/storage.physical.columns"
	if w := r.do("GET", path, ""); w.Code != http.StatusNotFound {
		t.Errorf("empty = %d", w.Code)
	}
	if w := r.do("PUT", path, `{"desktop":["drive","size"],"narrow":["drive"]}`); w.Code != http.StatusNoContent {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	w := r.do("GET", path, "")
	if w.Code != 200 || w.Body.String() != `{"desktop":["drive","size"],"narrow":["drive"]}` {
		t.Errorf("get = %d %s", w.Code, w.Body)
	}
	if w := r.do("PUT", path, `{bad`); w.Code != http.StatusBadRequest {
		t.Errorf("bad json = %d", w.Code)
	}
	if w := r.do("PUT", path, `"`+strings.Repeat("x", 9000)+`"`); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("big = %d", w.Code)
	}
	if w := r.do("PUT", "/api/prefs/other", `1`); w.Code != http.StatusNotFound {
		t.Errorf("unknown key = %d", w.Code)
	}
	// the saved views and open folders of the Checks and Rules screens
	for _, key := range []string{"checks.views", "rules.views", "checks.open", "rules.open"} {
		body := `{"name":"` + key + `"}`
		if w := r.do("PUT", "/api/prefs/"+key, body); w.Code != http.StatusNoContent {
			t.Errorf("put %s = %d %s", key, w.Code, w.Body)
		}
		if w := r.do("GET", "/api/prefs/"+key, ""); w.Code != 200 || w.Body.String() != body {
			t.Errorf("get %s = %d %s", key, w.Code, w.Body)
		}
	}
	// off when no store
	off := (&api.Server{State: r.st, Now: func() time.Time { return r.now }}).Handler()
	rec := httptest.NewRecorder()
	off.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("off = %d", rec.Code)
	}
}
