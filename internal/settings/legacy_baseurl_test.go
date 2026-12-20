package settings

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/store"
)

// The legacy Claude API target sends the key to base_url, so a page save may
// not point it at another host: the key would follow.
func TestCandidateRefusesLegacyClaudeAPIBaseURLHostChange(t *testing.T) {
	cur, err := startFrom(t, "", map[string]string{"ANTHROPIC_API_KEY": "sk-test-key-0001"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	draft := map[string]json.RawMessage{
		"triage.claudeapi.enabled":          json.RawMessage(`true`),
		"triage.claudeapi.tokens_per_issue": json.RawMessage(`50000`),
		"triage.claudeapi.daily_cap_usd":    json.RawMessage(`5`),
		"triage.claudeapi.base_url":         json.RawMessage(`"https://proxy.example.net"`),
	}
	next, err := Candidate(cur, "ai-targets", draft)
	if err == nil {
		t.Fatalf("the base URL moved to another host and the key stays usable: %q", next.Config.Triage.ClaudeAPI.BaseURL)
	}
	if !strings.Contains(err.Error(), "triage.claudeapi.base_url") {
		t.Errorf("err = %v", err)
	}
}

func TestCandidateAllowsLegacyClaudeAPIBaseURLSameHost(t *testing.T) {
	cur, err := startFrom(t, "", nil, []store.StoredSetting{row("triage.claudeapi.base_url", `"https://proxy.example.net/v1"`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	draft := map[string]json.RawMessage{
		"triage.claudeapi.base_url":         json.RawMessage(`"https://proxy.example.net/v2"`),
		"triage.claudeapi.tokens_per_issue": json.RawMessage(`50000`),
		"triage.claudeapi.daily_cap_usd":    json.RawMessage(`5`),
	}
	if _, err := Candidate(cur, "ai-targets", draft); err != nil {
		t.Errorf("same host: %v", err)
	}
}

func legacyDraft(url string) map[string]json.RawMessage {
	return map[string]json.RawMessage{
		"triage.claudeapi.base_url":         json.RawMessage(url),
		"triage.claudeapi.tokens_per_issue": json.RawMessage(`50000`),
		"triage.claudeapi.daily_cap_usd":    json.RawMessage(`5`),
	}
}

// Every way to name a different origin is refused: a userinfo that hides the
// real host, another scheme, another port, another host, and a JSON null.
func TestCandidateRefusesLegacyClaudeAPIOriginVariants(t *testing.T) {
	cur, err := startFrom(t, "", map[string]string{"ANTHROPIC_API_KEY": "sk-test-key-0001"},
		[]store.StoredSetting{row("triage.claudeapi.base_url", `"https://proxy.example.net"`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, url := range map[string]string{
		"userinfo":   `"https://proxy.example.net@other.example.org"`,
		"scheme":     `"http://proxy.example.net"`,
		"port":       `"https://proxy.example.net:8443"`,
		"other host": `"https://other.example.org"`,
	} {
		if _, err := Candidate(cur, "ai-targets", legacyDraft(url)); err == nil || !strings.Contains(err.Error(), "triage.claudeapi.base_url") {
			t.Errorf("%s: err = %v, want a refusal naming the key", name, err)
		}
	}
	// A null is not a host change: the normal "a value is required" error applies.
	if _, err := Candidate(cur, "ai-targets", legacyDraft(`null`)); err == nil || strings.Contains(err.Error(), "the host cannot change") {
		t.Errorf("null: err = %v", err)
	}
}

// A file's legacy Claude API base URL is never imported as a stored row, so
// the import cannot move the key's host.
func TestFileImportSkipsLegacyClaudeAPIBaseURL(t *testing.T) {
	f, src := loadWithSources(t, "triage: {claudeapi: {base_url: 'https://other.example.org'}}\n")
	if _, ok := FileScalars(f, src)["triage.claudeapi.base_url"]; ok {
		t.Error("the import would store triage.claudeapi.base_url")
	}
}
