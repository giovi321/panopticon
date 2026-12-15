package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/ai/aitest"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/store"
)

const rowKeyName = "list:ai.targets/cloud1/api.key_env"

// putSecret stores a sealed secret straight in the store, as an earlier
// version or a failed delete would have left it.
func (r *aiRig) putSecret(name, value string) {
	r.t.Helper()
	sealer, err := sealing.FromEnv(func(k string) string { return r.env[k] })
	if err != nil {
		r.t.Fatal(err)
	}
	sealed, err := sealer.Seal(name, []byte(value))
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.db.PutSecret(name, sealed, "test", "ui"); err != nil {
		r.t.Fatal(err)
	}
}

func cloudRow(endpoint, keyRef, extra string) string {
	key := ""
	if keyRef != "" {
		key = `,"key_env":"` + keyRef + `"`
	}
	return fmt.Sprintf(`{"id":"cloud1","type":"anthropic","api":{"endpoint":%q,"model":"model-a"%s%s}}`, endpoint, key, extra)
}

func (r *aiRig) cloudWithKey() {
	r.t.Helper()
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","apiKey":"`+apiSecret+`","api":{"endpoint":"https://api.example.net/v1","model":"model-a"}}`)
}

func TestGenericListSaveCannotMoveStoredKey(t *testing.T) {
	r := newAIRig(t, "")
	r.cloudWithKey()
	w := r.do("PUT", "/api/config/ai-targets", `{"rows":[`+cloudRow("https://evil.example.net/v1", "secret:ai.cloud1.api_key", "")+`]}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "host changed") {
		t.Fatalf("PUT = %d %s", w.Code, w.Body)
	}
	if _, ok := r.secret("ai.cloud1.api_key"); !ok {
		t.Error("the stored key was removed by a refused save")
	}
	if cfg := string(r.targets()["cloud1"].Config); !strings.Contains(cfg, "api.example.net") {
		t.Errorf("target = %s", cfg)
	}
	// without the reference the save goes through and the key is not used
	r.ok("PUT", "/api/config/ai-targets", `{"rows":[`+cloudRow("https://evil.example.net/v1", "", "")+`]}`)
	// a path change on the same host keeps the reference
	r.ok("PUT", "/api/config/ai-targets", `{"rows":[`+cloudRow("https://evil.example.net/v2", "", "")+`]}`)
}

func TestGenericListSaveKeepsKeyOnSameHost(t *testing.T) {
	r := newAIRig(t, "")
	r.cloudWithKey()
	r.ok("PUT", "/api/config/ai-targets", `{"rows":[`+cloudRow("https://api.example.net/v2", "secret:ai.cloud1.api_key", "")+`]}`)
	if !r.targets()["cloud1"].APIKeySet {
		t.Error("key lost on a path change")
	}
	// the same host over plain http is another destination
	w := r.do("PUT", "/api/config/ai-targets", `{"rows":[`+cloudRow("http://api.example.net/v2", "secret:ai.cloud1.api_key", "")+`]}`)
	if w.Code != 400 {
		t.Errorf("https -> http = %d %s", w.Code, w.Body)
	}
}

func TestImportCannotMoveStoredKey(t *testing.T) {
	r := newAIRig(t, "")
	r.cloudWithKey()
	in := "ai:\n  targets:\n    - id: cloud1\n      type: anthropic\n      api:\n        endpoint: https://evil.example.net/v1\n        model: model-a\n        key_env: secret:ai.cloud1.api_key\n"
	w := r.do("POST", "/api/config/import", in)
	if w.Code == 200 && !strings.Contains(w.Body.String(), "skipped") {
		t.Logf("import answered %d %s", w.Code, w.Body)
	}
	if cfg := string(r.targets()["cloud1"].Config); strings.Contains(cfg, "evil.example.net") {
		t.Errorf("the import moved the key to another host: %s", cfg)
	}
	if _, ok := r.secret("ai.cloud1.api_key"); !ok {
		t.Error("key removed")
	}
}

func TestEndpointChangeClearsPlanOneKeyName(t *testing.T) {
	// a row saved by an earlier version, with the key under the old name
	r := newAIRigRows(t, "", map[string][]store.ListRow{"ai.targets": {{ID: "cloud1", ManagedBy: "ui", Config: json.RawMessage(cloudRow("https://api.example.net/v1", "secret:"+rowKeyName, ""))}}})
	r.putSecret(rowKeyName, apiSecret)
	if !strings.Contains(string(r.targets()["cloud1"].Config), rowKeyName) {
		t.Fatalf("setup: %s", r.targets()["cloud1"].Config)
	}
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","api":{"endpoint":"https://other.example.net/v1","model":"model-a","key_env":"secret:`+rowKeyName+`"}}`)
	if _, ok := r.secret(rowKeyName); ok {
		t.Error("the key stored under the row name survived a host change")
	}
	if cfg := string(r.targets()["cloud1"].Config); strings.Contains(cfg, "key_env") {
		t.Errorf("reference stays: %s", cfg)
	}
}

