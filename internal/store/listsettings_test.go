package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func lrow(id, cfg string) ListRow {
	return ListRow{ID: id, Config: json.RawMessage(cfg)}
}

func ident(raw json.RawMessage) json.RawMessage { return raw }

func ids(rows []ListRow) string {
	var out []string
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return strings.Join(out, ",")
}

func TestListRowsKeepOrder(t *testing.T) {
	s := openTemp(t)
	err := s.PutConfig(nil, []ListPut{{List: "channels", Redact: ident, Rows: []ListRow{
		lrow("b", `{"id":"b","type":"mqtt"}`), lrow("a", `{"id":"a","type":"mqtt"}`), lrow("c", `{"id":"c","type":"mqtt"}`)}}}, "ann", "ui")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListRows("channels")
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(rows); got != "b,a,c" {
		t.Fatalf("order = %s, want b,a,c", got)
	}
	if rows[0].UpdatedBy != "ann" || rows[0].ManagedBy != "ui" || rows[0].UpdatedAt.IsZero() {
		t.Errorf("row = %+v", rows[0])
	}
}

func TestListIDsUnique(t *testing.T) {
	s := openTemp(t)
	err := s.PutConfig(nil, []ListPut{{List: "channels", Redact: ident, Rows: []ListRow{
		lrow("a", `{"id":"a"}`), lrow("a", `{"id":"a","type":"x"}`)}}}, "ann", "ui")
	if err == nil || !strings.Contains(err.Error(), `"a"`) {
		t.Fatalf("err = %v, want a duplicate id error naming a", err)
	}
	rows, _ := s.ListRows("channels")
	if len(rows) != 0 {
		t.Errorf("rows stored: %v", ids(rows))
	}
	// The primary key backs it up: a second insert of one id fails too.
	mustExec(t, s.db, `INSERT INTO channels_cfg (id, position, config, updated_at, updated_by) VALUES ('x', 0, '{}', 't', 'u')`)
	if _, err := s.db.Exec(`INSERT INTO channels_cfg (id, position, config, updated_at, updated_by) VALUES ('x', 1, '{}', 't', 'u')`); err == nil {
		t.Error("table accepted two rows with one id")
	}
}

func TestPutListReplacesAndAudits(t *testing.T) {
	s := openTemp(t)
	put := func(by string, rows ...ListRow) {
		t.Helper()
		if err := s.PutConfig(nil, []ListPut{{List: "ingest.senders", Redact: ident, Rows: rows}}, by, "ui"); err != nil {
			t.Fatal(err)
		}
	}
	put("ann", lrow("s1", `{"name":"s1","token_env":"secret:s1"}`), lrow("s2", `{"name":"s2","token_env":"secret:s2"}`))
	put("bob", lrow("s2", `{"name":"s2","token_env":"secret:s2"}`), lrow("s3", `{"name":"s3","token_env":"secret:s3"}`))
	rows, _ := s.ListRows("ingest.senders")
	if got := ids(rows); got != "s2,s3" {
		t.Fatalf("rows = %s, want s2,s3", got)
	}
	if rows[0].UpdatedBy != "ann" {
		t.Errorf("an unchanged row keeps its actor: %q", rows[0].UpdatedBy)
	}
	audit, err := s.SettingsAudit(20, 0)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, a := range audit {
		keys = append(keys, a.Key+"/"+a.Actor+"/"+a.Via)
	}
	got := strings.Join(keys, " ")
	// Two adds by ann; s1 removed and s3 added by bob; s2 unchanged: no row.
	for _, want := range []string{"ingest.senders[s1]/ann/ui", "ingest.senders[s2]/ann/ui", "ingest.senders[s3]/bob/ui", "ingest.senders[s1]/bob/ui"} {
		if !strings.Contains(got, want) {
			t.Errorf("audit lacks %s: %s", want, got)
		}
	}
	if len(audit) != 4 {
		t.Errorf("audit rows = %d, want 4: %s", len(audit), got)
	}
}

func TestPutConfigIsOneTransaction(t *testing.T) {
	s := openTemp(t)
	mustExec(t, s.db, `CREATE TRIGGER probe_boom BEFORE INSERT ON probe_checks WHEN NEW.id = 'bad'
		BEGIN SELECT RAISE(ABORT, 'boom'); END`)
	err := s.PutConfig([]SettingRow{{Key: "storage.snapshot.keep", Value: json.RawMessage(`3`)}},
		[]ListPut{{List: "probes.checks", Redact: ident, Rows: []ListRow{lrow("ok", `{}`), lrow("bad", `{}`)}}}, "ann", "import")
	if err == nil {
		t.Fatal("want the trigger error")
	}
	if rows, _ := s.SettingRows("storage."); len(rows) != 0 {
		t.Errorf("setting stored: %v", rows)
	}
	if rows, _ := s.ListRows("probes.checks"); len(rows) != 0 {
		t.Errorf("list rows stored: %v", ids(rows))
	}
	if audit, _ := s.SettingsAudit(10, 0); len(audit) != 0 {
		t.Errorf("audit rows: %+v", audit)
	}
}

