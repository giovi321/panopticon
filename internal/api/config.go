package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

// ConfigStore is the part of the store the config endpoints use.
type ConfigStore interface {
	SettingRows(prefix string) ([]store.StoredSetting, error)
	PutSettings(rows []store.SettingRow, actor, via string) error
	ListRows(list string) ([]store.ListRow, error)
	PutConfig(rows []store.SettingRow, lists []store.ListPut, actor, via string) error
	SettingsAudit(limit int, before int64) ([]store.AuditRow, error)
	AddSettingsAudit(key, actor, via, note string) error
	Secret(name string) (store.SealedSecret, bool, error)
	SecretsMeta() ([]store.SecretMeta, error)
	PutSecret(name string, sealed store.SealedSecret, actor, via string) error
	DeleteSecret(name, actor, via string) error
	RecordKeyBackup(actor, via, keyID string, at time.Time) error
	LastKeyBackup() (store.KeyBackup, bool, error)
}

const (
	// restartExitCode is the exit status of POST /api/config/restart: nonzero,
	// so both restart: unless-stopped and restart: on-failure start Panopticon
	// again.
	restartExitCode = 75
	// restartDelay lets the response reach the client before the process
	// stops.
	restartDelay = 250 * time.Millisecond
	// configVia is the change source recorded in the settings audit.
	configVia = "ui"
	// importVia is the change source of a YAML import.
	importVia = "import"
	// adoptVia is the change source of copying the config file's values
	// into the database: an import of the file (the audit table takes
	// ui, api, import and cli only).
	adoptVia = importVia

	noSecretsKey      = "Secrets cannot be stored: " + sealing.KeyEnv + " is not set. Set it in the environment, or name a variable here"
	badSecretsKey     = "Secrets cannot be stored: " + sealing.KeyEnv + " is too short. Use 32 bytes or more"
	secretsUnset      = "unset"
	secretsInvalidKey = "invalid"
)

var secretName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

// validSecretName accepts the names of the registry's secrets and the names
// of the secrets of list items (list:<list>/<id>/<field>, which carry the
// item's id and so may hold other characters). Names in the integration
// namespace (int.) are refused: those are written by the integrations only.
func validSecretName(name string) bool {
	if strings.HasPrefix(name, integrations.SealedNamespace) {
		return false
	}
	if settings.IsRowSecretName(name) {
		return settings.ValidSecretName(name)
	}
	return secretName.MatchString(name)
}

func (s *Server) configRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/config/schema", s.configSchema)
	mux.HandleFunc("GET /api/config/audit", s.configAudit)
	mux.HandleFunc("GET /api/config", s.configGet)
	mux.HandleFunc("GET /api/config/export", s.configExport)
	mux.HandleFunc("POST /api/config/import", s.configImport)
	mux.HandleFunc("POST /api/config/adopt", s.configAdopt)
	mux.HandleFunc("PUT /api/config/secrets/{name}", s.secretPut)
	mux.HandleFunc("DELETE /api/config/secrets/{name}", s.secretDelete)
	mux.HandleFunc("POST /api/config/restart", s.configRestart)
	mux.HandleFunc("/api/config/secrets-key/export", s.secretsKeyExport)
	mux.HandleFunc("PUT /api/config/{section}", s.configPut)
	mux.HandleFunc("DELETE /api/config/{key}", s.configDelete)
	s.authRoutes(mux)
}

func configError(w http.ResponseWriter, code int, msg string, keys []string) {
	configItemError(w, code, msg, keys, "", "")
}

// configItemError is configError for an error about one item of a list
// setting: item is its id and field the dotted path of the field, each left
// out of the body when empty.
func configItemError(w http.ResponseWriter, code int, msg string, keys []string, item, field string) {
	body := map[string]any{"error": msg}
	if keys != nil {
		body["keys"] = keys
	}
	if item != "" {
		body["item"] = item
	}
	if field != "" {
		body["field"] = field
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(body)
}

func (s *Server) configReady(w http.ResponseWriter) bool {
	if s.Config == nil || s.ConfigStore == nil {
		configError(w, http.StatusServiceUnavailable, "settings are off", nil)
		return false
	}
	return true
}

// tooLarge reports whether err comes from a body over its cap.
func tooLarge(err error) bool {
	var big *http.MaxBytesError
	return errors.As(err, &big)
}

// secretsReason says why secrets cannot be stored: "" when they can.
func secretsReason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, sealing.ErrNoKey):
		return secretsUnset
	}
	return secretsInvalidKey
}