func TestNewTargetDoesNotAdoptLeftoverKey(t *testing.T) {
	r := newAIRig(t, "")
	r.putSecret("ai.cloud1.api_key", apiSecret)
	r.putSecret(rowKeyName, apiSecret)
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","api":{"endpoint":"https://other.example.net/v1","model":"model-a","key_env":"secret:ai.cloud1.api_key"}}`)
	for _, n := range []string{"ai.cloud1.api_key", rowKeyName} {
		if _, ok := r.secret(n); ok {
			t.Errorf("new target adopted %s", n)
		}
	}
	if r.targets()["cloud1"].APIKeySet {
		t.Error("apiKeySet")
	}
	// the generic path refuses a new row that names a leftover key
	r.putSecret("ai.cloud2.api_key", apiSecret)
	row := strings.Replace(cloudRow("https://other.example.net/v1", "secret:ai.cloud2.api_key", ""), "cloud1", "cloud2", 1)
	w := r.do("PUT", "/api/config/ai-targets", `{"rows":[`+cloudRow("https://other.example.net/v1", "", "")+`,`+row+`]}`)
	if w.Code != 400 {
		t.Errorf("generic save of a new row with a leftover key = %d %s", w.Code, w.Body)
	}
}

func TestGenericListSaveAuditsReadWrite(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/cloud1", anthropicRow)
	r.ok("PUT", "/api/config/ai-targets", `{"rows":[`+cloudRow("https://api.example.net/v1", "", `,"tools":"read-write"`)+`]}`)
	audit := r.auditText()
	for _, want := range []string{"ai.targets[cloud1].tools|", "read -> read-write"} {
		if !strings.Contains(audit, want) {
			t.Errorf("audit lacks %q:\n%s", want, audit)
		}
	}
}

func TestSaveTargetWithBaseIDRefused(t *testing.T) {
	dir := t.TempDir()
	priv, _, _ := ai.GenerateKey("")
	keyFile := filepath.Join(dir, "id_triage")
	os.WriteFile(keyFile, []byte(priv), 0o600)
	_, hostPub, _ := ai.GenerateKey("")
	hostKey, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(hostPub))
	khFile := filepath.Join(dir, "known_hosts")
	os.WriteFile(khFile, []byte(knownhosts.Line([]string{"host1.example.net"}, hostKey)+"\n"), 0o600)
	yaml := fmt.Sprintf("ai:\n  targets:\n    - id: host1\n      type: ssh-agent\n      ssh:\n        host: host1.example.net\n        user: triage\n        command: /home/triage/bin/run.sh\n        key_env: %q\n        known_hosts_env: %q\n",
		"file:"+filepath.ToSlash(keyFile), "file:"+filepath.ToSlash(khFile))
	r := newAIRig(t, yaml)
	r.ok("PUT", "/api/ai/tasks/triage", `{"targets":["host1"]}`)
	// A target with the id of the base's (a config file that is still
	// read) is refused: the file's target would hide it.
	w := r.do("PUT", "/api/ai/targets/host1", sshRow("host1.example.net", 22, ""))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "config file still declares ai.targets[host1]") {
		t.Fatalf("PUT = %d %s", w.Code, w.Body)
	}
	if rows, _ := r.db.ListRows("ai.targets"); len(rows) != 0 {
		t.Errorf("rows stored: %+v", rows)
	}
	if lists, _ := r.db.TaskTargets(); len(lists["triage"]) != 1 || lists["triage"][0] != "host1" {
		t.Errorf("task list = %v", lists)
	}
}

