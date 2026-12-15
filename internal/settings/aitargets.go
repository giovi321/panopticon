package settings

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

// mergeLegacyTargets puts the targets of the old triage block next to the
// base config's ai.targets and checks every base-side target.
//
// cfg.AI.Targets holds the base's nBase targets (a config file that could not
// be imported yet; none otherwise) followed by the saved ones the loader
// merged. A target made from the old block keeps its old id (claudecode,
// claudeapi, webhook, mqtt), so a saved target with the same id is hidden; a
// base target under ai.targets with the same id wins over the old block. A
// base-side target that fails ai.Validate is left out, so the start goes on
// without it. Base-side targets are not shown in the list: only saved items
// are.
func mergeLegacyTargets(cfg *config.Config, nBase int, view map[string][]ListItem) {
	const path = "ai.targets"
	if nBase > len(cfg.AI.Targets) {
		nBase = len(cfg.AI.Targets)
	}
	baseRows, dbRows := slices.Clone(cfg.AI.Targets[:nBase]), cfg.AI.Targets[nBase:]

	declared := map[string]bool{}
	for _, t := range baseRows {
		declared[t.ID] = true
	}
	legacy, _ := ai.FromLegacy(cfg.Triage)
	legacyIDs := map[string]bool{}
	for _, l := range legacy {
		if declared[l.ID] {
			continue
		}
		t := l.ToFile()
		legacyIDs[t.ID] = true
		baseRows = append(baseRows, t)
	}

	for i := range baseRows {
		baseRows[i].ManagedBy = ai.ManagedBase
	}
	dbRows = slices.Clone(dbRows)
	for i := range dbRows {
		dbRows[i].ManagedBy = "ui"
	}
	var keep []config.AITarget
	for _, t := range baseRows {
		if err := ai.Validate(ai.FromFile(t, ai.ManagedBase)); err == nil {
			keep = append(keep, t)
		}
	}
	keep = append(keep, dbRows...)
	items := view[path]
	if len(items) == 0 {
		cfg.AI.Targets = keep
		return
	}
	shown := slices.Clone(items)
	for i := range shown {
		if legacyIDs[shown[i].ID] {
			shown[i].Hidden = true
		}
	}
	// A saved target the old block hides is not used.
	var used []config.AITarget
	for _, t := range keep {
		if t.ManagedBy == "ui" && legacyIDs[t.ID] {
			continue
		}
		used = append(used, t)
	}
	cfg.AI.Targets = used
	view[path] = shown
}

// ReadableRef turns the name the loader holds for the secret reference of a
// saved item back into the reference (secret:NAME or file:NAME). A name that
// is a plain variable name is returned as it is.
func ReadableRef(name string) string {
	switch {
	case strings.HasPrefix(name, rowSecretPrefix):
		return "secret:" + strings.TrimPrefix(name, rowSecretPrefix)
	case strings.HasPrefix(name, rowFilePrefix):
		return "file:" + strings.TrimPrefix(name, rowFilePrefix)
	}
	return name
}

// storedKeyOf reads the stored API key a target row refers to (either name a
// target's key is kept under) and the origin its requests go to.
func storedKeyOf(id string, raw json.RawMessage) (ref, origin string) {
	m, err := decodeJSONObject(raw)
	if err != nil {
		return "", ""
	}
	api, _ := m["api"].(map[string]any)
	key, _ := api["key_env"].(string)
	if key != "secret:"+ai.SecretName(id, ai.APIKeySecret) && key != "secret:"+RowSecretName("ai.targets", id, "api.key_env") {
		return "", ""
	}
	typ, _ := m["type"].(string)
	endpoint, _ := api["endpoint"].(string)
	return key, ai.EndpointOrigin(typ, endpoint)
}

// checkStoredKey refuses a target row that names a stored key it must not
// have: a key follows the target's endpoint, so the row of a changed host
// must not keep the reference, and a row that did not hold the key cannot
// take one over (a leftover of a removed target of the same id). freshKeys
// are the ids whose key the caller has just stored.
func checkStoredKey(id string, norm json.RawMessage, old map[string]store.ListRow, freshKeys []string) error {
	ref, origin := storedKeyOf(id, norm)
	if ref == "" || slices.Contains(freshKeys, id) {
		return nil
	}
	label := listLabel("ai.targets", id)
	prev, had := old[id]
	if !had {
		return fmt.Errorf("%s: the stored key belongs to no saved target of this id: set the key again", label)
	}
	prevRef, prevOrigin := storedKeyOf(id, prev.Config)
	switch {
	case prevRef != ref:
		return fmt.Errorf("%s: the target did not hold this stored key: set the key again", label)
	case prevOrigin != origin:
		return fmt.Errorf("%s: the endpoint host changed: set the key again", label)
	}
	return nil
}