func (s *Server) getenv(name string) string {
	if s.Getenv != nil {
		return s.Getenv(name)
	}
	return os.Getenv(name)
}

func (s *Server) sealer() (*sealing.Sealer, error) {
	if s.Sealer == nil {
		return nil, sealing.ErrNoKey
	}
	return s.Sealer()
}

var classNames = map[settings.Class]string{settings.Bootstrap: "bootstrap", settings.Restart: "restart", settings.Hot: "hot"}

type schemaKey struct {
	Path    string   `json:"path"`
	Section string   `json:"section"`
	Label   string   `json:"label"`
	Type    string   `json:"type"`
	Class   string   `json:"class"`
	Secret  bool     `json:"secret"`
	EnvName string   `json:"envName,omitempty"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Pattern string   `json:"pattern,omitempty"`
	Default any      `json:"default,omitempty"`
	Enum    []string `json:"enum,omitempty"`
}

// GET /api/config/schema answers the registry.
func (s *Server) configSchema(w http.ResponseWriter, r *http.Request) {
	reg := settings.Registry()
	keys := make([]schemaKey, 0, len(reg))
	for _, k := range reg {
		if !settings.Shown(k) {
			continue
		}
		keys = append(keys, schemaKey{Path: k.Path, Section: k.Section, Label: k.Label, Type: k.Type,
			Class: classNames[k.Class], Secret: k.Secret, EnvName: settings.EnvName(k), Min: k.Min, Max: k.Max,
			Pattern: k.Pattern, Default: k.Default, Enum: k.Enum})
	}
	writeJSON(w, map[string]any{"sections": settings.Sections, "keys": keys})
}

type configValue struct {
	Value          any    `json:"value"`
	Source         string `json:"source"`
	EnvName        string `json:"envName,omitempty"`
	FilePath       string `json:"filePath,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
	UpdatedBy      string `json:"updatedBy,omitempty"`
	RestartPending bool   `json:"restartPending"`
	Overridden     bool   `json:"overridden"`
}

