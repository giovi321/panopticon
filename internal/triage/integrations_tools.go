package triage

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

// IntegrationSource is what the integration tools read: the manager's
// views of the instances and their objects. Nothing here changes anything.
type IntegrationSource interface {
	List() []integrations.View
	Get(id string) (integrations.View, error)
	Bindings(id string) ([]integrations.Binding, error)
}

const (
	maxErrText   = 300
	maxErrorsOut = 20
)

// objectCounts counts an instance's bindings. Active are bound to a node,
// Inbox are proposed and wait for a decision, Gone were not reported by the
// last polls, Dismissed are ignored for good.
type objectCounts struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Inbox     int `json:"inbox"`
	Gone      int `json:"gone"`
	Dismissed int `json:"dismissed"`
}

func countObjects(bs []integrations.Binding) objectCounts {
	c := objectCounts{Total: len(bs)}
	for _, b := range bs {
		switch b.State {
		case integrations.BindActive:
			c.Active++
		case integrations.BindProposed:
			c.Inbox++
		case integrations.BindGone:
			c.Gone++
		case integrations.BindIgnored:
			c.Dismissed++
		}
	}
	return c
}

func managedLabel(by string) string {
	if by == integrations.ManagedFile {
		return "config file"
	}
	return by
}

func tstr(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

func lastPoll(h integrations.Health) time.Time {
	if h.LastErrorAt.After(h.LastOKAt) {
		return h.LastErrorAt
	}
	return h.LastOKAt
}

type integrationRow struct {
	ID           string       `json:"id"`
	Type         string       `json:"type"`
	TypeName     string       `json:"typeName"`
	Name         string       `json:"name"`
	Enabled      bool         `json:"enabled"`
	ManagedBy    string       `json:"managedBy"`
	Status       string       `json:"status"`
	Message      string       `json:"message,omitempty"`
	LastPoll     string       `json:"lastPoll,omitempty"`
	LastError    string       `json:"lastError,omitempty"`
	KeyPrefix    string       `json:"keyPrefix"`
	ObjectsNote  string       `json:"objectsNote"`
	Objects      objectCounts `json:"objects"`
	ItemsWritten int          `json:"itemsWritten"`
}

const objectsNote = "objects are the integration's known external objects (bindings); active ones are bound to a map node"

func (tb *Toolbox) integrationRow(v integrations.View, bs []integrations.Binding) integrationRow {
	return integrationRow{
		ID: v.ID, Type: v.Type, TypeName: v.TypeName, Name: v.Name, Enabled: v.Enabled,
		ManagedBy: managedLabel(v.ManagedBy), Status: v.Health.Status,
		Message:   clip(StripSecrets(v.Health.Detail), maxErrText),
		LastPoll:  tstr(lastPoll(v.Health)),
		LastError: clip(StripSecrets(v.Health.LastError), maxErrText),
		KeyPrefix: v.KeyPrefix, ObjectsNote: objectsNote, Objects: countObjects(bs), ItemsWritten: v.Health.Items,
	}
}

func (tb *Toolbox) listIntegrations(_ context.Context, in json.RawMessage) (string, error) {
	if err := decode(in, &struct{}{}); err != nil {
		return "", err
	}
	if tb.Src.Integrations == nil {
		return "", fmt.Errorf("integrations are not available on this server")
	}
	rows := []integrationRow{}
	for _, v := range tb.Src.Integrations.List() {
		bs, _ := tb.Src.Integrations.Bindings(v.ID)
		rows = append(rows, tb.integrationRow(v, bs))
	}
	return asJSON(rows)
}

type errorOut struct {
	At    string `json:"at"`
	Error string `json:"error"`
}

type healthOut struct {
	Status      string `json:"status"`
	Detail      string `json:"detail,omitempty"`
	LastOKAt    string `json:"lastOkAt,omitempty"`
	LastError   string `json:"lastError,omitempty"`
	LastErrorAt string `json:"lastErrorAt,omitempty"`
	LastRunMs   int64  `json:"lastRunMs"`
	// Nodes is the number of objects bound to nodes, Proposed those in the
	// inbox, Items the items the instance writes.
	Nodes    int `json:"nodes"`
	Proposed int `json:"proposed"`
	Items    int `json:"items"`
}

type integrationDetail struct {
	integrationRow
	Health       healthOut      `json:"health"`
	RecentErrors []errorOut     `json:"recentErrors"`
	Config       map[string]any `json:"config"`
	SecretFields []string       `json:"secretFields"`
	Reselect     []string       `json:"reselect,omitempty"`
	CreatedAt    string         `json:"createdAt,omitempty"`
	UpdatedAt    string         `json:"updatedAt,omitempty"`
}

// secretKeys names the config fields that hold secrets: the type's secret
// fields, plus any key whose name looks like one.
func secretKeys(v integrations.View) map[string]bool {
	out := map[string]bool{}
	if t, ok := integrations.Lookup(v.Type); ok {
		for _, k := range integrations.SecretFields(integrations.FullSchema(t)) {
			out[k] = true
		}
	}
	for k := range v.Config {
		if secretName.MatchString(k) {
			out[k] = true
		}
	}
	return out
}

// safeConfig is the instance's config with each secret field reduced to
// its reference (env:NAME or file:NAME); a value that is not a valid
// reference is withheld. Other values pass through the secret filter.
func safeConfig(v integrations.View) (map[string]any, []string) {
	keys := secretKeys(v)
	out := map[string]any{}
	var names []string
	for k, val := range v.Config {
		if keys[k] {
			names = append(names, k)
			s, _ := val.(string)
			if s == "" {
				out[k] = ""
			} else if ref, err := integrations.ParseSecretRef(s); err == nil {
				out[k] = ref.String()
			} else {
				out[k] = WithheldValue
			}
			continue
		}
		if s, ok := val.(string); ok {
			out[k] = StripSecrets(s)
			continue
		}
		b, err := json.Marshal(val)
		if err != nil {
			out[k] = WithheldValue
			continue
		}
		var clean any
		if json.Unmarshal([]byte(StripJSONSecrets(b)), &clean) == nil {
			out[k] = clean
		} else {
			out[k] = WithheldValue
		}
	}
	sort.Strings(names)
	if names == nil {
		names = []string{}
	}
	return out, names
}

func (tb *Toolbox) getIntegration(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if tb.Src.Integrations == nil {
		return "", fmt.Errorf("integrations are not available on this server")
	}
	v, err := tb.Src.Integrations.Get(a.ID)
	if err != nil {
		return "", fmt.Errorf("integration %q does not exist; list_integrations lists them", a.ID)
	}
	bs, _ := tb.Src.Integrations.Bindings(v.ID)
	h := v.Health
	d := integrationDetail{
		integrationRow: tb.integrationRow(v, bs),
		Health: healthOut{Status: h.Status, Detail: clip(StripSecrets(h.Detail), maxErrText), LastOKAt: tstr(h.LastOKAt),
			LastError: clip(StripSecrets(h.LastError), maxErrText), LastErrorAt: tstr(h.LastErrorAt), LastRunMs: h.LastRunMs,
			Nodes: h.Nodes, Proposed: h.Proposed, Items: h.Items},
		RecentErrors: []errorOut{},
		Reselect:     v.Reselect,
		CreatedAt:    tstr(v.CreatedAt), UpdatedAt: tstr(v.UpdatedAt),
	}
	for i, e := range h.Errors {
		if i >= maxErrorsOut {
			break
		}
		d.RecentErrors = append(d.RecentErrors, errorOut{At: tstr(e.At), Error: clip(StripSecrets(e.Error), maxErrText)})
	}
	d.Config, d.SecretFields = safeConfig(v)
	return asJSON(d)
}
