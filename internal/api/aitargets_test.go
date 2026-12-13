package api_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/ai/aitest"
	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

const apiSecret = "sk-test-secret-value-123456"

type aiRig struct {
	t    *testing.T
	db   *store.Store
	live *settings.Live
	h    http.Handler
	env  map[string]string

	failDelete bool
}

// deleteFailStore fails DeleteSecret while the rig's failDelete is set.
type deleteFailStore struct {
	*store.Store
	rig *aiRig
}

func (f *deleteFailStore) DeleteSecret(name, actor, via string) error {
	if f.rig.failDelete {
		return errors.New("disk full")
	}
	return f.Store.DeleteSecret(name, actor, via)
}

func newAIRig(t *testing.T, yaml string) *aiRig { return newAIRigRows(t, yaml, nil) }

// newAIRigRows starts with rows already saved in the database.
func newAIRigRows(t *testing.T, yaml string, saved map[string][]store.ListRow) *aiRig {
	return newAIRigWith(t, yaml, saved, nil, nil)
}

// newAIRigWith also runs seed on the database before the settings resolve
// and mut on the server before its handler is built.
func newAIRigWith(t *testing.T, yaml string, saved map[string][]store.ListRow, seed func(*store.Store), mut func(*api.Server)) *aiRig {
	t.Helper()
	r := &aiRig{t: t, env: map[string]string{sealing.KeyEnv: secretKeyVal}}
	getenv := func(k string) string { return r.env[k] }
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\n"+yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	file, src, err := config.LoadWithSources(p, getenv)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.db = db
	for list, rows := range saved {
		if err := db.PutConfig(nil, []store.ListPut{{List: list, Rows: rows, Redact: settings.RedactRow}}, "test", "ui"); err != nil {
			t.Fatal(err)
		}
	}
	if seed != nil {
		seed(db)
	}
	rows, _ := db.SettingRows("")
	lists, err := settings.StoredLists(db)
	if err != nil {
		t.Fatal(err)
	}
	sealer, _ := sealing.FromEnv(getenv)
	open := settings.StoreOpener(sealer, db)
	eff, err := settings.Resolve(file, src, getenv, rows, open, settings.WithLists(lists))
	if err != nil {
		t.Fatal(err)
	}
	r.live = settings.NewLive(&eff)
	now := func() time.Time { return time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC) }
	srv := &api.Server{
		State: state.New(now, 5*time.Minute), Now: now, Config: r.live, ConfigStore: &deleteFailStore{Store: db, rig: r}, Getenv: getenv,
		Sealer:  func() (*sealing.Sealer, error) { return sealing.FromEnv(getenv) },
		AITasks: db,
		AIBuild: func(tc ai.TargetConfig) (ai.Target, error) {
			keys := ai.KeyResolver{Stored: func(name string) (ai.Secret, error) {
				v, found, err := open(name)
				if err != nil || !found {
					return nil, fmt.Errorf("secret %s not readable", name)
				}
				return ai.Text(v), nil
			}}
			key, err := keys.Resolve(settings.ReadableRef(tc.SSH.KeyRef))
			if err != nil {
				return nil, err
			}
			return ai.NewSSHAgent(tc, key, "")
		},
	}
	if mut != nil {
		mut(srv)
	}
	inner := srv.Handler()
	r.h = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx := auth.WithPrincipal(req.Context(), auth.Principal{Name: "alex", Role: "admin", Method: "env"})
		inner.ServeHTTP(w, req.WithContext(auth.WithUser(ctx, &auth.User{Name: "alex", Method: "basic"})))
	})
	return r
}