func TestGenerateKeyRefusesCommandWithNewline(t *testing.T) {
	r := newAIRig(t, "")
	for _, cmd := range []string{"run.sh\nssh-ed25519 AAAAC3Nza", "run.sh\rx", "run.sh\x00x"} {
		row := fmt.Sprintf(`{"type":"ssh-agent","ssh":{"host":"host1.example.net","user":"triage","command":%s}}`, mustJSON(cmd))
		// The save may already refuse it; if it does not, generate-key must.
		if w := r.do("PUT", "/api/ai/targets/host1", row); w.Code/100 == 2 {
			if w := r.do("POST", "/api/ai/targets/host1/generate-key", `{}`); w.Code != 400 {
				t.Errorf("generate-key with %q = %d %s", cmd, w.Code, w.Body)
			}
		}
		if _, ok := r.secret("ai.host1.ssh_key"); ok {
			t.Errorf("a key was stored for %q", cmd)
		}
	}
}

func TestPinRefusesStaleFingerprint(t *testing.T) {
	fx := aitest.Start(t)
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/host1", sshRow(fx.Host, fx.Port, ""))
	r.ok("POST", "/api/ai/targets/host1/test", `{}`)
	if w := r.do("POST", "/api/ai/targets/host1/pin", `{"fingerprint":"SHA256:stale"}`); w.Code != 409 {
		t.Errorf("pin with a stale fingerprint = %d %s", w.Code, w.Body)
	}
	if r.targets()["host1"].PinnedFingerprint != "" {
		t.Error("pinned")
	}
	if w := r.do("POST", "/api/ai/targets/host1/pin", `{}`); w.Code != 400 {
		t.Errorf("pin without a fingerprint = %d", w.Code)
	}
	r.ok("POST", "/api/ai/targets/host1/pin", `{"fingerprint":"`+ssh.FingerprintSHA256(fx.HostKey)+`"}`)
	if r.targets()["host1"].PinnedFingerprint == "" {
		t.Error("not pinned")
	}
}

func TestUnreadablePinnedKeyAnswersError(t *testing.T) {
	fx := aitest.Start(t)
	r := newAIRig(t, "")
	r.ok("PUT", "/api/config/secrets/ai.host1.ssh_key", mustJSON(map[string]string{"value": fx.KeyPEM}))
	r.ok("PUT", "/api/ai/targets/host1", sshRow(fx.Host, fx.Port, `,"key_env":"secret:ai.host1.ssh_key","pinned_host":"garbage"`))
	var res struct{ Status, Message string }
	json.Unmarshal([]byte(r.ok("POST", "/api/ai/targets/host1/test", `{}`)), &res)
	if res.Status != "error" || !strings.Contains(res.Message, "pinned host key cannot be read") {
		t.Errorf("test = %+v", res)
	}
	if len(fx.Gate.Commands()) != 0 {
		t.Error("a command ran")
	}
}

func TestEndpointAuditRedactsQuery(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/cloud1", anthropicRow)
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","api":{"endpoint":"https://api.example.net/v1?key=abcdef123456","model":"model-a"}}`)
	for _, line := range strings.Split(r.auditText(), "\n") {
		if strings.HasPrefix(line, "ai.targets[cloud1].endpoint|") && strings.Contains(line, "abcdef123456") {
			t.Errorf("endpoint note holds a query secret: %s", line)
		}
	}
}

func TestKeyRefChangeIsAudited(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/cloud1", anthropicRow)
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","api":{"endpoint":"https://api.example.net/v1","model":"model-a","key_env":"env:PANOPTICON_INT_X"}}`)
	if audit := r.auditText(); !strings.Contains(audit, "ai.targets[cloud1].key_env|") || !strings.Contains(audit, "env:PANOPTICON_INT_X") {
		t.Errorf("audit:\n%s", audit)
	}
}

func TestTargetsReportSpendToday(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","daily_cap_usd":5,"api":{"model":"model-a"}}`)
	r.ok("PUT", "/api/ai/targets/hook1", `{"type":"webhook","webhook":{"url":"https://hooks.example.net/in"}}`)
	day := "2026-12-11" // the rig's clock
	if err := r.db.AddSpend(day, "cloud1", "triage", 0.42, 10, 20); err != nil {
		t.Fatal(err)
	}
	var d struct {
		Targets []struct {
			ID    string   `json:"id"`
			Spend *float64 `json:"spendTodayUsd"`
		} `json:"targets"`
	}
	body := r.ok("GET", "/api/ai/targets", "")
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		t.Fatal(err)
	}
	got := map[string]*float64{}
	for _, t := range d.Targets {
		got[t.ID] = t.Spend
	}
	if got["cloud1"] == nil || *got["cloud1"] != 0.42 {
		t.Errorf("cloud1 spend = %v in %s", got["cloud1"], body)
	}
	if got["hook1"] != nil || !strings.Contains(body, `"spendTodayUsd":null`) {
		t.Errorf("an unmetered target must report null: %s", body)
	}
}