func TestListRowsRefuseBadInput(t *testing.T) {
	s := openTemp(t)
	for name, p := range map[string]ListPut{
		"unknown list": {List: "nope", Redact: ident, Rows: []ListRow{lrow("a", `{}`)}},
		"empty id":     {List: "channels", Redact: ident, Rows: []ListRow{lrow("", `{}`)}},
		"bad json":     {List: "channels", Redact: ident, Rows: []ListRow{lrow("a", `{bad`)}},
		"not object":   {List: "channels", Redact: ident, Rows: []ListRow{lrow("a", `[1]`)}},
	} {
		if err := s.PutConfig(nil, []ListPut{p}, "ann", "ui"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A list write without Redact would copy raw items into the audit.
	if err := s.PutConfig(nil, []ListPut{{List: "channels", Rows: []ListRow{lrow("a", `{}`)}}}, "ann", "ui"); err == nil || !strings.Contains(err.Error(), "Redact") {
		t.Errorf("a list put without Redact: err = %v, want a refusal naming Redact", err)
	}
	if err := s.PutConfig(nil, []ListPut{{List: "channels", Redact: ident}}, "ann", "nowhere"); err == nil {
		t.Error("unknown via accepted")
	}
	if _, err := s.ListRows("nope"); err == nil {
		t.Error("ListRows accepted an unknown list")
	}
}

func TestListTablesCoverTheLists(t *testing.T) {
	s := openTemp(t)
	for _, l := range []string{"channels", "probes.checks", "probes.groups", "ingest.senders"} {
		if _, err := s.ListRows(l); err != nil {
			t.Errorf("%s: %v", l, err)
		}
	}
}

func TestPutListKeepLeavesOtherRows(t *testing.T) {
	s := openTemp(t)
	put := func(keep bool, rows ...ListRow) {
		t.Helper()
		if err := s.PutConfig(nil, []ListPut{{List: "probes.groups", Redact: ident, Rows: rows, Keep: keep}}, "ann", "import"); err != nil {
			t.Fatal(err)
		}
	}
	put(false, lrow("a", `{"node":"a"}`), lrow("b", `{"node":"b"}`))
	put(true, ListRow{ID: "c", Position: 2, Config: json.RawMessage(`{"node":"c"}`)})
	rows, _ := s.ListRows("probes.groups")
	if got := ids(rows); got != "a,b,c" {
		t.Fatalf("rows = %s, want a,b,c", got)
	}
	put(false, lrow("c", `{"node":"c"}`))
	rows, _ = s.ListRows("probes.groups")
	if got := ids(rows); got != "c" {
		t.Fatalf("rows = %s, want c", got)
	}
}

// The copies of items in the audit pass through Redact, so a secret written
// into a saved item by hand never reaches the audit when the item is replaced,
// removed or added.
func TestListAuditCopiesAreRedacted(t *testing.T) {
	s := openTemp(t)
	mustExec(t, s.db, `INSERT INTO channels_cfg (id, position, config, updated_at, updated_by) VALUES ('old', 0, '{"id":"old","token":"sk-live-1"}', 't', 'u')`)
	mustExec(t, s.db, `INSERT INTO channels_cfg (id, position, config, updated_at, updated_by) VALUES ('gone', 1, '{"id":"gone","token":"sk-live-2"}', 't', 'u')`)
	redact := func(raw json.RawMessage) json.RawMessage {
		return json.RawMessage(strings.ReplaceAll(string(raw), "sk-live", "(withheld)"))
	}
	err := s.PutConfig(nil, []ListPut{{List: "channels", Redact: redact, Rows: []ListRow{
		lrow("old", `{"id":"old","token":"sk-live-3"}`)}}}, "ann", "ui")
	if err != nil {
		t.Fatal(err)
	}
	audit, err := s.SettingsAudit(10, 0)
	if err != nil || len(audit) != 2 {
		t.Fatalf("audit = %+v %v", audit, err)
	}
	for _, a := range audit {
		for _, v := range []*string{a.Old, a.New} {
			if v != nil && strings.Contains(*v, "sk-live") {
				t.Errorf("%s: the audit holds a secret: %s", a.Key, *v)
			}
		}
	}
	rows, _ := s.ListRows("channels")
	if len(rows) != 1 || !strings.Contains(string(rows[0].Config), "sk-live-3") {
		t.Errorf("the stored row is changed by the redaction: %+v", rows)
	}
}