type configSecret struct {
	Set            bool   `json:"set"`
	Source         string `json:"source"`
	EnvName        string `json:"envName,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
	UpdatedBy      string `json:"updatedBy,omitempty"`
	Unreadable     bool   `json:"unreadable"`
	RestartPending bool   `json:"restartPending"`
}

// GET /api/config answers the effective value and source of every setting,
// and whether each secret is set. A secret value is never part of it.
func (s *Server) configGet(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	eff := s.Config.Get()
	values := map[string]configValue{}
	secrets := map[string]configSecret{}
	metas, err := s.ConfigStore.SecretsMeta()
	if err != nil {
		configError(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	stored := map[string]store.SecretMeta{}
	for _, m := range metas {
		stored[m.Name] = m
	}
	sealer, keyErr := s.sealer()
	secretState := func(name, envName, fileVar string) configSecret {
		out := configSecret{Source: "default", EnvName: envName}
		switch {
		case fileVar != "" && s.getenv(fileVar) != "":
			// The variable the file names is the one read.
			out.Set, out.Source, out.EnvName = true, "env", fileVar
			return out
		case envName != "" && s.getenv(envName) != "":
			out.Set, out.Source = true, "env"
			return out
		}
		m, ok := stored[name]
		if !ok {
			return out
		}
		if k, reg := settings.Lookup(name); reg && k.Class == settings.Bootstrap {
			// Never read from the table, whatever it holds.
			return out
		}
		out.Source = "db"
		if !m.UpdatedAt.IsZero() {
			out.UpdatedAt = m.UpdatedAt.UTC().Format(time.RFC3339)
		}
		out.UpdatedBy = m.UpdatedBy
		// A secret that cannot be opened (another key, no key, damaged)
		// reads as unset and unreadable, never as an error.
		out.Unreadable = true
		if sealer != nil {
			if sealed, found, err := s.ConfigStore.Secret(name); err == nil && found {
				if _, err := sealer.Open(name, sealed); err == nil {
					out.Set, out.Unreadable = true, false
				}
			}
		}
		return out
	}
	for _, k := range settings.Registry() {
		v := eff.Values[k.Path]
		if k.Secret {
			fileVar := ""
			if v.Source == "file" {
				fileVar, _ = v.Value.(string)
			}
			st := secretState(k.Path, v.EnvName, fileVar)
			st.RestartPending = v.RestartPending
			secrets[k.Path] = st
			continue
		}
		values[k.Path] = configValue{Value: v.Value, Source: v.Source, EnvName: v.EnvName, FilePath: v.FilePath,
			UpdatedAt: v.UpdatedAt, UpdatedBy: v.UpdatedBy, RestartPending: v.RestartPending, Overridden: v.Overridden}
	}
	for name := range stored {
		if strings.HasPrefix(name, "int.") {
			// Integration secrets belong to their instance, not to Settings.
			continue
		}
		if _, ok := secrets[name]; !ok {
			secrets[name] = secretState(name, "", "")
		}
	}
	lists := eff.Lists
	if lists == nil {
		lists = map[string][]settings.ListItem{}
	}
	writeJSON(w, map[string]any{"values": values, "secrets": secrets, "lists": lists, "secretsAvailable": keyErr == nil, "secretsReason": secretsReason(keyErr),
		"secretsKey": s.secretsKeyState(sealer, keyErr)})
}

// PUT /api/config/{section} saves the keys of one page, all or none.
// ?dry_run=1 validates and writes nothing.
func (s *Server) configPut(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	section := r.PathValue("section")
	known := false
	for _, n := range settings.Sections {
		known = known || n == section
	}
	if !known {
		configError(w, http.StatusNotFound, "unknown section", nil)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if err != nil {
		if tooLarge(err) {
			configError(w, http.StatusRequestEntityTooLarge, "body larger than 256 KiB", nil)
		} else {
			configError(w, http.StatusBadRequest, "body could not be read", nil)
		}
		return
	}
	var draft map[string]json.RawMessage
	if err := json.Unmarshal(body, &draft); err != nil || draft == nil {
		configError(w, http.StatusBadRequest, "body must be a JSON object of setting values", nil)
		return
	}
	dry, ok := dryRun(w, r)
	if !ok {
		return
	}
	if _, isList := draft["rows"]; isList {
		s.configPutList(w, r, section, draft, dry)
		return
	}

	secret, sealed, hasSecret, ok := s.signInSecret(w, section, draft)
	if !ok {
		return
	}
	if v, ok := draft["auth.mode"]; ok && v != nil && s.authOff() {
		configError(w, http.StatusConflict, modeWhileOff, []string{"auth.mode"})
		return
	}
	s.Config.Lock()
	defer s.Config.Unlock()
	cur := s.Config.Get()
	var next settings.Effective
	if hasSecret {
		// Checked with the secret that comes with the values, not stored yet.
		next, err = settings.CandidateWithSecret(*cur, section, draft, oidcSecretKey, secret)
	} else {
		next, err = settings.Candidate(*cur, section, draft)
	}
	var blocked settings.ErrNotEditable
	switch {
	case errors.As(err, &blocked):
		configError(w, http.StatusConflict, err.Error(), blocked.Keys)
		return
	case err != nil:
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	// Seam for a section's own pre-save checks: cur is the running settings,
	// next the candidate, draft what the page sent, and nothing is written
	// yet. A check that refuses answers with configError and returns.
	// The gate judges the whole change: the provider values and the client
	// secret that comes with them, as one draft.
	gated := next.Config.Auth
	if hasSecret {
		if d, ok := s.secretDraft(&next, oidcSecretKey, secret); ok {
			gated = d
		}
	}
	plan, ok := s.gateSwitch(w, r, cur.Config.Auth, gated, dry)
	if !ok {
		return
	}
	names := make([]string, 0, len(draft))
	for name := range draft {
		names = append(names, name)
	}
	sort.Strings(names)
	var changed, pending []string
	for _, name := range names {
		if a, b := cur.Values[name], next.Values[name]; a.Source != b.Source || !reflect.DeepEqual(a.Value, b.Value) {
			changed = append(changed, name)
		}
	}
	for path, v := range next.Values {
		if v.RestartPending {
			pending = append(pending, path)
		}
	}
	sort.Strings(pending)
	if hasSecret {
		changed = append(changed, oidcSecretKey)
	}
	if !dry {
		rows := make([]store.SettingRow, 0, len(names))
		for _, name := range names {
			rows = append(rows, store.SettingRow{Key: name, Value: draft[name]})
		}
		who := actor.From(r.Context())
		// The secret goes in under the same lock, before the values that
		// were tested with it.
		var prevSecret store.SealedSecret
		hadSecret := false
		if hasSecret {
			var err error
			if prevSecret, hadSecret, err = s.ConfigStore.Secret(oidcSecretKey); err != nil {
				configError(w, http.StatusInternalServerError, "could not read the stored secret", nil)
				return
			}
			if err := s.ConfigStore.PutSecret(oidcSecretKey, sealed, who, configVia); err != nil {
				configError(w, http.StatusInternalServerError, "could not store the secret", nil)
				return
			}
		}
		if len(rows) > 0 {
			if err := s.ConfigStore.PutSettings(rows, who, configVia); err != nil {
				if hasSecret {
					// The values were not saved, so the secret that came with
					// them goes back to what it was.
					s.restoreSecret(oidcSecretKey, prevSecret, hadSecret, who)
				}
				configError(w, http.StatusInternalServerError, err.Error(), nil)
				return
			}
		}
		// The actor goes into the rows the next save builds on, so it
		// outlives later saves of other keys.
		next = next.WithActor(who, names...)
		s.Config.Swap(&next, []string{section})
		if hasSecret && !s.secretChanged(w, oidcSecretKey) {
			return
		}
	}
	out := map[string]any{"dryRun": dry, "changed": nonNil(changed), "restartPending": nonNil(pending)}
	if !dry {
		s.switchResult(out, plan)
	}
	writeJSON(w, out)
}

// restoreSecret puts a secret back as it was before a save that failed: the
// old sealed value, or no secret when there was none. A failure is logged;
// the answer to the caller is already an error.
func (s *Server) restoreSecret(name string, prev store.SealedSecret, had bool, who string) {
	var err error
	if had {
		err = s.ConfigStore.PutSecret(name, prev, who, configVia)
	} else {
		err = s.ConfigStore.DeleteSecret(name, who, configVia)
	}
	if err != nil {
		slog.Error("secret could not be restored after a failed save", "name", name, "err", err)
	}
}

// signInSecret takes the client secret typed on the sign-in page out of the
// draft of a sign-in save and seals it, so the save can store it with the
// provider values it was tested with. It answers false after writing an
// error. The value is never part of any response.
func (s *Server) signInSecret(w http.ResponseWriter, section string, draft map[string]json.RawMessage) (value string, sealed store.SealedSecret, found, ok bool) {
	raw, present := draft[testSecretKey]
	if !present || section != "sign-in" {
		return "", store.SealedSecret{}, false, true
	}
	delete(draft, testSecretKey)
	if err := json.Unmarshal(raw, &value); err != nil {
		configError(w, http.StatusBadRequest, testSecretKey+" must be a string", nil)
		return "", store.SealedSecret{}, false, false
	}
	if value == "" {
		configError(w, http.StatusBadRequest, "value is empty", []string{testSecretKey})
		return "", store.SealedSecret{}, false, false
	}
	sealer, err := s.sealer()
	switch {
	case errors.Is(err, sealing.ErrNoKey):
		configError(w, http.StatusPreconditionFailed, noSecretsKey, nil)
		return "", store.SealedSecret{}, false, false
	case err != nil:
		configError(w, http.StatusPreconditionFailed, badSecretsKey, nil)
		return "", store.SealedSecret{}, false, false
	}
	sealed, err = sealer.Seal(oidcSecretKey, []byte(value))
	if err != nil {
		configError(w, http.StatusInternalServerError, "could not seal the secret", nil)
		return "", store.SealedSecret{}, false, false
	}
	return value, sealed, true, true
}

// switchResult ends the sessions a saved mode change refuses and adds what it
// did to the answer: how many sessions ended, and whether the caller's own is
// one of them (the page then goes to the sign-in page).
func (s *Server) switchResult(out map[string]any, plan switchPlan) {
	revoked, signedOut := s.finishSwitch(plan)
	if plan.active && plan.cur.Mode != plan.draft.Mode {
		out["revokedSessions"], out["signedOut"] = revoked, signedOut
	}
}

// listBody reads the body of a list save: rows, and list when the page has
// more than one list. It answers false after writing an error.
func listBody(w http.ResponseWriter, section string, draft map[string]json.RawMessage) (list string, rows []json.RawMessage, ok bool) {
	for name := range draft {
		if name != "rows" && name != "list" {
			configError(w, http.StatusBadRequest, "rows cannot be saved together with other settings", nil)
			return "", nil, false
		}
	}
	lists := settings.ListsOfSection(section)
	if raw, given := draft["list"]; given {
		if err := json.Unmarshal(raw, &list); err != nil {
			configError(w, http.StatusBadRequest, "list must be the name of a list setting", nil)
			return "", nil, false
		}
		if !slices.Contains(lists, list) {
			configError(w, http.StatusBadRequest, "list "+strconv.Quote(list)+" does not belong to this section", nil)
			return "", nil, false
		}
	} else {
		if len(lists) != 1 {
			msg := "this section has no list"
			if len(lists) > 1 {
				msg = "this section has several lists; name one in list"
			}
			configError(w, http.StatusBadRequest, msg, nil)
			return "", nil, false
		}
		list = lists[0]
	}
	if err := json.Unmarshal(draft["rows"], &rows); err != nil || rows == nil {
		configError(w, http.StatusBadRequest, "rows must be a JSON array of items", nil)
		return "", nil, false
	}
	return list, rows, true
}

// configPutList saves the items of one list, all or none. The saved items of
// the list become exactly rows; items the config file declares are read only.
func (s *Server) configPutList(w http.ResponseWriter, r *http.Request, section string, draft map[string]json.RawMessage, dry bool) {
	list, rows, ok := listBody(w, section, draft)
	if !ok {
		return
	}
	s.Config.Lock()
	defer s.Config.Unlock()
	cur := s.Config.Get()
	next, out, err := settings.CandidateList(*cur, list, rows)
	var blocked settings.ErrNotEditable
	switch {
	case errors.As(err, &blocked):
		configError(w, http.StatusConflict, err.Error(), blocked.Keys)
		return
	case err != nil:
		var ie *settings.ItemError
		if errors.As(err, &ie) {
			configItemError(w, http.StatusBadRequest, err.Error(), nil, ie.Item, ie.Field)
			return
		}
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	changed := listChanges(*cur, list, out)
	var pending []string
	for path, v := range next.Values {
		if v.RestartPending {
			pending = append(pending, path)
		}
	}
	sort.Strings(pending)
	if !dry {
		who := actor.From(r.Context())
		if err := s.ConfigStore.PutConfig(nil, []store.ListPut{{List: list, Rows: out, Redact: settings.RedactListRow(list)}}, who, configVia); err != nil {
			configError(w, http.StatusInternalServerError, err.Error(), nil)
			return
		}
		if list == aiTargetsList {
			s.auditTargetRows(r, cur, out)
			// A saved target this save drops keeps no stored keys.
			kept := map[string]bool{}
			for _, row := range out {
				kept[row.ID] = true
			}
			for _, it := range cur.Lists[aiTargetsList] {
				if it.Source == "db" && !kept[it.ID] {
					s.dropTargetSecrets(r, it.ID)
				}
			}
		}
		next = next.WithListActor(list, who)
		s.Config.Swap(&next, []string{section})
	}
	writeJSON(w, map[string]any{"dryRun": dry, "changed": nonNil(changed), "restartPending": nonNil(pending)})
}

// listChanges names, as list[id], the items a save adds, changes or removes.
func listChanges(cur settings.Effective, list string, out []store.ListRow) []string {
	old := map[string]string{}
	for _, row := range cur.SavedItems(list) {
		old[row.ID] = string(row.Config)
	}
	var changed []string
	for _, row := range out {
		if prev, ok := old[row.ID]; !ok || prev != string(row.Config) {
			changed = append(changed, list+"["+row.ID+"]")
		}
		delete(old, row.ID)
	}
	for id := range old {
		changed = append(changed, list+"["+id+"]")
	}
	sort.Strings(changed)
	return changed
}

// dryRun reads ?dry_run: 1 or true is a dry run, 0, false or absent is a real
// save. It answers false after writing an error.
func dryRun(w http.ResponseWriter, r *http.Request) (dry, ok bool) {
	switch r.URL.Query().Get("dry_run") {
	case "", "0", "false":
		return false, true
	case "1", "true":
		return true, true
	}
	configError(w, http.StatusBadRequest, "dry_run must be 1, true, 0 or false", nil)
	return false, false
}

// GET /api/config/export answers the values stored in the database as YAML.
// ?section= limits it to one page. A secret is never part of it.
func (s *Server) configExport(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	section := r.URL.Query().Get("section")
	for _, n := range append([]string{""}, settings.Sections...) {
		if n == section {
			out, err := settings.Export(*s.Config.Get(), section)
			if err != nil {
				configError(w, http.StatusInternalServerError, err.Error(), nil)
				return
			}
			w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
			w.Write(out)
			return
		}
	}
	configError(w, http.StatusNotFound, "unknown section", nil)
}

// POST /api/config/import takes YAML in the shape of the export and saves its
// values as one audited change. ?dry_run=1 answers what would change and
// writes nothing. A document that holds a secret value, or any value that
// fails its checks, is refused whole.
func (s *Server) configImport(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if err != nil {
		if tooLarge(err) {
			configError(w, http.StatusRequestEntityTooLarge, "body larger than 256 KiB", nil)
		} else {
			configError(w, http.StatusBadRequest, "body could not be read", nil)
		}
		return
	}
	dry, ok := dryRun(w, r)
	if !ok {
		return
	}
	s.Config.Lock()
	defer s.Config.Unlock()
	plan, err := settings.PlanImport(*s.Config.Get(), body)
	if err != nil {
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	s.runImport(w, r, plan, dry, importVia)
}

// configAdopt copies the values the config file sets into the database
// (settings.PlanAdopt), so the file's lines can be deleted without losing
// them. The copies stay hidden behind the file until then; ?dry_run=1 shows
// the plan. The answer lists, under "adopted", the keys and list items whose
// lines can then be deleted from the file.
func (s *Server) configAdopt(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	dry, ok := dryRun(w, r)
	if !ok {
		return
	}
	s.Config.Lock()
	defer s.Config.Unlock()
	plan, err := settings.PlanAdopt(*s.Config.Get())
	if err != nil {
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	s.runImport(w, r, plan, dry, adoptVia)
}

// runImport applies an import plan, or with dry only reports it. The caller
// holds the config lock.
func (s *Server) runImport(w http.ResponseWriter, r *http.Request, plan settings.ImportPlan, dry bool, via string) {
	for _, row := range plan.Rows {
		if row.Key == "auth.mode" && !row.Delete && s.authOff() {
			configError(w, http.StatusConflict, modeWhileOff, []string{"auth.mode"})
			return
		}
	}
	var pending []string
	var swPlan switchPlan
	who := actor.From(r.Context())
	if next, ok := plan.After(who); ok {
		swPlan, ok = s.gateSwitch(w, r, s.Config.Get().Config.Auth, next.Config.Auth, dry)
		if !ok {
			return
		}
		for path, v := range next.Values {
			if v.RestartPending {
				pending = append(pending, path)
			}
		}
		sort.Strings(pending)
		if !dry {
			if err := s.ConfigStore.PutConfig(plan.Rows, plan.Lists, who, via); err != nil {
				configError(w, http.StatusInternalServerError, err.Error(), nil)
				return
			}
			for _, l := range plan.Lists {
				if l.List == aiTargetsList {
					s.auditTargetRows(r, s.Config.Get(), l.Rows)
				}
			}
			var sections []string
			seen := map[string]bool{}
			for _, row := range plan.Rows {
				if k, ok := settings.Lookup(row.Key); ok && !seen[k.Section] {
					seen[k.Section] = true
					sections = append(sections, k.Section)
				}
			}
			for _, l := range plan.Lists {
				if lk, ok := settings.Lookup(l.List); ok && !seen[lk.Section] {
					seen[lk.Section] = true
					sections = append(sections, lk.Section)
				}
			}
			s.Config.Swap(&next, sections)
		}
	}
	out := map[string]any{"dryRun": dry, "added": nonNil(plan.Added), "changed": nonNil(plan.Changed),
		"unchanged": nonNil(plan.Unchanged), "skipped": nonNil(plan.Skipped), "skippedWhy": nonNilMap(plan.SkippedWhy), "restartPending": nonNil(pending)}
	if !dry {
		s.switchResult(out, swPlan)
	}
	writeJSON(w, out)
}

func nonNilMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// DELETE /api/config/{key} clears a stored value, back to the file, the
// environment or the default.
func (s *Server) configDelete(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	key := r.PathValue("key")
	k, ok := settings.Lookup(key)
	if !ok {
		configError(w, http.StatusNotFound, "unknown setting", nil)
		return
	}
	s.Config.Lock()
	defer s.Config.Unlock()
	if slices.Contains(settings.ListPaths(), key) {
		// Clearing a list removes every item saved in the database; the
		// items of the config file stay.
		next, _, err := settings.CandidateList(*s.Config.Get(), key, nil)
		if err != nil {
			configError(w, http.StatusBadRequest, err.Error(), nil)
			return
		}
		if err := s.ConfigStore.PutConfig(nil, []store.ListPut{{List: key, Redact: settings.RedactRow}}, actor.From(r.Context()), configVia); err != nil {
			configError(w, http.StatusInternalServerError, err.Error(), nil)
			return
		}
		s.Config.Swap(&next, []string{k.Section})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	next, err := settings.Clear(*s.Config.Get(), key)
	if err != nil {
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	plan, ok := s.gateSwitch(w, r, s.Config.Get().Config.Auth, next.Config.Auth, false)
	if !ok {
		return
	}
	if err := s.ConfigStore.PutSettings([]store.SettingRow{{Key: key, Delete: true}}, actor.From(r.Context()), configVia); err != nil {
		configError(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	s.Config.Swap(&next, []string{k.Section})
	s.finishSwitch(plan)
	w.WriteHeader(http.StatusNoContent)
}

// PUT /api/config/secrets/{name} stores a secret, sealed. The value is
// never part of any response.
func (s *Server) secretPut(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	name := r.PathValue("name")
	if !validSecretName(name) {
		configError(w, http.StatusBadRequest, "invalid secret name", nil)
		return
	}
	if k, ok := settings.Lookup(name); ok && k.Class == settings.Bootstrap {
		configError(w, http.StatusBadRequest, "this secret is set in the config file or the environment only", []string{name})
		return
	}
	sealer, err := s.sealer()
	switch {
	case errors.Is(err, sealing.ErrNoKey):
		configError(w, http.StatusPreconditionFailed, noSecretsKey, nil)
		return
	case err != nil:
		configError(w, http.StatusPreconditionFailed, badSecretsKey, nil)
		return
	}
	var in struct {
		Value string `json:"value"`
	}
	if !decodeConfigBody(w, r, &in) {
		return
	}
	if in.Value == "" {
		configError(w, http.StatusBadRequest, "value is empty", nil)
		return
	}
	sealed, err := sealer.Seal(name, []byte(in.Value))
	if err != nil {
		configError(w, http.StatusInternalServerError, "could not seal the secret", nil)
		return
	}
	s.Config.Lock()
	defer s.Config.Unlock()
	if draft, ok := s.secretDraft(s.Config.Get(), name, in.Value); ok {
		if _, ok := s.gateSwitch(w, r, s.Config.Get().Config.Auth, draft, false); !ok {
			return
		}
	}
	if err := s.ConfigStore.PutSecret(name, sealed, actor.From(r.Context()), configVia); err != nil {
		configError(w, http.StatusInternalServerError, "could not store the secret", nil)
		return
	}
	if !s.secretChanged(w, name) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DELETE /api/config/secrets/{name} clears a stored secret.
func (s *Server) secretDelete(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	name := r.PathValue("name")
	if !validSecretName(name) {
		configError(w, http.StatusBadRequest, "invalid secret name", nil)
		return
	}
	s.Config.Lock()
	defer s.Config.Unlock()
	if draft, ok := s.secretDraft(s.Config.Get(), name, ""); ok {
		if _, ok := s.gateSwitch(w, r, s.Config.Get().Config.Auth, draft, false); !ok {
			return
		}
	}
	if err := s.ConfigStore.DeleteSecret(name, actor.From(r.Context()), configVia); err != nil {
		configError(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	if !s.secretChanged(w, name) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// secretChanged builds the settings again after a stored secret changed, so a
// hot key takes the new value and a restart-class key shows "Restart needed",
// and tells the subscribers of the section. The caller holds the save lock.
// It answers false after writing an error.
func (s *Server) secretChanged(w http.ResponseWriter, name string) bool {
	// A list item names its own stored secrets (secret:list:...), so the settings
	// are built again whatever the name, and the pages of the lists hear of it.
	var sections []string
	if k, ok := settings.Lookup(name); ok && k.Secret {
		sections = append(sections, k.Section)
	}
	for _, l := range settings.ListPaths() {
		if k, ok := settings.Lookup(l); ok && !slices.Contains(sections, k.Section) {
			sections = append(sections, k.Section)
		}
	}
	next, err := settings.Refresh(*s.Config.Get(), name)
	if err != nil {
		configError(w, http.StatusInternalServerError, "the secret was stored, but the settings could not be rebuilt", nil)
		return false
	}
	s.Config.Swap(&next, sections)
	return true
}

func decodeConfigBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		// Nothing may follow the object.
		if err = dec.Decode(&struct{}{}); err == io.EOF {
			return true
		}
		if err == nil {
			err = errors.New("unexpected data after the JSON object")
		}
	}
	if tooLarge(err) {
		configError(w, http.StatusRequestEntityTooLarge, "body larger than 64 KiB", nil)
		return false
	}
	configError(w, http.StatusBadRequest, "body: "+err.Error(), nil)
	return false
}

// GET /api/config/audit lists the settings changes, newest first. Query:
// limit (default 100, at most 500) and before (an id; older rows only).
func (s *Server) configAudit(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 500)
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	rows, err := s.ConfigStore.SettingsAudit(limit, before)
	if err != nil {
		configError(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	if rows == nil {
		rows = []store.AuditRow{}
	}
	writeJSON(w, rows)
}

// POST /api/config/restart answers 200, then stops the services and exits
// with code 75 so the container's restart policy starts Panopticon again.
func (s *Server) configRestart(w http.ResponseWriter, r *http.Request) {
	if s.Exit == nil {
		configError(w, http.StatusServiceUnavailable, "restart is not available", nil)
		return
	}
	slog.Info("restart requested", "by", actor.From(r.Context()))
	writeJSON(w, map[string]bool{"restarting": true})
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	s.restartOnce.Do(func() {
		go func() {
			time.Sleep(restartDelay)
			if s.Stop != nil {
				s.Stop()
			}
			s.Exit(restartExitCode)
		}()
	})
}
