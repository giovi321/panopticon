package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/store"
)

func lrowOf(id, cfg string) store.ListRow {
	return store.ListRow{ID: id, Config: json.RawMessage(cfg), ManagedBy: "ui", UpdatedBy: "alex"}
}

// startLists resolves a file, stored rows and stored list rows the way the
// binary starts.
func startLists(t *testing.T, body string, env map[string]string, lists map[string][]store.ListRow, open Opener) (Effective, error) {
	t.Helper()
	if !strings.Contains(body, "broker:") {
		body = testBroker + body
	}
	f := loadFile(t, body)
	return Resolve(f, envOf(env), nil, open, WithLists(lists))
}

func mustStart(t *testing.T, body string, env map[string]string, lists map[string][]store.ListRow, open Opener) Effective {
	t.Helper()
	e, err := startLists(t, body, env, lists, open)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func rawRows(rows ...string) []json.RawMessage {
	var out []json.RawMessage
	for _, r := range rows {
		out = append(out, json.RawMessage(r))
	}
	return out
}

// testBroker gives the rows that name an mqtt channel the broker it needs.
const testBroker = "mqtt: {broker: 'tcp://host1:1883'}\n"

const fileChannel = testBroker + "channels:\n  - id: tg\n    type: telegram\n    settings: {chat_id: '1', token_env: TGTOK}\n"

var tgEnv = map[string]string{"TGTOK": "tok"}

func TestMergeFileHidesDB(t *testing.T) {
	type item struct{ id, from string }
	file := []item{{"a", "file"}, {"b", "file"}}
	db := []item{{"b", "db"}, {"c", "db"}}
	merged, hidden := MergeList(file, db, func(i item) string { return i.id })
	if !reflect.DeepEqual(hidden, []string{"b"}) {
		t.Fatalf("hidden = %v, want [b]", hidden)
	}
	want := []item{{"a", "file"}, {"b", "file"}, {"c", "db"}}
	if !reflect.DeepEqual(merged, want) {
		t.Fatalf("merged = %v, want %v", merged, want)
	}
	if m, h := MergeList[item](nil, nil, func(i item) string { return i.id }); len(m) != 0 || len(h) != 0 {
		t.Errorf("empty merge = %v %v", m, h)
	}
}

func TestStartMergesDBChannelsAndReportsHidden(t *testing.T) {
	e := mustStart(t, fileChannel, tgEnv, map[string][]store.ListRow{"channels": {
		lrowOf("tg", `{"id":"tg","type":"mqtt","settings":{"prefix":"x"}}`),
		lrowOf("mq", `{"id":"mq","type":"mqtt"}`),
	}}, nil)
	var ids []string
	for _, c := range e.Config.Channels {
		ids = append(ids, c.ID+"/"+c.Type)
	}
	if got := strings.Join(ids, " "); got != "tg/telegram mq/mqtt" {
		t.Fatalf("channels = %s", got)
	}
	var got []string
	for _, it := range e.Lists["channels"] {
		got = append(got, it.ID+":"+it.Source+":"+map[bool]string{true: "hidden", false: "shown"}[it.Hidden])
	}
	// The base's channel (a config file not imported yet) runs but is not
	// listed; the saved one it hides is.
	if s := strings.Join(got, " "); s != "tg:db:hidden mq:db:shown" {
		t.Fatalf("view = %s", s)
	}
	if e.Values["channels"].Source != "db" {
		t.Errorf("source = %q", e.Values["channels"].Source)
	}
	e2 := mustStart(t, "", nil, map[string][]store.ListRow{"channels": {lrowOf("mq", `{"id":"mq","type":"mqtt"}`)}}, nil)
	if e2.Values["channels"].Source != "db" {
		t.Errorf("db-only source = %q", e2.Values["channels"].Source)
	}
}

// A saved row with the id of a base channel can be saved; it stays hidden
// behind the base's while the base is read.
func TestStoredRowHiddenByBaseRowStaysEditable(t *testing.T) {
	e := mustStart(t, fileChannel, tgEnv, map[string][]store.ListRow{"channels": {lrowOf("tg", `{"id":"tg","type":"mqtt"}`)}}, nil)
	next, rows, err := CandidateList(e, "channels", rawRows(`{"id":"tg","type":"mqtt","enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || len(next.Lists["channels"]) != 1 || !next.Lists["channels"][0].Hidden {
		t.Errorf("rows = %v view = %+v", rows, next.Lists["channels"])
	}
	// Dropping the hidden row removes it.
	next, rows, err = CandidateList(e, "channels", nil)
	if err != nil || len(rows) != 0 || len(next.Lists["channels"]) != 0 {
		t.Errorf("rows = %v err = %v view = %+v", rows, err, next.Lists["channels"])
	}
}

func TestListIDsUnique(t *testing.T) {
	e := mustStart(t, "", nil, nil, nil)
	_, _, err := CandidateList(e, "channels", rawRows(`{"id":"a","type":"mqtt"}`, `{"id":"a","type":"mqtt"}`))
	if err == nil || !strings.Contains(err.Error(), `"a"`) {
		t.Fatalf("err = %v, want a duplicate id error", err)
	}
	for _, bad := range []string{`{"type":"mqtt"}`, `[1]`, `"x"`, `{"id":"","type":"mqtt"}`, `{"id":7,"type":"mqtt"}`} {
		if _, _, err := CandidateList(e, "channels", rawRows(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, _, err := CandidateList(e, "nope", nil); err == nil {
		t.Error("unknown list accepted")
	}
}

func TestChannelRowChecksComeFromTheLoader(t *testing.T) {
	e := mustStart(t, "", nil, nil, nil)
	_, _, err := CandidateList(e, "channels", rawRows(`{"id":"Bad Id","type":"mqtt"}`))
	if err == nil || !strings.Contains(err.Error(), "Bad Id") {
		t.Errorf("bad id: %v", err)
	}
	_, _, err = CandidateList(e, "channels", rawRows(`{"id":"a","type":"fax"}`))
	if err == nil || !strings.Contains(err.Error(), "fax") {
		t.Errorf("bad type: %v", err)
	}
	_, _, err = CandidateList(e, "channels", rawRows(`{"id":"a","type":"mqtt","colour":"red"}`))
	if err == nil || !strings.Contains(err.Error(), "colour") {
		t.Errorf("unknown field: %v", err)
	}
}

func TestListCrossFieldWithPagingChannels(t *testing.T) {
	env := map[string]string{"PANOPTICON_INT_WH": "s3cret-value"}
	e := mustStart(t, "maintenance: {paging_channels: [tg2]}\n"+fileChannel, mergeEnv(tgEnv, env), map[string][]store.ListRow{"channels": {
		lrowOf("tg2", `{"id":"tg2","type":"webhook","settings":{"url":"https://example.net/h","secret_env":"env:PANOPTICON_INT_WH"}}`),
	}}, nil)
	if len(e.BadLists()) != 0 {
		t.Fatalf("bad lists: %v", e.BadLists())
	}
	// Removing the channel paging_channels names is refused whole, with the loader's message.
	_, _, err := CandidateList(e, "channels", nil)
	if err == nil || !strings.Contains(err.Error(), "maintenance.paging_channels") {
		t.Fatalf("err = %v, want the paging_channels message", err)
	}
	// A mqtt row of the same id fails the type check.
	_, _, err = CandidateList(e, "channels", rawRows(`{"id":"tg2","type":"mqtt"}`))
	if err == nil || !strings.Contains(err.Error(), "only telegram and webhook channels page") {
		t.Fatalf("err = %v", err)
	}
}

func mergeEnv(ms ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range ms {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func TestRowRefusesLiteralSecret(t *testing.T) {
	e := mustStart(t, "", nil, nil, nil)
	for name, row := range map[string]string{
		"token field":      `{"id":"a","type":"telegram","settings":{"chat_id":"1","token":"sk-live-123"}}`,
		"password field":   `{"id":"a","type":"webhook","settings":{"password":"hunter2"}}`,
		"nested list":      `{"id":"a","type":"webhook","settings":{"api_key":["sk-live-123"]}}`,
		"nested map":       `{"id":"a","type":"webhook","settings":{"secret":{"v":"sk-live-123"}}}`,
		"env holds value":  `{"id":"a","type":"telegram","settings":{"token_env":"sk-live-123"}}`,
		"env bare name":    `{"id":"a","type":"telegram","settings":{"token_env":"TGTOK"}}`,
		"env not a string": `{"id":"a","type":"telegram","settings":{"token_env":123}}`,
		"env bad prefix":   `{"id":"a","type":"telegram","settings":{"token_env":"env:HOME"}}`,
		"file with path":   `{"id":"a","type":"telegram","settings":{"token_env":"file:../x"}}`,
		"secret bad name":  `{"id":"a","type":"telegram","settings":{"token_env":"secret:a b"}}`,
	} {
		_, _, err := CandidateList(e, "channels", rawRows(row))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if strings.Contains(err.Error(), "sk-live-123") || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: the error repeats the value: %v", name, err)
		}
	}
	for name, row := range map[string]string{
		"secret ref": `{"id":"a","type":"telegram","enabled":false,"settings":{"chat_id":"1","token_env":"secret:list:channels/a/settings.token_env"}}`,
		"env ref":    `{"id":"b","type":"telegram","enabled":false,"settings":{"chat_id":"1","token_env":"env:PANOPTICON_INT_TG"}}`,
		"file ref":   `{"id":"c","type":"telegram","enabled":false,"settings":{"chat_id":"1","token_env":"file:tg-token"}}`,
		"empty":      `{"id":"d","type":"mqtt","settings":{"token":""}}`,
	} {
		if _, _, err := CandidateList(e, "channels", rawRows(row)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A stored row that holds a literal secret (written by hand) is skipped and reported, never used.
	e = mustStart(t, "", nil, map[string][]store.ListRow{"channels": {
		lrowOf("a", `{"id":"a","type":"telegram","enabled":false,"settings":{"chat_id":"1","token":"sk-live-123"}}`)}}, nil)
	if len(e.Config.Channels) != 0 || len(e.BadLists()) != 1 {
		t.Errorf("channels = %v bad = %v", e.Config.Channels, e.BadLists())
	}
	if raw, _ := json.Marshal(e.Lists); strings.Contains(string(raw), "sk-live-123") {
		t.Errorf("the literal secret is echoed: %s", raw)
	}
	for _, it := range e.Lists["channels"] {
		if strings.Contains(it.Error, "sk-live-123") {
			t.Errorf("error repeats the value: %s", it.Error)
		}
	}
}

func openerOf(m map[string]string, bad map[string]error) Opener {
	return func(name string) (string, bool, error) {
		if err, ok := bad[name]; ok {
			return "", true, err
		}
		v, ok := m[name]
		return v, ok, nil
	}
}

func TestRowSecretFromTable(t *testing.T) {
	row := lrowOf("tg2", `{"id":"tg2","type":"telegram","settings":{"chat_id":"2","token_env":"secret:list:channels/tg2/settings.token_env"}}`)
	e := mustStart(t, "", nil, map[string][]store.ListRow{"channels": {row}}, openerOf(map[string]string{"list:channels/tg2/settings.token_env": "tok2"}, nil))
	if len(e.Config.Channels) != 1 || e.Config.Channels[0].Secrets["token"] != "tok2" {
		t.Fatalf("channels = %+v", e.Config.Channels)
	}
	if raw, _ := json.Marshal(e.Lists); strings.Contains(string(raw), "tok2") {
		t.Errorf("secret echoed: %s", raw)
	}
	if got := e.Config.Channels[0].Settings["token_env"]; strings.Contains(strings.ToLower(toStr(got)), "tok2") {
		t.Errorf("secret in settings: %v", got)
	}
}

func toStr(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestRowSecretUnreadableIsSkippedAndReported(t *testing.T) {
	row := lrowOf("tg2", `{"id":"tg2","type":"telegram","settings":{"chat_id":"2","token_env":"secret:list:channels/tg2/settings.token_env"}}`)
	ok := lrowOf("mq", `{"id":"mq","type":"mqtt"}`)
	for name, open := range map[string]Opener{
		"wrong key": openerOf(nil, map[string]error{"list:channels/tg2/settings.token_env": sealing.ErrWrongKey}),
		"no key":    openerOf(nil, map[string]error{"list:channels/tg2/settings.token_env": sealing.ErrNoKey}),
		"damaged":   openerOf(nil, map[string]error{"list:channels/tg2/settings.token_env": sealing.ErrCorrupt}),
		"not set":   openerOf(nil, nil),
		"nil":       nil,
	} {
		e, err := startLists(t, "", nil, map[string][]store.ListRow{"channels": {row, ok}}, open)
		if err != nil {
			t.Fatalf("%s: start failed: %v", name, err)
		}
		if len(e.Config.Channels) != 1 || e.Config.Channels[0].ID != "mq" {
			t.Errorf("%s: channels = %+v", name, e.Config.Channels)
		}
		bad := e.BadLists()
		if !reflect.DeepEqual(bad, []string{"channels[tg2]"}) {
			t.Fatalf("%s: bad = %v", name, bad)
		}
		var msg string
		for _, it := range e.Lists["channels"] {
			if it.ID == "tg2" {
				msg = it.Error
			}
		}
		if !strings.Contains(msg, "secret:list:channels/tg2/settings.token_env") || strings.Contains(msg, "panopticon-stored-secret") {
			t.Errorf("%s: message = %q", name, msg)
		}
	}
	// A disabled row does not need its secret.
	off := lrowOf("tg3", `{"id":"tg3","type":"telegram","enabled":false,"settings":{"chat_id":"2","token_env":"secret:list:channels/tg3/settings.token_env"}}`)
	e := mustStart(t, "", nil, map[string][]store.ListRow{"channels": {off}}, openerOf(nil, nil))
	if len(e.Config.Channels) != 1 || len(e.BadLists()) != 0 {
		t.Errorf("disabled row: %+v bad %v", e.Config.Channels, e.BadLists())
	}
}

func TestRowFileSecret(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "integrations"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "integrations", "tg-token"), []byte("filetok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	row := lrowOf("tg2", `{"id":"tg2","type":"telegram","settings":{"chat_id":"2","token_env":"file:tg-token"}}`)
	e := mustStart(t, "integrations: {secrets_dir: '"+filepath.ToSlash(dir)+"'}\n", nil, map[string][]store.ListRow{"channels": {row}}, nil)
	if len(e.Config.Channels) != 1 || e.Config.Channels[0].Secrets["token"] != "filetok" {
		t.Fatalf("channels = %+v bad %v", e.Config.Channels, e.BadLists())
	}
	// Without secrets_dir the row is skipped and reported.
	e = mustStart(t, "", nil, map[string][]store.ListRow{"channels": {row}}, nil)
	if len(e.Config.Channels) != 0 || len(e.BadLists()) != 1 {
		t.Errorf("channels = %+v bad %v", e.Config.Channels, e.BadLists())
	}
}

func TestBadStoredListRowIsSkipped(t *testing.T) {
	e := mustStart(t, fileChannel, tgEnv, map[string][]store.ListRow{
		"channels": {
			lrowOf("a", `{"id":"a","type":"fax"}`),
			lrowOf("b", `{bad`),
			lrowOf("c", `{"id":"other","type":"mqtt"}`),
			lrowOf("good", `{"id":"good","type":"mqtt"}`),
		},
		"probes.checks": {lrowOf("host1/web", `{"id":"web","node":"host1","type":"tcp","target":"192.0.2.10:22","interval":"1s"}`)},
	}, nil)
	var ids []string
	for _, c := range e.Config.Channels {
		ids = append(ids, c.ID)
	}
	if got := strings.Join(ids, ","); got != "tg,good" {
		t.Fatalf("channels = %s", got)
	}
	want := []string{"channels[a]", "channels[b]", "channels[c]", "probes.checks[host1/web]"}
	if got := e.BadLists(); !reflect.DeepEqual(got, want) {
		t.Fatalf("bad = %v, want %v", got, want)
	}
	if len(e.Config.Probes.Checks) != 0 {
		t.Errorf("checks = %+v", e.Config.Probes.Checks)
	}
}

func TestStoredScalarNamingDBChannelIsKept(t *testing.T) {
	rows := []store.StoredSetting{row("maintenance.paging_channels", `["tg2"]`)}
	f := loadFile(t, "")
	e, err := Resolve(f, envOf(nil), rows, nil, WithLists(map[string][]store.ListRow{"channels": {
		lrowOf("tg2", `{"id":"tg2","type":"telegram","settings":{"chat_id":"2","token_env":"env:PANOPTICON_INT_T"}}`)}}))
	// The channel needs its variable: without it the row is dropped and the scalar row too.
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Config.Maintenance.PagingChannels) != 0 {
		t.Errorf("paging = %v", e.Config.Maintenance.PagingChannels)
	}
	e, err = Resolve(f, envOf(map[string]string{"PANOPTICON_INT_T": "tok"}), rows, nil, WithLists(map[string][]store.ListRow{"channels": {
		lrowOf("tg2", `{"id":"tg2","type":"telegram","settings":{"chat_id":"2","token_env":"env:PANOPTICON_INT_T"}}`)}}))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.Config.Maintenance.PagingChannels, []string{"tg2"}) || len(e.BadRows()) != 0 || len(e.BadLists()) != 0 {
		t.Errorf("paging = %v bad %v %v", e.Config.Maintenance.PagingChannels, e.BadRows(), e.BadLists())
	}
}

func TestRowNeedingStoredScalarComesBack(t *testing.T) {
	// A vault channel needs vault.issues_dir, which is a stored scalar.
	rows := []store.StoredSetting{row("vault.issues_dir", `"/srv/notes"`)}
	f := loadFile(t, "")
	e, err := Resolve(f, envOf(nil), rows, nil, WithLists(map[string][]store.ListRow{"channels": {
		lrowOf("v", `{"id":"v","type":"vault"}`)}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Config.Channels) != 1 || len(e.BadLists()) != 0 {
		t.Errorf("channels = %+v bad %v", e.Config.Channels, e.BadLists())
	}
}

func TestProbesAndSendersFromRows(t *testing.T) {
	e := mustStart(t, "", map[string]string{"PANOPTICON_INT_SEND": "0123456789abcdef0123"}, map[string][]store.ListRow{
		"probes.checks": {lrowOf("host1/web", `{"id":"web","node":"host1","type":"http","target":"https://example.net/","interval":"30s"}`)},
		"probes.groups": {lrowOf("sw1", `{"node":"sw1","min_down":2}`)},
		"ingest.senders": {
			lrowOf("a", `{"name":"a","token_env":"env:PANOPTICON_INT_SEND"}`),
			lrowOf("b", `{"name":"b","token_env":"secret:list:ingest.senders/b/token_env"}`),
		},
	}, openerOf(map[string]string{"list:ingest.senders/b/token_env": "abcdefghijklmnopqrstuvwxyz"}, nil))
	if n := len(e.Config.Probes.Checks); n != 1 || e.Config.Probes.Checks[0].Interval.Duration.Seconds() != 30 || e.Config.Probes.Checks[0].ExpectStatus != 200 {
		t.Errorf("checks = %+v", e.Config.Probes.Checks)
	}
	if len(e.Config.Probes.Groups) != 1 || e.Config.Probes.Groups[0].MinDown != 2 {
		t.Errorf("groups = %+v", e.Config.Probes.Groups)
	}
	if len(e.Config.Ingest.Senders) != 2 || e.Config.Ingest.Senders[1].Token != "abcdefghijklmnopqrstuvwxyz" || e.Config.Ingest.Senders[0].Token != "0123456789abcdef0123" {
		t.Errorf("senders = %+v", e.Config.Ingest.Senders)
	}
	// A file sender with the name of a row hides the row.
	e = mustStart(t, "ingest: {senders: [{name: a, token_env: FT}]}\n", map[string]string{"FT": "0123456789abcdef0123"}, map[string][]store.ListRow{
		"ingest.senders": {lrowOf("a", `{"name":"a","token_env":"secret:list:ingest.senders/a/token_env"}`)}}, nil)
	if len(e.Config.Ingest.Senders) != 1 || len(e.BadLists()) != 0 {
		t.Errorf("senders = %+v bad %v", e.Config.Ingest.Senders, e.BadLists())
	}
	// Two checks on one node with one id cannot happen: the row id is node/id.
	_, _, err := CandidateList(e, "probes.checks", rawRows(
		`{"id":"web","node":"host1","type":"tcp","target":"192.0.2.1"}`, `{"id":"web","node":"host1","type":"tcp","target":"192.0.2.2"}`))
	if err == nil {
		t.Error("same node/id twice accepted")
	}
}

func TestCandidateListReturnsRowsToStore(t *testing.T) {
	cur := mustStart(t, "", nil, map[string][]store.ListRow{"channels": {lrowOf("a", `{"id":"a","type":"mqtt"}`)}}, nil)
	next, rows, err := CandidateList(cur, "channels", rawRows(`{"type":"mqtt","id":"a"}`, `{"id":"b","type":"mqtt","enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != "a" || rows[1].ID != "b" || rows[0].Position != 0 || rows[1].Position != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	if string(rows[0].Config) != `{"id":"a","type":"mqtt"}` {
		t.Errorf("the config is normalised: %s", rows[0].Config)
	}
	if len(next.Config.Channels) != 2 || len(cur.Config.Channels) != 1 {
		t.Errorf("channels: next %d, current %d", len(next.Config.Channels), len(cur.Config.Channels))
	}
	next = next.WithListActor("channels", "bob")
	for _, it := range next.Lists["channels"] {
		want := "bob"
		if it.ID == "a" {
			want = "alex"
		}
		if it.UpdatedBy != want {
			t.Errorf("%s updatedBy = %q, want %q", it.ID, it.UpdatedBy, want)
		}
	}
}

func TestRefreshReadmitsRowWhenSecretAppears(t *testing.T) {
	row := lrowOf("tg2", `{"id":"tg2","type":"telegram","settings":{"chat_id":"2","token_env":"secret:list:channels/tg2/settings.token_env"}}`)
	secrets := map[string]string{}
	e := mustStart(t, "", nil, map[string][]store.ListRow{"channels": {row}}, func(n string) (string, bool, error) {
		v, ok := secrets[n]
		return v, ok, nil
	})
	if len(e.Config.Channels) != 0 || len(e.BadLists()) != 1 {
		t.Fatalf("channels = %+v bad %v", e.Config.Channels, e.BadLists())
	}
	secrets["list:channels/tg2/settings.token_env"] = "tok2"
	next, err := Refresh(e, "list:channels/tg2/settings.token_env")
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Config.Channels) != 1 || len(next.BadLists()) != 0 {
		t.Errorf("channels = %+v bad %v", next.Config.Channels, next.BadLists())
	}
}

// The items of a base config (a config file not imported yet) run but are
// not listed: only saved items are.
func TestBaseRowsAreNotListed(t *testing.T) {
	e := mustStart(t, fileChannel, tgEnv, nil, nil)
	if items := e.Lists["channels"]; len(items) != 0 {
		t.Fatalf("items = %+v", items)
	}
	if len(e.Config.Channels) != 1 || e.Config.Channels[0].Secrets["token"] != "tok" {
		t.Errorf("channels = %+v", e.Config.Channels)
	}
}

func TestListKinds(t *testing.T) {
	if got := ListPaths(); !reflect.DeepEqual(got, []string{"channels", "probes.checks", "probes.groups", "ingest.senders", "ai.targets"}) {
		t.Errorf("paths = %v", got)
	}
	if got := ListsOfSection("probes"); !reflect.DeepEqual(got, []string{"probes.checks", "probes.groups"}) {
		t.Errorf("probes lists = %v", got)
	}
	if got := ListsOfSection("general"); !reflect.DeepEqual(got, []string{"ingest.senders"}) {
		t.Errorf("general lists = %v", got)
	}
	if got := ListsOfSection("data"); len(got) != 0 {
		t.Errorf("data lists = %v", got)
	}
	for _, p := range ListPaths() {
		k, ok := Lookup(p)
		if !ok || k.Type != "list" {
			t.Errorf("%s is not a registry list", p)
		}
	}
}

var _ = config.Config{}

// While a config file is still read (the base), a new item may not take the
// id of one of its items: the error names the item and says the file still
// declares it. An item saved before keeps being savable, and other ids are
// accepted.
func TestCandidateListRefusesIDTheFileDeclares(t *testing.T) {
	cur := mustStart(t, fileChannel, tgEnv, nil, nil)
	_, _, err := CandidateList(cur, "channels", rawRows(`{"id":"tg","type":"mqtt"}`))
	var declared ErrDeclaredByFile
	if !errors.As(err, &declared) || len(declared.Keys) != 1 || declared.Keys[0] != "channels[tg]" ||
		!strings.Contains(err.Error(), "config file still declares channels[tg]") {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := CandidateList(cur, "channels", rawRows(`{"id":"other","type":"mqtt"}`)); err != nil {
		t.Errorf("another id: %v", err)
	}
	saved := mustStart(t, fileChannel, tgEnv, map[string][]store.ListRow{"channels": {lrowOf("tg", `{"id":"tg","type":"mqtt"}`)}}, nil)
	if _, _, err := CandidateList(saved, "channels", rawRows(`{"id":"tg","type":"mqtt","enabled":false}`)); err != nil {
		t.Errorf("an item saved before: %v", err)
	}
	// Without a file the same id is free.
	plain, err := Resolve(config.Default(), envOf(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := CandidateList(plain, "probes.checks", rawRows(`{"id":"ssh","node":"host1","type":"tcp","target":"192.0.2.10:22"}`)); err != nil {
		t.Errorf("no file: %v", err)
	}
}

// The AI targets of the file's old triage block count as declared too.
func TestCandidateListRefusesLegacyTargetID(t *testing.T) {
	env := map[string]string{"LEGACY_KEY": "x", "PANOPTICON_INT_A": "a"}
	cur := mustStart(t, legacyTriage, env, nil, nil)
	row := `{"id":"claudeapi","type":"anthropic","enabled":false,"api":{"model":"m","key_env":"env:PANOPTICON_INT_A"}}`
	_, _, err := CandidateList(cur, "ai.targets", rawRows(row))
	var declared ErrDeclaredByFile
	if !errors.As(err, &declared) || declared.Keys[0] != "ai.targets[claudeapi]" {
		t.Fatalf("err = %v", err)
	}
}

// An older image reads a row written by a newer one: the field it does not
// know must leave that row out, not stop the start.
func TestStoredCheckRowWithUnknownFieldDoesNotStopStart(t *testing.T) {
	e := mustStart(t, "", nil, map[string][]store.ListRow{"probes.checks": {
		lrowOf("host1/ssh", `{"id":"ssh","node":"host1","type":"tcp","target":"192.0.2.10:22"}`),
		lrowOf("host1/new", `{"id":"new","node":"host1","type":"tcp","target":"192.0.2.10:443","future_field":true}`),
	}}, nil)
	if c := e.Config.Probes.Checks; len(c) != 1 || c[0].ID != "ssh" {
		t.Fatalf("checks = %+v", c)
	}
	if got, want := e.BadLists(), []string{"probes.checks[host1/new]"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bad = %v, want %v", got, want)
	}
	var msg string
	for _, it := range e.Lists["probes.checks"] {
		if it.ID == "host1/new" {
			msg = it.Error
		}
	}
	if !strings.Contains(msg, "future_field") {
		t.Errorf("error = %q, want it to name future_field", msg)
	}
}

// A row written from a check that does not use the newer fields must stay
// readable by an older image, which refuses keys it does not know.
func TestItemObjectLeavesUnusedCheckFieldsOut(t *testing.T) {
	keys := []string{"record", "resolver", "expect", "json_path", "json_expect", "expect_failure"}
	m, err := ItemObject(config.ProbeCheck{ID: "ssh", Node: "host1", Type: "tcp", Target: "192.0.2.10:22"})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			t.Errorf("plain tcp check has %s = %v", k, v)
		}
	}
	m, err = ItemObject(config.ProbeCheck{ID: "name", Node: "host1", Type: "dns", Target: "files.example.org",
		Record: "A", Expect: []string{"192.0.2.10"}})
	if err != nil {
		t.Fatal(err)
	}
	if m["record"] != "A" || !reflect.DeepEqual(m["expect"], []any{"192.0.2.10"}) {
		t.Errorf("dns check = %v", m)
	}
}