func (r *aiRig) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if method == "POST" {
		req.Header.Set("Origin", "http://example.com")
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func (r *aiRig) ok(method, path, body string) string {
	r.t.Helper()
	w := r.do(method, path, body)
	if w.Code/100 != 2 {
		r.t.Fatalf("%s %s = %d %s", method, path, w.Code, w.Body)
	}
	return w.Body.String()
}

type targetDoc struct {
	ID                string          `json:"id"`
	Source            string          `json:"source"`
	Hidden            bool            `json:"hidden"`
	Config            json.RawMessage `json:"config"`
	APIKeySet         bool            `json:"apiKeySet"`
	SSHKeySet         bool            `json:"sshKeySet"`
	PinnedFingerprint string          `json:"pinnedFingerprint"`
}

func (r *aiRig) targets() map[string]targetDoc {
	r.t.Helper()
	var d struct {
		Targets []targetDoc `json:"targets"`
	}
	if err := json.Unmarshal([]byte(r.ok("GET", "/api/ai/targets", "")), &d); err != nil {
		r.t.Fatal(err)
	}
	out := map[string]targetDoc{}
	for _, t := range d.Targets {
		out[t.ID] = t
	}
	return out
}

func (r *aiRig) secret(name string) (string, bool) {
	r.t.Helper()
	sealed, ok, err := r.db.Secret(name)
	if err != nil || !ok {
		return "", false
	}
	sealer, _ := sealing.FromEnv(func(k string) string { return r.env[k] })
	v, err := sealer.Open(name, sealed)
	if err != nil {
		r.t.Fatal(err)
	}
	return v.Reveal(), true
}

func (r *aiRig) auditText() string {
	rows, err := r.db.SettingsAudit(200, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	var b strings.Builder
	for _, a := range rows {
		fmt.Fprintf(&b, "%s|%s|%s\n", a.Key, deref(a.Old), deref(a.New))
	}
	return b.String()
}

const anthropicRow = `{"type":"anthropic","enabled":false,"api":{"endpoint":"https://api.example.net/v1","model":"model-a"}}`

func sshRow(host string, port int, extra string) string {
	return fmt.Sprintf(`{"type":"ssh-agent","enabled":false,"ssh":{"host":%q,"port":%d,"user":"triage","command":"/home/triage/bin/run.sh --panopticon"%s}}`, host, port, extra)
}

func TestGenerateKeyNeverReturnsPrivate(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/host1", sshRow("host1.example.net", 22, ""))
	body := r.ok("POST", "/api/ai/targets/host1/generate-key", `{}`)
	if strings.Contains(body, "PRIVATE") {
		t.Fatalf("response holds a private key: %s", body)
	}
	var out struct {
		PublicKey string `json:"publicKey"`
		Line      string `json:"authorizedKeysLine"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	want := `command="/home/triage/bin/run.sh --panopticon",restrict ssh-ed25519 `
	if !strings.HasPrefix(out.Line, want) || !strings.HasSuffix(out.Line, out.PublicKey) {
		t.Errorf("line = %q", out.Line)
	}
	priv, ok := r.secret("ai.host1.ssh_key")
	if !ok || !strings.Contains(priv, "PRIVATE KEY") {
		t.Fatalf("private key not stored as ai.host1.ssh_key")
	}
	if signer, err := ssh.ParsePrivateKey([]byte(priv)); err != nil || !strings.HasPrefix(out.PublicKey, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))) {
		t.Errorf("stored key does not match the public line (%v)", err)
	}
	tg := r.targets()["host1"]
	if !tg.SSHKeySet || !strings.Contains(string(tg.Config), `"key_env":"secret:ai.host1.ssh_key"`) {
		t.Errorf("target = %+v %s", tg, tg.Config)
	}
	for _, path := range []string{"/api/ai/targets", "/api/config", "/api/config/audit"} {
		if b := r.ok("GET", path, ""); strings.Contains(b, "PRIVATE") || strings.Contains(b, priv[40:80]) {
			t.Errorf("GET %s holds private key material", path)
		}
	}
	if !strings.Contains(r.auditText(), "ai.targets[host1].ssh_key|") {
		t.Errorf("no audit row for the key:\n%s", r.auditText())
	}
}

func TestGenerateKeyNeedsOwnPageAndCommand(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/host1", `{"type":"ssh-agent","ssh":{"host":"host1.example.net"}}`)
	if w := r.do("POST", "/api/ai/targets/host1/generate-key", `{}`); w.Code != 400 {
		t.Errorf("without a command = %d %s", w.Code, w.Body)
	}
	req := httptest.NewRequest("POST", "/api/ai/targets/host1/generate-key", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Errorf("without Origin = %d", w.Code)
	}
	if _, ok := r.secret("ai.host1.ssh_key"); ok {
		t.Error("a key was stored")
	}
}

func TestHostKeyChangedFails(t *testing.T) {
	fx := aitest.Start(t)
	fx.Gate.Reply = func(string, []byte) string {
		return `{"status":"ok","runner":"runner 1.0","kinds":["panopticon.probe","panopticon.triage"]}` + "\n"
	}
	r := newAIRig(t, "")
	r.ok("PUT", "/api/config/secrets/ai.host1.ssh_key", mustJSON(map[string]string{"value": fx.KeyPEM}))

	// Pinned to another host's key: the test fails.
	_, other, _ := ai.GenerateKey("")
	pin := fmt.Sprintf(`,"key_env":"secret:ai.host1.ssh_key","pinned_host":%q`, strings.Join(strings.Fields(other)[:2], " "))
	r.ok("PUT", "/api/ai/targets/host1", sshRow(fx.Host, fx.Port, pin))
	var res struct {
		Status, Message    string
		HostKeyFingerprint string
		Runner             string
		Kinds              []string
	}
	json.Unmarshal([]byte(r.ok("POST", "/api/ai/targets/host1/test", `{}`)), &res)
	if res.Status != "error" || !strings.Contains(res.Message, "Host key changed") {
		t.Fatalf("test = %+v", res)
	}
	if want := ssh.FingerprintSHA256(fx.HostKey); res.HostKeyFingerprint != want {
		t.Errorf("fingerprint %s, want %s", res.HostKeyFingerprint, want)
	}
	if len(fx.Gate.Commands()) != 0 {
		t.Error("a command ran against a host with another key")
	}

	// Pin what the host presented, then the probe runs.
	r.ok("POST", "/api/ai/targets/host1/pin", `{"fingerprint":"`+ssh.FingerprintSHA256(fx.HostKey)+`"}`)
	res = struct {
		Status, Message    string
		HostKeyFingerprint string
		Runner             string
		Kinds              []string
	}{}
	json.Unmarshal([]byte(r.ok("POST", "/api/ai/targets/host1/test", `{}`)), &res)
	if res.Status != "ok" || res.Runner != "runner 1.0" || len(res.Kinds) != 2 {
		t.Fatalf("test after pin = %+v", res)
	}
	if got := r.targets()["host1"].PinnedFingerprint; got != ssh.FingerprintSHA256(fx.HostKey) {
		t.Errorf("pinned = %s", got)
	}
	audit := r.auditText()
	if !strings.Contains(audit, "ai.targets[host1].pinned_host|") || !strings.Contains(audit, "re-pinned SHA256:") || !strings.Contains(audit, " -> "+ssh.FingerprintSHA256(fx.HostKey)) {
		t.Errorf("re-pin not audited:\n%s", audit)
	}
}

func TestUnpinnedHostAnswersFingerprint(t *testing.T) {
	fx := aitest.Start(t)
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/host1", sshRow(fx.Host, fx.Port, ""))
	if w := r.do("POST", "/api/ai/targets/host1/pin", `{"fingerprint":"`+ssh.FingerprintSHA256(fx.HostKey)+`"}`); w.Code != 409 {
		t.Errorf("pin before test = %d", w.Code)
	}
	var res struct{ Status, HostKeyFingerprint string }
	json.Unmarshal([]byte(r.ok("POST", "/api/ai/targets/host1/test", `{}`)), &res)
	if res.Status != "unpinned" || res.HostKeyFingerprint != ssh.FingerprintSHA256(fx.HostKey) {
		t.Errorf("test = %+v", res)
	}
	r.ok("POST", "/api/ai/targets/host1/pin", `{"fingerprint":"`+res.HostKeyFingerprint+`"}`)
	if r.targets()["host1"].PinnedFingerprint != res.HostKeyFingerprint {
		t.Error("not pinned")
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestEndpointChangeClearsKey(t *testing.T) {
	r := newAIRig(t, "")
	put := func(endpoint, extra string) string {
		return r.ok("PUT", "/api/ai/targets/cloud1", fmt.Sprintf(`{"type":"anthropic","api":{"endpoint":%q,"model":"model-a"%s}}`, endpoint, extra))
	}
	// the key arrives with the target
	put("https://api.example.net/v1", "")
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","apiKey":"`+apiSecret+`","api":{"endpoint":"https://api.example.net/v1","model":"model-a"}}`)
	if v, ok := r.secret("ai.cloud1.api_key"); !ok || v != apiSecret {
		t.Fatal("key not stored")
	}
	// path-only change keeps the key
	ref := `,"key_env":"secret:ai.cloud1.api_key"`
	var out struct {
		KeyCleared bool `json:"keyCleared"`
	}
	json.Unmarshal([]byte(put("https://api.example.net/v2", ref)), &out)
	if out.KeyCleared {
		t.Error("a path change cleared the key")
	}
	if _, ok := r.secret("ai.cloud1.api_key"); !ok || !r.targets()["cloud1"].APIKeySet {
		t.Fatal("key lost on a path-only change")
	}
	// host change clears it and the reference
	json.Unmarshal([]byte(put("https://other.example.net/v2", ref)), &out)
	if !out.KeyCleared {
		t.Error("keyCleared is false")
	}
	if _, ok := r.secret("ai.cloud1.api_key"); ok {
		t.Error("key survived a host change")
	}
	tg := r.targets()["cloud1"]
	if tg.APIKeySet || strings.Contains(string(tg.Config), "key_env") {
		t.Errorf("target = %s", tg.Config)
	}
	if !strings.Contains(r.auditText(), "ai.targets[cloud1].api_key|") {
		t.Errorf("clearing not audited:\n%s", r.auditText())
	}
}

func TestEndpointChangeFromProviderDefaultClearsKey(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","apiKey":"`+apiSecret+`","api":{"model":"model-a"}}`)
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","api":{"endpoint":"https://api.anthropic.com","model":"model-a","key_env":"secret:ai.cloud1.api_key"}}`)
	if _, ok := r.secret("ai.cloud1.api_key"); !ok {
		t.Error("the provider's own address written out cleared the key")
	}
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","api":{"endpoint":"https://proxy.example.net","model":"model-a","key_env":"secret:ai.cloud1.api_key"}}`)
	if _, ok := r.secret("ai.cloud1.api_key"); ok {
		t.Error("key sent to another host")
	}
}

func TestChangesAreAudited(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/cloud1", anthropicRow)
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","api":{"endpoint":"https://api.example.net/v1","model":"model-b","tools":"read-write"}}`)
	audit := r.auditText()
	for _, want := range []string{"ai.targets[cloud1].model|", "model-a -> model-b", "ai.targets[cloud1].tools|", "read -> read-write", "ai.targets[cloud1].endpoint|"} {
		if !strings.Contains(audit, want) {
			t.Errorf("audit lacks %q:\n%s", want, audit)
		}
	}
	n := strings.Count(audit, "ai.targets[cloud1].model|")
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","api":{"endpoint":"https://api.example.net/v1","model":"model-b","tools":"read-write"}}`)
	if strings.Count(r.auditText(), "ai.targets[cloud1].model|") != n {
		t.Error("an unchanged save was audited")
	}
}

func TestTargetsResponseHasNoSecret(t *testing.T) {
	r := newAIRig(t, "")
	put := r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","apiKey":"`+apiSecret+`","api":{"model":"model-a"}}`)
	if strings.Contains(put, apiSecret) {
		t.Error("PUT answers the key")
	}
	for _, path := range []string{"/api/ai/targets", "/api/config", "/api/config/audit", "/api/config/export"} {
		if strings.Contains(r.ok("GET", path, ""), apiSecret) {
			t.Errorf("GET %s holds the key", path)
		}
	}
	if !r.targets()["cloud1"].APIKeySet {
		t.Error("apiKeySet is false")
	}
	if exp := r.ok("GET", "/api/config/export?section=ai-targets", ""); !strings.Contains(exp, "# ai.targets[cloud1].api_key: set PANOPTICON_AI_CLOUD1_KEY") {
		t.Errorf("export lacks the key comment:\n%s", exp)
	}
	if strings.Contains(r.auditText(), apiSecret) {
		t.Error("audit holds the key")
	}
	if w := r.do("PUT", "/api/ai/targets/cloud2", `{"type":"anthropic","api":{"model":"m","api_key":"`+apiSecret+`"}}`); w.Code != 400 || strings.Contains(w.Body.String(), apiSecret) {
		t.Errorf("a key written into the row = %d %s", w.Code, w.Body)
	}
}

func TestMoveToDBReadsFiles(t *testing.T) {
	dir := t.TempDir()
	priv, pub, _ := ai.GenerateKey("")
	keyFile := filepath.Join(dir, "id_triage")
	os.WriteFile(keyFile, []byte(priv), 0o600)
	_, hostPub, _ := ai.GenerateKey("")
	hostKey, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(hostPub))
	khFile := filepath.Join(dir, "known_hosts")
	os.WriteFile(khFile, []byte(knownhosts.Line([]string{"host1.example.net"}, hostKey)+"\n"), 0o600)
	_ = pub

	yaml := fmt.Sprintf("ai:\n  targets:\n    - id: agent1\n      type: ssh-agent\n      ssh:\n        host: host1.example.net\n        user: triage\n        command: /home/triage/bin/run.sh\n        key_env: %q\n        known_hosts_env: %q\n",
		"file:"+filepath.ToSlash(keyFile), "file:"+filepath.ToSlash(khFile))
	r := newAIRig(t, yaml)
	if tg := r.targets()["agent1"]; tg.Source != "file" {
		t.Fatalf("agent1 = %+v", tg)
	}
	var out struct {
		ID          string `json:"id"`
		Fingerprint string `json:"fingerprint"`
		Delete      string `json:"deleteFromConfigFile"`
	}
	body := r.ok("POST", "/api/ai/targets/agent1/move-to-db", `{}`)
	if strings.Contains(body, "PRIVATE") {
		t.Fatalf("response holds the key: %s", body)
	}
	json.Unmarshal([]byte(body), &out)
	if got, _ := r.secret("ai.agent1.ssh_key"); got != strings.TrimRight(priv, "\r\n") {
		t.Errorf("stored key differs from the file")
	}
	if want := ssh.FingerprintSHA256(hostKey); out.Fingerprint != want {
		t.Errorf("fingerprint %s, want %s", out.Fingerprint, want)
	}
	for _, want := range []string{"ai:", "targets:", "id: agent1", "known_hosts_env", "key_env"} {
		if !strings.Contains(out.Delete, want) {
			t.Errorf("YAML lacks %q:\n%s", want, out.Delete)
		}
	}
	var db *targetDoc
	var d struct {
		Targets []targetDoc `json:"targets"`
	}
	json.Unmarshal([]byte(r.ok("GET", "/api/ai/targets", "")), &d)
	for i, tg := range d.Targets {
		if tg.ID == "agent1" && tg.Source == "db" {
			db = &d.Targets[i]
		}
	}
	if db == nil {
		t.Fatalf("no database row: %+v", d.Targets)
	}
	if !db.Hidden || !db.SSHKeySet || db.PinnedFingerprint != ssh.FingerprintSHA256(hostKey) {
		t.Errorf("db row = %+v %s", db, db.Config)
	}
	if !strings.Contains(string(db.Config), `"key_env":"secret:ai.agent1.ssh_key"`) || strings.Contains(string(db.Config), "known_hosts_env") {
		t.Errorf("db row config = %s", db.Config)
	}
	if rows, _ := r.db.ListRows("ai.targets"); len(rows) != 1 {
		t.Errorf("rows = %d", len(rows))
	}
}

func TestMoveToDBResolvesPinnedHostPath(t *testing.T) {
	dir := t.TempDir()
	priv, _, _ := ai.GenerateKey("")
	keyFile := filepath.Join(dir, "id_triage")
	os.WriteFile(keyFile, []byte(priv), 0o600)
	_, hostPub, _ := ai.GenerateKey("")
	hostKey, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(hostPub))
	khFile := filepath.Join(dir, "triage_known_hosts")
	os.WriteFile(khFile, []byte(knownhosts.Line([]string{"host1.example.net"}, hostKey)+"\n"), 0o600)

	yaml := fmt.Sprintf("ai:\n  targets:\n    - id: agent1\n      type: ssh-agent\n      ssh:\n        host: host1.example.net\n        user: triage\n        command: /home/triage/bin/run.sh\n        key_env: %q\n        pinned_host: %q\n",
		"file:"+filepath.ToSlash(keyFile), filepath.ToSlash(khFile))
	r := newAIRig(t, yaml)
	r.ok("POST", "/api/ai/targets/agent1/move-to-db", `{}`)
	rows, _ := r.db.ListRows("ai.targets")
	if len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
	cfg := string(rows[0].Config)
	if strings.Contains(cfg, khFile) || strings.Contains(cfg, filepath.ToSlash(khFile)) {
		t.Errorf("the stored target still names the path: %s", cfg)
	}
	var row struct {
		SSH struct {
			Pinned string `json:"pinned_host"`
		} `json:"ssh"`
	}
	json.Unmarshal(rows[0].Config, &row)
	if ai.PinnedIsPath(row.SSH.Pinned) || ai.CheckPinned(row.SSH.Pinned) != nil {
		t.Errorf("pinned_host is not a host key: %q", row.SSH.Pinned)
	}
	if !strings.Contains(row.SSH.Pinned, strings.Fields(hostPub)[1]) {
		t.Errorf("pinned_host lacks the host key: %q", row.SSH.Pinned)
	}
}

