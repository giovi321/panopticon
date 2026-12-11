package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/dashboard"
	"github.com/giovi321/panopticon/internal/store"
)

type dashOut struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Layout    dashboard.Layout `json:"layout"`
	IsDefault bool             `json:"isDefault"`
	UpdatedAt string           `json:"updatedAt"`
	Advanced  bool             `json:"advanced"`
}

func withDashboards(t *testing.T) *rig {
	r := newRig(t, nil)
	r.h = (&api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Map: r.m, Dashboards: r.db}).Handler()
	return r
}

func TestDashboardDefaultPutReset(t *testing.T) {
	r := withDashboards(t)
	d := decode[dashOut](t, r.do("GET", "/api/dashboards/home", ""))
	if !d.IsDefault || d.Name != "Home" || len(d.Layout.Cards) != 3 || d.Layout.Cards[0].Type != "issues" || d.Layout.Cards[2].Type != "containers" || d.Advanced {
		t.Fatalf("default: %+v", d)
	}
	r.want(r.do("GET", "/api/dashboards/desk", ""), 404)

	body := `{"layout":{"version":1,"cards":[{"id":"fleet","type":"hosts","x":0,"y":0,"w":12,"h":8,"settings":{"title":"Hosts"}},` +
		`{"id":"down","type":"stat","x":0,"y":8,"w":3,"h":2,"settings":{"metric":"hosts.down"},"css":":scope { outline: 1px solid red }"}],"css":""}}`
	w := r.do("PUT", "/api/dashboards/home", body)
	r.want(w, 200)
	d = decode[dashOut](t, w)
	if d.IsDefault || len(d.Layout.Cards) != 2 || d.Layout.Cards[1].CSS == "" || d.UpdatedAt == "" {
		t.Fatalf("saved: %+v", d)
	}
	d = decode[dashOut](t, r.do("GET", "/api/dashboards/home", ""))
	if d.IsDefault || d.Layout.Cards[0].W != 12 || !strings.Contains(string(d.Layout.Cards[0].Settings), "Hosts") {
		t.Fatalf("read back: %+v", d)
	}
	list := decode[[]struct {
		ID        string `json:"id"`
		IsDefault bool   `json:"isDefault"`
	}](t, r.do("GET", "/api/dashboards", ""))
	if len(list) != 1 || list[0].ID != "home" || list[0].IsDefault {
		t.Fatalf("list: %+v", list)
	}

	// Refused: an unknown type, an overlap, CSS that loads from elsewhere,
	// a broken name.
	for _, bad := range []string{
		`{"layout":{"cards":[{"id":"a","type":"radar","x":0,"y":0,"w":3,"h":2}]}}`,
		`{"layout":{"cards":[{"id":"a","type":"stat","x":0,"y":0,"w":3,"h":2},{"id":"b","type":"stat","x":2,"y":1,"w":3,"h":2}]}}`,
		`{"layout":{"cards":[{"id":"a","type":"stat","x":0,"y":0,"w":3,"h":2,"css":":scope{background:url(https://x.example/a.png)}"}]}}`,
		`{"layout":{"cards":[],"css":"@import url(/x.css);"}}`,
		`{"name":"","layout":{"cards":[]}}`,
		`{"name":"Home"}`,
	} {
		w := r.do("PUT", "/api/dashboards/home", bad)
		r.want(w, 400)
		if !strings.Contains(w.Body.String(), "error") {
			t.Fatalf("no error message: %s", w.Body.String())
		}
	}

	w = r.do("POST", "/api/dashboards/home/reset", "")
	r.want(w, 200)
	if d := decode[dashOut](t, w); !d.IsDefault || len(d.Layout.Cards) != 3 {
		t.Fatalf("after reset: %+v", d)
	}
}

func TestDashboardSettings(t *testing.T) {
	r := withDashboards(t)
	if s := decode[struct{ Advanced bool }](t, r.do("GET", "/api/settings/dashboard", "")); s.Advanced {
		t.Fatal("advanced mode is on by default")
	}
	r.want(r.do("PUT", "/api/settings/dashboard", `{"advanced":true}`), 200)
	r.want(r.do("PUT", "/api/settings/dashboard", `{"advanced":true,"other":1}`), 400)
	if d := decode[dashOut](t, r.do("GET", "/api/dashboards/home", "")); !d.Advanced {
		t.Fatal("the dashboard does not report advanced mode")
	}
}

