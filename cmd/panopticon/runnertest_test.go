package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/ai/aitest"
)

func TestRunnerTestFlags(t *testing.T) {
	var w bytes.Buffer
	if err := runnerTest([]string{"-host", "h", "-user", "u"}, &w); err == nil || !strings.Contains(err.Error(), "needs -host") {
		t.Errorf("missing key: %v", err)
	}
	err := runnerTest([]string{"-host", "h", "-user", "u", "-key", "k", "-deadline", "10m", "-timeout", "12m"}, &w)
	if err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("timeout under twice the deadline: %v", err)
	}
}

func runGateTest(t *testing.T, reply string, extra ...string) (string, error) {
	t.Helper()
	f := aitest.Start(t)
	f.Gate.Reply = func(_ string, stdin []byte) string {
		var p struct{ Kind string }
		_ = json.Unmarshal(stdin, &p)
		if p.Kind == ai.KindProbe {
			return `{"v":1,"status":"ok","result":"","runner":"fake/1","kinds":["panopticon.triage","panopticon.notify-gate","panopticon.probe"]}` + "\n"
		}
		return reply + "\n"
	}
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte(f.KeyPEM), 0o600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-host", f.Host, "-port", strconv.Itoa(f.Port), "-user", "triage", "-key", key, "-host-key", f.KnownHostsLine}, extra...)
	var w bytes.Buffer
	err := runnerTest(args, &w)
	return w.String(), err
}

func TestRunnerTestNotifyGate(t *testing.T) {
	good := `{"v":1,"status":"ok","result":"[{\"event\":101,\"decision\":\"hold\",\"reason\":\"disk fills slowly\"},{\"event\":102,\"decision\":\"notify\",\"reason\":\"host is down\"}]"}`
	out, err := runGateTest(t, good, "-kind", "notify-gate")
	if err != nil || !strings.Contains(out, "notify-gate replies conform") {
		t.Errorf("good reply: %v %q", err, out)
	}
	// The reply is read with gate.ParseReply: a hold needs a reason and every
	// event needs an answer.
	for name, reply := range map[string]string{
		"hold without reason": `{"v":1,"status":"ok","result":"[{\"event\":101,\"decision\":\"hold\"},{\"event\":102,\"decision\":\"notify\",\"reason\":\"x\"}]"}`,
		"event missing":       `{"v":1,"status":"ok","result":"[{\"event\":101,\"decision\":\"notify\",\"reason\":\"x\"}]"}`,
		"not an array":        `{"v":1,"status":"ok","result":"all fine"}`,
	} {
		out, err := runGateTest(t, reply, "-kind", "notify-gate")
		if err == nil || !strings.Contains(out, "not a valid gate reply") {
			t.Errorf("%s: %v %q", name, err, out)
		}
	}
	if _, err := runGateTest(t, good, "-kind", "smart-review"); err == nil || !strings.Contains(err.Error(), "-kind must be") {
		t.Errorf("unknown kind: %v", err)
	}
}