// A list save that drops a saved target deletes the keys the target held.
func TestGenericListSaveDeletesDroppedTargetKeys(t *testing.T) {
	r := newAIRig(t, "")
	r.cloudWithKey()
	if _, ok := r.secret("ai.cloud1.api_key"); !ok {
		t.Fatal("no key stored to start with")
	}
	r.ok("PUT", "/api/config/ai-targets", `{"rows":[]}`)
	if _, ok := r.secret("ai.cloud1.api_key"); ok {
		t.Error("the key of the dropped target stays")
	}
}

// A key that cannot be deleted with its target is logged and audited, not
// ignored.
func TestDeleteReportsKeyThatCannotBeDeleted(t *testing.T) {
	r := newAIRig(t, "")
	r.cloudWithKey()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	r.failDelete = true
	if w := r.do("DELETE", "/api/ai/targets/cloud1", ""); w.Code != 204 {
		t.Fatalf("DELETE = %d %s", w.Code, w.Body)
	}
	if !strings.Contains(buf.String(), "not deleted") || !strings.Contains(buf.String(), "ai.cloud1.api_key") {
		t.Errorf("log: %s", buf.String())
	}
	if !strings.Contains(r.auditText(), "could not be deleted") {
		t.Errorf("audit:\n%s", r.auditText())
	}
}

// The row-level audit of a list save holds no query or credentials of an
// endpoint.
func TestRowAuditRedactsEndpointQuery(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/config/ai-targets", `{"rows":[`+cloudRow("https://api.example.net/v1?token=abcdef123456", "", "")+`]}`)
	if audit := r.auditText(); strings.Contains(audit, "abcdef123456") {
		t.Errorf("audit holds the query:\n%s", audit)
	}
}

// A target with a cap and no spend reports 0, not null.
func TestSpendTodayZeroForCappedTarget(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","daily_cap_usd":5,"api":{"model":"model-a"}}`)
	body := r.ok("GET", "/api/ai/targets", "")
	if !strings.Contains(body, `"spendTodayUsd":0`) || strings.Contains(body, `"spendTodayUsd":null`) {
		t.Errorf("capped target with no spend: %s", body)
	}
}

const hookSecretName = "list:ai.targets/hook1/webhook.secret_env"

func hookRow() string {
	return `{"type":"webhook","enabled":true,"webhook":{"url":"https://hooks.example.net/in","secret_env":"secret:` + hookSecretName + `"}}`
}

// An enabled webhook is saved with the signing secret stored under the name
// the server requires, and the secret goes with the target.
func TestWebhookSecretSavedAndDeletedWithTarget(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/config/secrets/"+url.PathEscape(hookSecretName), `{"value":"s3cret-value-1"}`)
	r.ok("PUT", "/api/ai/targets/hook1", hookRow())
	if _, ok := r.secret(hookSecretName); !ok {
		t.Fatal("signing secret not stored")
	}
	if w := r.do("DELETE", "/api/ai/targets/hook1", ""); w.Code != 204 {
		t.Fatalf("DELETE = %d %s", w.Code, w.Body)
	}
	if _, ok := r.secret(hookSecretName); ok {
		t.Error("the signing secret stays after its target is removed")
	}
}

// A secret under another name is refused for the row.
func TestWebhookSecretWrongNameRefused(t *testing.T) {
	r := newAIRig(t, "")
	wrong := "list:ai.targets/hook1/secret_env"
	r.ok("PUT", "/api/config/secrets/"+url.PathEscape(wrong), `{"value":"s3cret-value-1"}`)
	body := strings.Replace(hookRow(), hookSecretName, wrong, 1)
	if w := r.do("PUT", "/api/ai/targets/hook1", body); w.Code != 400 {
		t.Fatalf("PUT with a wrongly named secret = %d %s", w.Code, w.Body)
	}
}

// A list save that drops a webhook target deletes its signing secret.
func TestGenericListSaveDeletesDroppedWebhookSecret(t *testing.T) {
	r := newAIRig(t, "")
	r.ok("PUT", "/api/config/secrets/"+url.PathEscape(hookSecretName), `{"value":"s3cret-value-1"}`)
	r.ok("PUT", "/api/ai/targets/hook1", hookRow())
	r.ok("PUT", "/api/config/ai-targets", `{"rows":[]}`)
	if _, ok := r.secret(hookSecretName); ok {
		t.Error("the signing secret of the dropped target stays")
	}
}