func TestDashboardsOff(t *testing.T) {
	r := newRig(t, nil)
	r.want(r.do("GET", "/api/dashboards/home", ""), 503)
}

func TestContentSecurityPolicy(t *testing.T) {
	r := withDashboards(t)
	for _, path := range []string{"/", "/api/dashboards/home", "/api/health"} {
		w := r.do("GET", path, "")
		csp := w.Header().Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "img-src 'self' data: blob:", "font-src 'self' data:", "style-src 'self' 'unsafe-inline'", "connect-src 'self'", "object-src 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q lacks %q", path, csp, want)
			}
		}
		// No source outside this origin is allowed for anything CSS can load.
		for _, dir := range strings.Split(csp, ";") {
			f := strings.Fields(dir)
			if len(f) == 0 {
				continue
			}
			for _, src := range f[1:] {
				switch src {
				case "'self'", "'unsafe-inline'", "'none'", "data:", "blob:":
				default:
					t.Errorf("%s: directive %q allows %q", path, f[0], src)
				}
			}
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", path)
		}
	}
}

type versionList struct {
	Keep     int `json:"keep"`
	Versions []struct {
		N      int    `json:"n"`
		Actor  string `json:"actor"`
		Source string `json:"source"`
		Note   string `json:"note"`
		Cards  int    `json:"cards"`
	} `json:"versions"`
}

// asUser serves the rig's handler as a signed-in user.
func asUser(r *rig, name string) {
	inner := r.h
	r.h = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		inner.ServeHTTP(w, req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: name, Method: "basic"})))
	})
}

func TestWebSaveStoresVersionsAndRollsBack(t *testing.T) {
	r := withDashboards(t)
	asUser(r, "alex")
	one := `{"layout":{"version":1,"cards":[{"id":"fleet","type":"hosts","x":0,"y":0,"w":12,"h":8}],"css":""}}`
	two := `{"layout":{"version":1,"cards":[{"id":"fleet","type":"hosts","x":0,"y":0,"w":6,"h":8},{"id":"p","type":"issues","x":6,"y":0,"w":6,"h":8}],"css":""}}`
	r.want(r.do("PUT", "/api/dashboards/home", one), 200)
	r.want(r.do("PUT", "/api/dashboards/home", two), 200)
	r.want(r.do("PUT", "/api/dashboards/home", `{"layout":{"cards":[{"id":"a","type":"radar","x":0,"y":0,"w":3,"h":2}]}}`), 400)

	v := decode[versionList](t, r.do("GET", "/api/dashboards/home/versions", ""))
	if v.Keep != 100 || len(v.Versions) != 2 || v.Versions[0].N != 2 || v.Versions[0].Actor != "alex" || v.Versions[0].Source != "web" || v.Versions[0].Cards != 2 || v.Versions[1].Cards != 1 {
		t.Fatalf("versions: %+v", v)
	}
	one1 := decode[struct {
		N      int             `json:"n"`
		Layout json.RawMessage `json:"layout"`
	}](t, r.do("GET", "/api/dashboards/home/versions/1", ""))
	if one1.N != 1 || !strings.Contains(string(one1.Layout), `"w":12`) {
		t.Fatalf("version 1: %+v", one1)
	}
	r.want(r.do("GET", "/api/dashboards/home/versions/9", ""), 404)
	r.want(r.do("GET", "/api/dashboards/home/versions/x", ""), 400)
	r.want(r.do("GET", "/api/dashboards/desk/versions", ""), 404)
	r.want(r.do("POST", "/api/dashboards/home/versions/9/rollback", ""), 404)

	d := decode[dashOut](t, r.do("POST", "/api/dashboards/home/versions/1/rollback", ""))
	if len(d.Layout.Cards) != 1 || d.Layout.Cards[0].W != 12 {
		t.Fatalf("rolled back: %+v", d)
	}
	v = decode[versionList](t, r.do("GET", "/api/dashboards/home/versions", ""))
	if len(v.Versions) != 3 || v.Versions[0].N != 3 || v.Versions[0].Note != "rollback to version 1" {
		t.Fatalf("after rollback: %+v", v.Versions[0])
	}
	r.want(r.do("POST", "/api/dashboards/home/reset", ""), 200)
	v = decode[versionList](t, r.do("GET", "/api/dashboards/home/versions", ""))
	if len(v.Versions) != 4 || v.Versions[0].Cards != 3 {
		t.Fatalf("reset is a version: %+v", v.Versions[0])
	}
}

