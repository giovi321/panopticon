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

// mergeLegacyTargets puts the targets of the old triage block on the file's
// side of the ai.targets list and checks every file-side target.
//
// cfg.AI.Targets holds the file's nFile targets followed by the saved ones
// the loader merged. A target made from the old block keeps its old id
// (claudecode, claudeapi, webhook, mqtt) and counts as declared by the file,
// so a saved target with the same id is hidden; a target the file declares
// under ai.targets with the same id wins over the old block. A file-side
// target that fails ai.Validate is left out and its page item carries the
// error, so the start goes on without it.
func mergeLegacyTargets(cfg *config.Config, nFile int, view map[string][]ListItem) {
	const path = "ai.targets"
	if nFile > len(cfg.AI.Targets) {
		nFile = len(cfg.AI.Targets)
	}
	items := view[path]
	if nFile > len(items) {
		nFile = len(items)
	}
	fileRows, dbRows := slices.Clone(cfg.AI.Targets[:nFile]), cfg.AI.Targets[nFile:]
	fileItems, dbItems := slices.Clone(items[:nFile]), items[nFile:]

	declared := map[string]bool{}
	for _, t := range fileRows {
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
		fileRows = append(fileRows, t)
		fileItems = append(fileItems, ListItem{ID: t.ID, Source: "file", Config: fileItemJSON(t)})
	}

	for i := range fileRows {
		fileRows[i].ManagedBy = "file"
	}
	dbRows = slices.Clone(dbRows)
	for i := range dbRows {
		dbRows[i].ManagedBy = "ui"
	}
	var keep []config.AITarget
	var shown []ListItem
	for i, t := range fileRows {
		it := fileItems[i]
		if err := ai.Validate(ai.FromFile(t, "file")); err != nil {
			it.Error = err.Error()
		} else {
			keep = append(keep, t)
		}
		shown = append(shown, it)
	}
	// A saved item the loader hid behind a file item of the same id is in
	// the view but not in dbRows, so the two are matched by id.
	inRows := map[string]config.AITarget{}
	for _, t := range dbRows {
		inRows[t.ID] = t
	}
	for _, it := range dbItems {
		t, in := inRows[it.ID]
		if legacyIDs[it.ID] {
			it.Hidden = true
		} else if in {
			keep = append(keep, t)
		}
		shown = append(shown, it)
	}
	cfg.AI.Targets = keep
	if len(shown) > 0 {
		view[path] = shown
	}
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