func TestSmartReviewTaskRejectsWebhook(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/hook1", `{"type":"webhook","webhook":{"url":"https://hooks.example.net/in"}}`)
	r.ok("PUT", "/api/ai/targets/cloud1", anthropicRow)
	w := r.do("PUT", "/api/ai/tasks/smart-review", `{"targets":["cloud1","hook1"]}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "webhook") {
		t.Fatalf("PUT smart-review with a webhook = %d %s", w.Code, w.Body)
	}
	if lists, _ := r.db.TaskTargets(); len(lists["smart-review"]) != 0 {
		t.Errorf("stored: %v", lists)
	}
	if w := r.do("PUT", "/api/ai/tasks/smart-review", `{"targets":["nope"]}`); w.Code != 400 {
		t.Errorf("unknown target = %d", w.Code)
	}
	if w := r.do("PUT", "/api/ai/tasks/other", `{"targets":[]}`); w.Code != 404 {
		t.Errorf("unknown task = %d", w.Code)
	}
	r.ok("PUT", "/api/ai/tasks/smart-review", `{"targets":["cloud1"]}`)
}

func TestTaskListSavedNotifiesFollowers(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/hook1", `{"type":"webhook","webhook":{"url":"https://hooks.example.net/in"}}`)
	r.ok("PUT", "/api/ai/targets/cloud1", anthropicRow)
	sub := r.live.Subscribe("ai-tasks")
	var d struct {
		Targets []string `json:"targets"`
		Saved   bool     `json:"saved"`
	}
	json.Unmarshal([]byte(r.ok("GET", "/api/ai/tasks/triage", "")), &d)
	if d.Saved || len(d.Targets) != 0 {
		t.Errorf("before = %+v", d)
	}
	r.ok("PUT", "/api/ai/tasks/triage", `{"targets":["hook1","cloud1"]}`)
	select {
	case <-sub:
	case <-time.After(time.Second):
		t.Fatal("followers of ai-tasks were not notified")
	}
	json.Unmarshal([]byte(r.ok("GET", "/api/ai/tasks/triage", "")), &d)
	if !d.Saved || strings.Join(d.Targets, ",") != "hook1,cloud1" {
		t.Errorf("after = %+v", d)
	}
	if rows, _ := r.db.SettingsAudit(50, 0); !strings.Contains(fmt.Sprint(rows), "ai.task_targets[triage]") {
		t.Errorf("list change not audited")
	}
}

func TestDeleteRemovesKeysAndListEntry(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","apiKey":"`+apiSecret+`","api":{"model":"m"}}`)
	r.ok("PUT", "/api/ai/tasks/triage", `{"targets":["cloud1"]}`)
	if w := r.do("DELETE", "/api/ai/targets/cloud1", ""); w.Code != 204 {
		t.Fatalf("DELETE = %d %s", w.Code, w.Body)
	}
	if _, ok := r.secret("ai.cloud1.api_key"); ok {
		t.Error("key stays")
	}
	if len(r.targets()) != 0 {
		t.Error("target stays")
	}
	if lists, _ := r.db.TaskTargets(); len(lists["triage"]) != 0 {
		t.Errorf("task list = %v", lists)
	}
	if w := r.do("DELETE", "/api/ai/targets/cloud1", ""); w.Code != 404 {
		t.Errorf("second DELETE = %d", w.Code)
	}
}

func TestFileTargetIsReadOnly(t *testing.T) {
	r := newAIRig(t, "ai:\n  targets:\n    - {id: agent1, type: mqtt, mqtt: {prefix: example/triage}}\n")
	if w := r.do("PUT", "/api/ai/targets/agent1", `{"type":"mqtt","mqtt":{"prefix":"x"}}`); w.Code != 409 {
		t.Errorf("PUT over a file target = %d %s", w.Code, w.Body)
	}
	if w := r.do("DELETE", "/api/ai/targets/agent1", ""); w.Code != 404 {
		t.Errorf("DELETE of a file target = %d", w.Code)
	}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