func TestMCPAuditEndpoint(t *testing.T) {
	r := newRig(t, nil)
	r.want(r.do("GET", "/api/mcp/audit", ""), 503)
	r.h = (&api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, MCPAudit: r.db}).Handler()
	if err := r.db.PutMCPAudit(store.MCPAuditRow{At: r.now, Actor: "ops-laptop", Tool: "create_rule", Arguments: `{"rule":{"name":"x"}}`, Outcome: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := r.db.PutMCPAudit(store.MCPAuditRow{At: r.now.Add(time.Minute), Actor: "triage", Tool: "delete_rule", Arguments: `{"id":9}`, Outcome: "error", Error: "not found"}); err != nil {
		t.Fatal(err)
	}
	out := decode[struct {
		Keep    int `json:"keep"`
		Entries []struct {
			Actor, Tool, Outcome, Error, Arguments string
		} `json:"entries"`
	}](t, r.do("GET", "/api/mcp/audit?limit=5", ""))
	if out.Keep != 5000 || len(out.Entries) != 2 || out.Entries[0].Tool != "delete_rule" || out.Entries[0].Outcome != "error" || out.Entries[1].Actor != "ops-laptop" {
		t.Fatalf("audit: %+v", out)
	}
	r.want(r.do("GET", "/api/mcp/audit?limit=0", ""), 400)
	r.want(r.do("GET", "/api/mcp/audit?limit=501", ""), 400)
}

func TestDashboardPagesAPI(t *testing.T) {
	r := withDashboards(t)
	w := r.do("POST", "/api/dashboards", `{"name":"Rack"}`)
	r.want(w, 201)
	if d := decode[dashOut](t, w); d.ID != "rack" || !d.IsDefault || len(d.Layout.Cards) != 0 {
		t.Fatalf("created: %+v", d)
	}
	r.want(r.do("POST", "/api/dashboards", `{"name":""}`), 400)
	r.want(r.do("POST", "/api/dashboards", `{"title":"x"}`), 400)
	r.want(r.do("PUT", "/api/dashboards/rack", `{"layout":{"version":1,"cards":[{"id":"s","type":"stat","x":0,"y":0,"w":3,"h":2}],"css":""}}`), 200)
	r.want(r.do("GET", "/api/dashboards/rack/versions", ""), 200)
	type page struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Position int    `json:"position"`
	}
	pages := decode[[]page](t, r.do("PATCH", "/api/dashboards/rack", `{"position":0,"name":"Rack 2"}`))
	if len(pages) != 2 || pages[0].ID != "rack" || pages[0].Name != "Rack 2" || pages[1].ID != "home" || pages[1].Position != 1 {
		t.Fatalf("after patch: %+v", pages)
	}
	if got := decode[[]page](t, r.do("GET", "/api/dashboards", "")); got[0].ID != "rack" {
		t.Fatalf("list order: %+v", got)
	}
	r.want(r.do("PATCH", "/api/dashboards/rack", `{}`), 400)
	r.want(r.do("PATCH", "/api/dashboards/rack", `{"position":2}`), 400)
	r.want(r.do("PATCH", "/api/dashboards/nope", `{"name":"x"}`), 404)
	r.want(r.do("DELETE", "/api/dashboards/home", ""), 400)
	pages = decode[[]page](t, r.do("DELETE", "/api/dashboards/rack", ""))
	if len(pages) != 1 || pages[0].ID != "home" || pages[0].Position != 0 {
		t.Fatalf("after delete: %+v", pages)
	}
	r.want(r.do("GET", "/api/dashboards/rack", ""), 404)
	r.want(r.do("GET", "/api/dashboards/rack/versions", ""), 404)
}
