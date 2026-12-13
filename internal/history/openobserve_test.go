package history

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const o2pass = "o2-secret-password-123"

func fakeO2(t *testing.T, queries *[]string) *httptest.Server {
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("panopticon:"+o2pass))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/homelab/prometheus/api/v1/query_range" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != want {
			http.Error(w, "Unauthorized "+r.Header.Get("Authorization"), http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		*queries = append(*queries, q.Get("query")+" step="+q.Get("step")+" start="+q.Get("start"))
		res := []map[string]any{}
		if strings.Contains(q.Get("query"), `instance="orion"`) {
			res = append(res, map[string]any{"metric": map[string]string{"instance": "orion"},
				"values": [][2]any{{float64(t0.Add(-2 * time.Minute).Unix()), "91.5"}, {float64(t0.Add(-time.Minute).Unix()), "NaN"}, {float64(t0.Unix()), "92"}}})
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": res}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOpenObserveMapsKeysAndReadsRanges(t *testing.T) {
	var queries []string
	srv := fakeO2(t, &queries)
	o, err := NewO2(O2Config{URL: srv.URL, Org: "homelab", Stream: "node_filesystem_avail_bytes", User: "panopticon", Password: o2pass,
		Step: time.Minute, Map: []O2Map{
			{Key: "fs_usage/*", Query: `100 - 100 * {stream}{instance="{node}",mount="{match}"}`},
		}})
	if err != nil {
		t.Fatal(err)
	}
	got, reasons, err := o.Fetch(context.Background(), refs("orion/fs_usage/root", "heron/fs_usage/root", "orion/memory_used"), t0.Add(-time.Hour), t0)
	if err != nil {
		t.Fatal(err)
	}
	s := got["orion/fs_usage/root"]
	if s.Ref != `100 - 100 * node_filesystem_avail_bytes{instance="orion",mount="root"}` || len(s.Points) != 3 || *s.Points[0].Num != 91.5 ||
		s.Points[1].Num != nil || s.Hold != 2*time.Minute {
		t.Fatalf("series %+v", s)
	}
	if !strings.Contains(reasons["heron/fs_usage/root"], "no data") || !strings.Contains(reasons["orion/memory_used"], "no query") {
		t.Fatalf("reasons %v", reasons)
	}
	if len(queries) != 2 || !strings.Contains(queries[0], "step=60s") {
		t.Fatalf("queries %v", queries)
	}

	// A week at a 1 s step would exceed the point limit: the step grows.
	o.c.Step = time.Second
	queries = nil
	o.Fetch(context.Background(), refs("orion/fs_usage/root"), t0.Add(-7*24*time.Hour), t0)
	if !strings.Contains(queries[0], "step=61s") {
		t.Fatalf("queries %v", queries)
	}
}

func TestOpenObserveSecretNeverInErrors(t *testing.T) {
	var queries []string
	srv := fakeO2(t, &queries)
	o, err := NewO2(O2Config{URL: srv.URL, Org: "homelab", User: "panopticon", Password: "wrong-" + o2pass,
		Map: []O2Map{{Key: "*", Query: "up"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = o.Fetch(context.Background(), refs("orion/x"), t0.Add(-time.Hour), t0)
	if err == nil {
		t.Fatal("want a 401")
	}
	if strings.Contains(err.Error(), o2pass) || strings.Contains(err.Error(), base64.StdEncoding.EncodeToString([]byte("panopticon:wrong-"+o2pass))) {
		t.Fatalf("secret in error: %v", err)
	}
	if _, err := NewO2(O2Config{URL: srv.URL}); err == nil {
		t.Fatal("no credentials accepted")
	}
}

func TestGlobMatch(t *testing.T) {
	for _, c := range []struct {
		p, s, match string
		ok          bool
	}{
		{"fs_usage/*", "fs_usage/root", "root", true},
		{"*/raid_failed_devices", "md0/raid_failed_devices", "md0", true},
		{"memory_used", "memory_used", "", true},
		{"fs_usage/*", "memory_used", "", false},
		{"temp?/*", "temp1/cpu", "cpu", true},
		{"a*", "", "", false},
	} {
		m, ok := globMatch(c.p, c.s)
		if ok != c.ok || m != c.match {
			t.Errorf("%s ~ %s: %q %v", c.p, c.s, m, ok)
		}
	}
}

func TestOpenObserveSeriesPingAndStatusError(t *testing.T) {
	var queries []string
	srv := fakeO2(t, &queries)
	o, err := NewO2(O2Config{URL: srv.URL, Org: "homelab", User: "panopticon", Password: "wrong-" + o2pass,
		Map: []O2Map{{Key: "*", Query: "up"}}})
	if err != nil {
		t.Fatal(err)
	}
	err = o.Ping(context.Background())
	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusUnauthorized || strings.Contains(err.Error(), "wrong-") {
		t.Fatalf("ping: %v", err)
	}
	if _, _, err := o.Series(context.Background(), ItemRef{ID: "a/b", Node: "a", Key: "b"}, t0.Add(-time.Hour), t0); !errors.As(err, &se) {
		t.Fatalf("series: %v", err)
	}
}

// errors.As still finds the status error, with its body redacted.
func TestOpenObserveStatusErrorBodyRedacted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "echo "+r.Header.Get("Authorization")+" pw="+o2pass, http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	o, err := NewO2(O2Config{URL: srv.URL, Org: "homelab", User: "panopticon", Password: o2pass, Map: []O2Map{{Key: "*", Query: "up"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = o.Fetch(context.Background(), refs("orion/x"), t0.Add(-time.Hour), t0)
	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusInternalServerError {
		t.Fatalf("no status error: %v", err)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte("panopticon:" + o2pass))
	for _, s := range []string{o2pass, b64} {
		if strings.Contains(se.Body, s) || strings.Contains(err.Error(), s) {
			t.Errorf("credential %q in %q / %q", s, se.Body, err.Error())
		}
	}
}
