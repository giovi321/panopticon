package settings

import (
	"fmt"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/config"
	"gopkg.in/yaml.v3"
)

// legacyTargetPrefixes are the keys of the old triage block that describe a
// target. The one-time import moves those targets into ai.targets, so these
// keys are not stored on their own (a stored copy would bring the old target
// back next to the moved one).
var legacyTargetPrefixes = []string{"triage.claudecode.", "triage.claudeapi.", "triage.webhook.", "triage.mqtt."}

// FileScalars returns the scalar settings a config file sets that a saved
// row can hold, by key path, as the values a page would save. src says which
// keys the file sets. Left out are lists, maps, secrets (variable names),
// bootstrap keys (listen, database: environment only), the old keys the
// start migrations move (mqtt.*, history.home_assistant.*,
// history.openobserve.*), the old triage targets and triage.order (moved into
// ai.targets and the triage task list), and auth.mode, which the caller
// decides (FileAuthMode).
func FileScalars(file config.Config, src config.Sources) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if k.Type == "list" || k.Type == "map" || k.Secret || k.Class == Bootstrap || k.Deprecated {
			continue
		}
		if k.Path == "auth.mode" || k.Path == "triage.order" || !src.InFile(k.Path) {
			continue
		}
		legacy := false
		for _, p := range legacyTargetPrefixes {
			legacy = legacy || strings.HasPrefix(k.Path, p)
		}
		if legacy {
			continue
		}
		v, ok := readValue(&file, k)
		if !ok {
			continue
		}
		out[k.Path] = display(v)
	}
	return out
}

// FileAuthMode is the sign-in method the import stores for a config file,
// and whether it stores one: the file's auth.mode; with none named, oidc when
// the file has an auth.oidc block, else local (the method such a file started
// in). auth.mode none is never stored: only the environment switches sign-in
// off.
func FileAuthMode(file config.Config, src config.Sources) (string, bool) {
	mode := ""
	if src.InFile("auth.mode") {
		mode = file.Auth.Mode
	}
	switch {
	case mode == "none":
		return "", false
	case mode != "":
		return mode, true
	case src.InFile("auth.oidc"):
		return "oidc", true
	}
	return "local", true
}

// FileListItems returns the items of the list settings a config file
// declares, by list path, each as the object a saved row holds: empty fields
// left out, a *_env field still naming its variable. ai.targets is left out:
// its targets are moved with their keys by the caller.
func FileListItems(file config.Config) (map[string][]map[string]any, error) {
	out := map[string][]map[string]any{}
	for _, lk := range listKinds {
		if lk.path == "ai.targets" {
			continue
		}
		for _, it := range lk.fileItems(file) {
			m, err := ItemObject(it)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", lk.path, err)
			}
			out[lk.path] = append(out[lk.path], m)
		}
	}
	return out, nil
}

// ItemObject turns a config item (a channel, a probe check, an AI target) into
// the object a saved row holds, empty fields left out.
func ItemObject(item any) (map[string]any, error) {
	b, err := yaml.Marshal(item)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	pruneEmpty(m)
	return m, nil
}

// PlanFileImport plans storing the scalar settings and the list items of a
// config file on top of cur: each list item is added, or replaces the saved
// item of the same id. Every value and item goes through the checks of a
// page save and the loader's checks together; keys the environment sets are
// stored too and stay hidden behind it. A *_env field of an item must
// already be a reference a saved row may hold (secret:NAME, env:NAME of the
// integrations' prefix, file:NAME) or a variable name of that prefix.
// freshKeys are the AI targets whose stored keys the caller is storing with
// the import. It changes nothing.
func PlanFileImport(cur Effective, scalars map[string]any, lists map[string][]map[string]any, freshKeys []string) (ImportPlan, error) {
	root := map[string]any{}
	set := func(path string, v any) {
		parts := strings.Split(path, ".")
		m := root
		for _, name := range parts[:len(parts)-1] {
			next, ok := m[name].(map[string]any)
			if !ok {
				next = map[string]any{}
				m[name] = next
			}
			m = next
		}
		m[parts[len(parts)-1]] = v
	}
	paths := make([]string, 0, len(scalars))
	for p := range scalars {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		set(p, scalars[p])
	}
	for _, p := range ListPaths() {
		if items := lists[p]; len(items) > 0 {
			seq := make([]any, 0, len(items))
			for _, it := range items {
				seq = append(seq, it)
			}
			set(p, seq)
		}
	}
	if len(root) == 0 {
		return ImportPlan{}, nil
	}
	doc, err := yaml.Marshal(root)
	if err != nil {
		return ImportPlan{}, err
	}
	return planImportWith(cur, doc, true, freshKeys)
}
