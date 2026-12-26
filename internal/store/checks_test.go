package store

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var checkT0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func checkResult(node, check string, at time.Time, ok bool, lat float64) CheckResult {
	r := CheckResult{Node: node, Check: check, At: at, OK: ok, LatencyMS: lat}
	if !ok {
		r.Err = "timeout"
	}
	return r
}

func appendChecks(t *testing.T, s *Store, rs []CheckResult, cs []CheckChange) {
	t.Helper()
	if err := s.AppendCheckResults(rs, cs); err != nil {
		t.Fatal(err)
	}
}

func rawChecks(t *testing.T, s *Store, node, check string) []CheckResult {
	t.Helper()
	out, err := s.CheckResults(node, check, time.Time{}, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func rollups(t *testing.T, s *Store, node, check string) []CheckRollup {
	t.Helper()
	out, err := s.CheckRollups(node, check, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAppendCheckResultsFoldsRollup(t *testing.T) {
	s := openTemp(t)
	quiet := checkResult("host1", "web", checkT0.Add(59*time.Minute), true, 20)
	quiet.Quiet = true
	in := []CheckResult{
		checkResult("host1", "web", checkT0.Add(5*time.Minute), true, 10),
		checkResult("host1", "web", checkT0.Add(20*time.Minute), false, 30),
		quiet,
	}
	appendChecks(t, s, in, nil)
	want := CheckRollup{Node: "host1", Check: "web", Hour: checkT0, Total: 3, OK: 1, Maint: 1, LatMin: 10, LatSum: 60, LatMax: 30}
	if got := rollups(t, s, "host1", "web"); len(got) != 1 || got[0] != want {
		t.Errorf("rollups %+v, want %+v", got, want)
	}
	got := rawChecks(t, s, "host1", "web")
	if len(got) != 3 {
		t.Fatalf("%d results, want 3", len(got))
	}
	for i := range in {
		if got[i] != in[i] {
			t.Errorf("result %d: %+v, want %+v", i, got[i], in[i])
		}
	}
}

func TestAppendAcrossHourBoundary(t *testing.T) {
	s := openTemp(t)
	appendChecks(t, s, []CheckResult{
		checkResult("host1", "web", checkT0.Add(time.Hour-time.Second), true, 10),
		checkResult("host1", "web", checkT0.Add(time.Hour), true, 20),
	}, nil)
	got := rollups(t, s, "host1", "web")
	if len(got) != 2 {
		t.Fatalf("rollups %+v, want two", got)
	}
	if !got[0].Hour.Equal(checkT0) || got[0].Total != 1 || got[0].LatSum != 10 ||
		!got[1].Hour.Equal(checkT0.Add(time.Hour)) || got[1].Total != 1 || got[1].LatSum != 20 {
		t.Errorf("rollups %+v", got)
	}
}

func TestAppendSameSecondReplaces(t *testing.T) {
	s := openTemp(t)
	appendChecks(t, s, []CheckResult{checkResult("host1", "web", checkT0, true, 10)}, nil)
	appendChecks(t, s, []CheckResult{checkResult("host1", "web", checkT0.Add(500*time.Millisecond), false, 30)}, nil)
	got := rawChecks(t, s, "host1", "web")
	if len(got) != 1 || got[0].OK || got[0].Err != "timeout" || !got[0].At.Equal(checkT0) {
		t.Errorf("results %+v, want the failed one at second resolution", got)
	}
	r := rollups(t, s, "host1", "web")
	if len(r) != 1 || r[0].Total != 1 || r[0].OK != 0 || r[0].LatSum != 30 {
		t.Errorf("rollups %+v", r)
	}
}

// from is included and to is not, so adjacent spans never count a row twice.
func TestCheckResultsAndRollupsSpan(t *testing.T) {
	s := openTemp(t)
	var in []CheckResult
	for i := 0; i < 4; i++ {
		in = append(in, checkResult("host1", "web", checkT0.Add(time.Duration(i)*time.Hour), true, float64(i)))
	}
	appendChecks(t, s, in, nil)
	got, err := s.CheckResults("host1", "web", checkT0.Add(time.Hour), checkT0.Add(3*time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].LatencyMS != 1 || got[1].LatencyMS != 2 {
		t.Errorf("results %+v, want hours 1 and 2", got)
	}
	// A limit keeps the newest rows, still oldest first.
	got, err = s.CheckResults("host1", "web", time.Time{}, time.Time{}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].LatencyMS != 2 || got[1].LatencyMS != 3 {
		t.Errorf("limited results %+v, want hours 2 and 3", got)
	}
	r, err := s.CheckRollups("host1", "web", checkT0.Add(time.Hour), checkT0.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(r) != 2 || !r[0].Hour.Equal(checkT0.Add(time.Hour)) || !r[1].Hour.Equal(checkT0.Add(2*time.Hour)) {
		t.Errorf("rollups %+v, want hours 1 and 2", r)
	}
}

func TestRecentCheckResults(t *testing.T) {
	s := openTemp(t)
	var in []CheckResult
	for i := 0; i < 70; i++ {
		in = append(in, checkResult("host1", "web", checkT0.Add(time.Duration(i)*time.Minute), true, float64(i)))
	}
	for i := 0; i < 5; i++ {
		in = append(in, checkResult("host2", "db", checkT0.Add(time.Duration(i)*time.Minute), true, float64(i)))
	}
	appendChecks(t, s, in, nil)
	got, err := s.RecentCheckResults(60)
	if err != nil {
		t.Fatal(err)
	}
	web, db := got["host1/web"], got["host2/db"]
	if len(got) != 2 || len(web) != 60 || len(db) != 5 {
		t.Fatalf("%d checks, %d web, %d db", len(got), len(web), len(db))
	}
	for i, r := range web {
		if r.LatencyMS != float64(i+10) || r.Node != "host1" || r.Check != "web" {
			t.Fatalf("web %d: %+v, want the newest 60 oldest first", i, r)
		}
	}
	for i, r := range db {
		if r.LatencyMS != float64(i) {
			t.Fatalf("db %d: %+v", i, r)
		}
	}
}

func TestCheckChangesPaged(t *testing.T) {
	s := openTemp(t)
	var in []CheckChange
	for i := 0; i < 120; i++ {
		c := CheckChange{Node: "host1", Check: "web", At: checkT0.Add(time.Duration(i) * time.Minute), State: "up"}
		if i%2 == 1 {
			c.State, c.Err = "down", "refused"
		}
		in = append(in, c)
	}
	appendChecks(t, s, nil, in)
	appendChecks(t, s, nil, in) // a second write of the same changes adds nothing
	appendChecks(t, s, nil, []CheckChange{{Node: "host2", Check: "db", At: checkT0, State: "up"}})

	first, err := s.CheckChanges("host1", "web", time.Time{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 50 || first[0] != in[119] || first[49] != in[70] {
		t.Fatalf("first page %d rows: %+v", len(first), first)
	}
	next, err := s.CheckChanges("host1", "web", first[49].At, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(next) != 50 || next[0] != in[69] || next[49] != in[20] {
		t.Fatalf("second page %d rows: %+v", len(next), next)
	}
}

func TestCheckPausesPutReplaceDelete(t *testing.T) {
	s := openTemp(t)
	p := CheckPause{Node: "host1", Check: "web", Note: "first", SetBy: "admin", Source: "web", SetAt: checkT0}
	if err := s.PutCheckPause(p); err != nil {
		t.Fatal(err)
	}
	p.Note, p.Until, p.Source = "second", checkT0.Add(time.Hour), "mcp"
	if err := s.PutCheckPause(p); err != nil {
		t.Fatal(err)
	}
	got, err := s.CheckPauses()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != p {
		t.Fatalf("pauses %+v, want %+v", got, p)
	}
	if ok, err := s.DeleteCheckPause("host1", "web"); err != nil || !ok {
		t.Errorf("delete: %v %v", ok, err)
	}
	if ok, err := s.DeleteCheckPause("host1", "web"); err != nil || ok {
		t.Errorf("second delete: %v %v", ok, err)
	}
}

func TestCheckPauseJSON(t *testing.T) {
	p := CheckPause{Node: "host1", Check: "web", Note: "n", SetBy: "admin", Source: "web", SetAt: checkT0}
	for until, want := range map[time.Time]string{
		{}:                     `"until":""`,
		checkT0.Add(time.Hour): `"until":"2026-12-20T11:00:00Z"`,
	} {
		p.Until = until
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		got := string(b)
		for _, part := range []string{want, `"note":"n"`, `"setBy":"admin"`, `"source":"web"`, `"setAt":"2026-12-20T10:00:00Z"`} {
			if !strings.Contains(got, part) {
				t.Errorf("%s lacks %s", got, part)
			}
		}
		if strings.Contains(got, "host1") || strings.Count(got, `"until"`) != 1 {
			t.Errorf("unexpected fields: %s", got)
		}
	}
}

func TestPruneCheckResultsAndHistory(t *testing.T) {
	s := openTemp(t)
	cut := checkT0
	old, kept := cut.Add(-48*time.Hour), cut.Add(time.Hour)
	var in []CheckResult
	// More than one batch of old rows.
	for i := 0; i < pruneBatch+50; i++ {
		in = append(in, checkResult("host1", "web", old.Add(time.Duration(i)*time.Second), true, 1))
	}
	in = append(in, checkResult("host1", "web", cut, true, 1), checkResult("host1", "web", kept, true, 1))
	appendChecks(t, s, in, []CheckChange{
		{Node: "host1", Check: "web", At: old, State: "up"},
		{Node: "host1", Check: "web", At: kept, State: "down"},
	})
	if err := s.PutCheckPause(CheckPause{Node: "host1", Check: "web", SetAt: old}); err != nil {
		t.Fatal(err)
	}

	n, err := s.PruneStore("check_results", cut)
	if err != nil || n != pruneBatch+50 {
		t.Fatalf("results: n %d err %v", n, err)
	}
	if got := rawChecks(t, s, "host1", "web"); len(got) != 2 {
		t.Errorf("%d results left, want 2", len(got))
	}
	if got := rollups(t, s, "host1", "web"); len(got) != 3 {
		t.Errorf("%d rollups after pruning results, want 3", len(got))
	}

	n, err = s.PruneStore("check_history", cut)
	if err != nil || n != 2 { // one old rollup, one old change
		t.Fatalf("history: n %d err %v", n, err)
	}
	if got := rollups(t, s, "host1", "web"); len(got) != 2 || !got[0].Hour.Equal(cut) {
		t.Errorf("rollups left %+v", got)
	}
	ch, err := s.CheckChanges("host1", "web", time.Time{}, 0)
	if err != nil || len(ch) != 1 || ch[0].State != "down" {
		t.Errorf("changes left %+v %v", ch, err)
	}
	if p, err := s.CheckPauses(); err != nil || len(p) != 1 {
		t.Errorf("pauses %+v %v", p, err)
	}
	infos, err := s.DataStores()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range infos {
		if (i.ID == "check_results" || i.ID == "check_history") && i.Oldest != cut.Format(time.RFC3339) {
			t.Errorf("%s oldest %q, want %s", i.ID, i.Oldest, cut.Format(time.RFC3339))
		}
	}
}

func TestPutCheckRollupsAndDeleteCheck(t *testing.T) {
	s := openTemp(t)
	r := CheckRollup{Node: "host1", Check: "web", Hour: checkT0, Total: 60, OK: 59, LatMin: 8, LatSum: 600, LatMax: 16}
	other := r
	other.Check = "db"
	for _, total := range []int{30, 60} {
		r.Total = total
		if err := s.PutCheckRollups([]CheckRollup{r, other}); err != nil {
			t.Fatal(err)
		}
	}
	if got := rollups(t, s, "host1", "web"); len(got) != 1 || got[0] != r {
		t.Fatalf("rollups %+v, want %+v", got, r)
	}
	for _, id := range []string{"web", "db"} {
		appendChecks(t, s, []CheckResult{checkResult("host1", id, checkT0.Add(time.Hour), true, 10)},
			[]CheckChange{{Node: "host1", Check: id, At: checkT0, State: "up"}})
	}
	if err := s.DeleteCheck("host1", "web"); err != nil {
		t.Fatal(err)
	}
	left := func(id string) int {
		cs, err := s.CheckChanges("host1", id, time.Time{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return len(rawChecks(t, s, "host1", id)) + len(rollups(t, s, "host1", id)) + len(cs)
	}
	if left("web") != 0 || left("db") != 4 {
		t.Errorf("rows left: web %d, db %d, want 0 and 4", left("web"), left("db"))
	}
}
