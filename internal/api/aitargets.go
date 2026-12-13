package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

const (
	aiTargetsList = "ai.targets"
	aiBodyLimit   = 64 << 10
	// aiTestWait bounds one connection test.
	aiTestWait = 30 * time.Second
)

// AITaskStore keeps the ordered target list of each AI task.
type AITaskStore interface {
	TaskTargets() (map[string][]string, error)
	PutTaskTargets(task string, ids []string, actor, via string) error
}

// aiPins remembers the host key each target presented at its last test, so
// the pin step pins what the user saw and not what the host presents later.
type aiPins struct {
	mu   sync.Mutex
	seen map[string]seenHostKey
}

type seenHostKey struct {
	addr string
	key  ai.HostKey
}

func (p *aiPins) put(id, addr string, k ai.HostKey) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen == nil {
		p.seen = map[string]seenHostKey{}
	}
	p.seen[id] = seenHostKey{addr, k}
}

func (p *aiPins) get(id string) (seenHostKey, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.seen[id]
	return v, ok
}

func (p *aiPins) drop(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.seen, id)
}

func (s *Server) aiRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai/targets", s.aiTargetsGet)
	mux.HandleFunc("PUT /api/ai/targets/{id}", s.aiTargetPut)
	mux.HandleFunc("DELETE /api/ai/targets/{id}", s.aiTargetDelete)
	mux.HandleFunc("POST /api/ai/targets/{id}/test", s.aiTargetTest)
	mux.HandleFunc("POST /api/ai/targets/{id}/pin", s.aiTargetPin)
	mux.HandleFunc("POST /api/ai/targets/{id}/generate-key", s.aiTargetGenerateKey)
	mux.HandleFunc("POST /api/ai/targets/{id}/move-to-db", s.aiTargetMoveToDB)
	mux.HandleFunc("GET /api/ai/tasks/{task}", s.aiTaskGet)
	mux.HandleFunc("PUT /api/ai/tasks/{task}", s.aiTaskPut)
}

// ---- reading ----

type aiTargetView struct {
	ID                string          `json:"id"`
	Source            string          `json:"source"`
	Hidden            bool            `json:"hidden"`
	Error             string          `json:"error,omitempty"`
	Config            json.RawMessage `json:"config"`
	APIKeySet         bool            `json:"apiKeySet"`
	SSHKeySet         bool            `json:"sshKeySet"`
	PinnedFingerprint string          `json:"pinnedFingerprint,omitempty"`
	UpdatedAt         string          `json:"updatedAt,omitempty"`
	UpdatedBy         string          `json:"updatedBy,omitempty"`
	// SpendTodayUsd is the spend of the UTC day in USD; null for a target
	// that is not metered or whose spend cannot be read.
	SpendTodayUsd *float64 `json:"spendTodayUsd"`
}

func decodeObject(raw json.RawMessage) map[string]any {
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&m) != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func sub(m map[string]any, name string) map[string]any {
	v, _ := m[name].(map[string]any)
	return v
}

func str(m map[string]any, name string) string {
	s, _ := m[name].(string)
	return s
}

// GET /api/ai/targets lists the targets (the config file's, then the saved
// ones) with whether their keys are stored. No key is part of it.
func (s *Server) aiTargetsGet(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	metas, err := s.ConfigStore.SecretsMeta()
	if err != nil {
		configError(w, http.StatusInternalServerError, "the secrets could not be listed", nil)
		return
	}
	stored := map[string]bool{}
	for _, m := range metas {
		stored[m.Name] = true
	}
	out := []aiTargetView{}
	for _, it := range s.Config.Get().Lists[aiTargetsList] {
		v := aiTargetView{ID: it.ID, Source: it.Source, Hidden: it.Hidden, Error: it.Error, Config: it.Config,
			APIKeySet: stored[ai.SecretName(it.ID, ai.APIKeySecret)], SSHKeySet: stored[ai.SecretName(it.ID, ai.SSHKeySecret)],
			UpdatedAt: it.UpdatedAt, UpdatedBy: it.UpdatedBy}
		v.SpendTodayUsd = s.spendToday(it.ID, decodeObject(it.Config))
		if pin := str(sub(decodeObject(it.Config), "ssh"), "pinned_host"); pin != "" {
			v.PinnedFingerprint, _ = ai.Fingerprint(pin)
		}
		out = append(out, v)
	}
	writeJSON(w, map[string]any{"targets": out})
}

// spendToday is the spend of a target on the current UTC day. It is null for
// a target without a daily cap and without recorded spend (not metered), and
// when the spend cannot be read.
func (s *Server) spendToday(id string, cfg map[string]any) *float64 {
	sp, ok := s.AITasks.(ai.SpendStore)
	if !ok {
		return nil
	}
	total, _, err := sp.SpendDay(s.Now().UTC().Format("2006-01-02"), id)
	if err != nil {
		return nil
	}
	if capUSD, _ := cfg["daily_cap_usd"].(json.Number); total == 0 {
		if v, err := capUSD.Float64(); err != nil || v <= 0 {
			return nil
		}
	}
	return &total
}

// ---- saving rows ----

// savedRows returns the saved rows of the list as the page shows them, in
// order, for a save that changes one of them.
func savedRows(cur *settings.Effective) (ids []string, rows []map[string]any) {
	for _, it := range cur.Lists[aiTargetsList] {
		if it.Source != "db" {
			continue
		}
		ids = append(ids, it.ID)
		rows = append(rows, decodeObject(it.Config))
	}
	return ids, rows
}

type rowChange struct {
	id        string
	row       map[string]any // nil removes the row
	remove    bool
	freshKeys []string // ids whose API key the caller has just stored
}

// commitRows replaces the saved rows with those of cur changed by ch, runs the
// loader's checks and stores them. The caller holds the save lock. It answers
// the next settings, or an HTTP status and message.
func (s *Server) commitRows(r *http.Request, cur *settings.Effective, ch rowChange) (settings.Effective, int, error) {
	ids, rows := savedRows(cur)
	var raws []json.RawMessage
	found := false
	for i, id := range ids {
		if id == ch.id {
			found = true
			if ch.remove {
				continue
			}
			rows[i] = ch.row
		}
		b, err := json.Marshal(rows[i])
		if err != nil {
			return settings.Effective{}, http.StatusInternalServerError, err
		}
		raws = append(raws, b)
	}
	if !found && !ch.remove {
		b, err := json.Marshal(ch.row)
		if err != nil {
			return settings.Effective{}, http.StatusInternalServerError, err
		}
		raws = append(raws, b)
	}
	next, out, err := settings.CandidateListWithKeys(*cur, aiTargetsList, raws, ch.freshKeys)
	var blocked settings.ErrNotEditable
	switch {
	case errors.As(err, &blocked):
		return settings.Effective{}, http.StatusConflict, errors.New("this target is declared in the config file and is read only here")
	case err != nil:
		return settings.Effective{}, http.StatusBadRequest, err
	}
	who := actor.From(r.Context())
	if err := s.ConfigStore.PutConfig(nil, []store.ListPut{{List: aiTargetsList, Rows: out, Redact: settings.RedactListRow(aiTargetsList)}}, who, configVia); err != nil {
		return settings.Effective{}, http.StatusInternalServerError, errors.New("the target could not be stored")
	}
	next = next.WithListActor(aiTargetsList, who)
	s.Config.Swap(&next, []string{"ai-targets"})
	return next, 0, nil
}

// secretUndo puts a stored secret back as it was, for a save that fails after
// it changed the secret.
type secretUndo struct {
	name   string
	sealed store.SealedSecret
	had    bool
}

func (s *Server) rememberSecret(name string) secretUndo {
	sealed, had, _ := s.ConfigStore.Secret(name)
	return secretUndo{name: name, sealed: sealed, had: had}
}

func (s *Server) undoSecret(u secretUndo, who string) {
	if u.had {
		s.ConfigStore.PutSecret(u.name, u.sealed, who, configVia)
		return
	}
	s.ConfigStore.DeleteSecret(u.name, who, configVia)
}

// storeSecret seals value under name. It answers false after writing an
// error.
func (s *Server) storeSecret(w http.ResponseWriter, r *http.Request, name, value string) bool {
	sealer, err := s.sealer()
	switch {
	case errors.Is(err, sealing.ErrNoKey):
		configError(w, http.StatusPreconditionFailed, noSecretsKey, nil)
		return false
	case err != nil:
		configError(w, http.StatusPreconditionFailed, badSecretsKey, nil)
		return false
	}
	sealed, err := sealer.Seal(name, []byte(value))
	if err != nil {
		configError(w, http.StatusInternalServerError, "could not seal the secret", nil)
		return false
	}
	if err := s.ConfigStore.PutSecret(name, sealed, actor.From(r.Context()), configVia); err != nil {
		configError(w, http.StatusInternalServerError, "could not store the secret", nil)
		return false
	}
	return true
}

func (s *Server) audit(r *http.Request, key, note string) {
	s.ConfigStore.AddSettingsAudit(key, actor.From(r.Context()), configVia, note)
}

func readBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, aiBodyLimit))
	if err != nil {
		if tooLarge(err) {
			configError(w, http.StatusRequestEntityTooLarge, "body larger than 64 KiB", nil)
		} else {
			configError(w, http.StatusBadRequest, "body could not be read", nil)
		}
		return nil, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, true
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		configError(w, http.StatusBadRequest, "body must be a JSON object", nil)
		return nil, false
	}
	return m, true
}

func effectiveTools(a map[string]any) string {
	if t := str(a, "tools"); t != "" {
		return t
	}
	return "read"
}

// PUT /api/ai/targets/{id} saves one target of the database. The body is the
// target as the config file writes it, with an optional apiKey that is stored
// sealed as ai.<id>.api_key and referenced from the target. A change of the
// endpoint host clears the stored key. Changes to endpoint, model, key and
// tools are audited.
func (s *Server) aiTargetPut(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	id := r.PathValue("id")
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	if given, has := body["id"]; has && given != id {
		configError(w, http.StatusBadRequest, "the id in the body must be the id in the address", nil)
		return
	}
	body["id"] = id
	apiKey, _ := body["apiKey"].(string)
	if v, has := body["apiKey"]; has {
		if _, isStr := v.(string); !isStr {
			configError(w, http.StatusBadRequest, "apiKey must be a string", nil)
			return
		}
	}
	delete(body, "apiKey")

	s.Config.Lock()
	defer s.Config.Unlock()
	cur := s.Config.Get()
	var old map[string]any
	for _, it := range cur.Lists[aiTargetsList] {
		if it.ID == id && it.Source == "db" {
			old = decodeObject(it.Config)
		}
	}
	oldAPI, newAPI := sub(old, "api"), sub(body, "api")
	keyName := ai.SecretName(id, ai.APIKeySecret)
	keyRef := "secret:" + keyName
	who := actor.From(r.Context())

	// A key follows its target's endpoint: a changed origin, or a new target
	// that finds a key left under its id, must not use the stored key. Both
	// names a key is kept under are cleared.
	originChanged := old == nil || ai.EndpointOrigin(str(old, "type"), str(oldAPI, "endpoint")) != ai.EndpointOrigin(str(body, "type"), str(newAPI, "endpoint"))
	keyNames := []string{keyName, settings.RowSecretName(aiTargetsList, id, "api.key_env")}
	var undo []secretUndo
	rollback := func() {
		for i := len(undo) - 1; i >= 0; i-- {
			s.undoSecret(undo[i], who)
		}
	}
	cleared := false
	if originChanged {
		for _, n := range keyNames {
			if _, had, _ := s.ConfigStore.Secret(n); had {
				undo = append(undo, s.rememberSecret(n))
				if err := s.ConfigStore.DeleteSecret(n, who, configVia); err != nil {
					rollback()
					configError(w, http.StatusInternalServerError, "the stored key could not be cleared", nil)
					return
				}
				cleared = true
			}
			if newAPI != nil && str(newAPI, "key_env") == "secret:"+n {
				delete(newAPI, "key_env")
			}
		}
	}
	var fresh []string
	if apiKey != "" {
		if newAPI == nil {
			newAPI = map[string]any{}
			body["api"] = newAPI
		}
		undo = append(undo, s.rememberSecret(keyName))
		if !s.storeSecret(w, r, keyName, apiKey) {
			rollback()
			return
		}
		newAPI["key_env"] = keyRef
		fresh = []string{id}
	}
	if _, code, err := s.commitRows(r, cur, rowChange{id: id, row: body, freshKeys: fresh}); err != nil {
		rollback()
		configError(w, code, err.Error(), nil)
		return
	}

	changed := s.auditTargetChange(r, id, old, body)
	if apiKey != "" {
		changed = append(changed, "api_key")
		s.audit(r, "ai.targets["+id+"].api_key", "set")
	} else if cleared {
		changed = append(changed, "api_key")
		why := "the endpoint host changed"
		if old == nil {
			why = "a key was left under this id"
		}
		s.audit(r, "ai.targets["+id+"].api_key", "cleared: "+why)
	}
	slices.Sort(changed)
	writeJSON(w, map[string]any{"id": id, "changed": nonNil(changed), "keyCleared": cleared})
}

// redactEndpoint is an endpoint for the audit: no credentials, no query.
func redactEndpoint(endpoint string) string { return ai.RedactEndpoint(endpoint) }

// auditTargetChange writes one audit row for each of endpoint, model, tools
// and key reference that differ between the old and the new row of a target
// (old is nil for a new one), and answers their names. Every save path of an
// AI target calls it.
func (s *Server) auditTargetChange(r *http.Request, id string, old, now map[string]any) []string {
	oldAPI, newAPI := sub(old, "api"), sub(now, "api")
	var changed []string
	note := func(field, was, is string) {
		if was != is {
			changed = append(changed, field)
			s.audit(r, "ai.targets["+id+"]."+field, "changed: "+was+" -> "+is)
		}
	}
	note("endpoint", redactEndpoint(str(oldAPI, "endpoint")), redactEndpoint(str(newAPI, "endpoint")))
	note("model", str(oldAPI, "model"), str(newAPI, "model"))
	if old != nil || newAPI != nil {
		wasT, nowT := "", ""
		if old != nil && oldAPI != nil {
			wasT = effectiveTools(oldAPI)
		}
		if newAPI != nil {
			nowT = effectiveTools(newAPI)
		}
		note("tools", wasT, nowT)
	}
	note("key_env", str(oldAPI, "key_env"), str(newAPI, "key_env"))
	slices.Sort(changed)
	return changed
}

// auditTargetRows audits the rows a list save or an import writes to
// ai.targets against the saved rows before it.
func (s *Server) auditTargetRows(r *http.Request, cur *settings.Effective, rows []store.ListRow) {
	was := map[string]map[string]any{}
	for _, it := range cur.Lists[aiTargetsList] {
		if it.Source == "db" {
			was[it.ID] = decodeObject(it.Config)
		}
	}
	for _, row := range rows {
		s.auditTargetChange(r, row.ID, was[row.ID], decodeObject(row.Config))
	}
}

// dropTargetSecrets deletes the sealed keys a removed target held, under all
// their names. The row is already gone, so a key that cannot be deleted is
// logged and noted in the audit instead of failing the request; it stays
// unreachable because no row can adopt a key left under an id.
func (s *Server) dropTargetSecrets(r *http.Request, id string) {
	who := actor.From(r.Context())
	names := []string{
		ai.SecretName(id, ai.APIKeySecret),
		ai.SecretName(id, ai.SSHKeySecret),
		settings.RowSecretName(aiTargetsList, id, "api.key_env"),
		settings.RowSecretName(aiTargetsList, id, "webhook.secret_env"),
	}
	for _, n := range names {
		if err := s.ConfigStore.DeleteSecret(n, who, configVia); err != nil {
			slog.Error("stored key of a removed AI target not deleted", "target", id, "secret", n, "err", err)
			s.audit(r, "ai.targets["+id+"]", "removed; stored key "+n+" could not be deleted")
		}
	}
}

// DELETE /api/ai/targets/{id} removes a saved target, its stored keys and its
// place in the task lists. A target the config file declares stays.
func (s *Server) aiTargetDelete(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	id := r.PathValue("id")
	s.Config.Lock()
	defer s.Config.Unlock()
	cur := s.Config.Get()
	saved := false
	for _, it := range cur.Lists[aiTargetsList] {
		saved = saved || (it.ID == id && it.Source == "db")
	}
	if !saved {
		configError(w, http.StatusNotFound, "no saved target with this id", nil)
		return
	}
	next, code, err := s.commitRows(r, cur, rowChange{id: id, remove: true})
	if err != nil {
		configError(w, code, err.Error(), nil)
		return
	}
	who := actor.From(r.Context())
	s.dropTargetSecrets(r, id)
	s.aiPins.drop(id)
	// A file target with this id stays in use, so it keeps its place in the
	// task lists.
	fileStays := false
	for _, it := range next.Lists[aiTargetsList] {
		fileStays = fileStays || (it.ID == id && it.Source == "file")
	}
	if s.AITasks != nil && !fileStays {
		if lists, err := s.AITasks.TaskTargets(); err == nil {
			touched := false
			for task, ids := range lists {
				if slices.Contains(ids, id) {
					rest := slices.DeleteFunc(slices.Clone(ids), func(x string) bool { return x == id })
					if s.AITasks.PutTaskTargets(task, rest, who, configVia) == nil {
						touched = true
					}
				}
			}
			if touched {
				s.Config.Swap(s.Config.Get(), []string{"ai-tasks"})
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- test, pin ----

type aiTestResult struct {
	Status             string   `json:"status"`
	Runner             string   `json:"runner,omitempty"`
	Kinds              []string `json:"kinds"`
	HostKeyFingerprint string   `json:"hostKeyFingerprint,omitempty"`
	Message            string   `json:"message,omitempty"`
}

func (s *Server) targetInUse(w http.ResponseWriter, id string) (ai.TargetConfig, bool) {
	cur := s.Config.Get()
	for _, t := range cur.Config.AI.Targets {
		if t.ID == id {
			return ai.FromFile(t, t.ManagedBy), true
		}
	}
	msg := "no target with this id is in use"
	for _, it := range cur.Lists[aiTargetsList] {
		if it.ID == id && it.Error != "" {
			msg = "the target is not in use: " + it.Error
		}
	}
	configError(w, http.StatusNotFound, msg, nil)
	return ai.TargetConfig{}, false
}

func sshAddr(c *ai.SSHConfig) (string, int) {
	port := c.Port
	if port == 0 {
		port = 22
	}
	return c.Host, port
}

// POST /api/ai/targets/{id}/test sends the connection probe. For an
// ssh-agent target it first reads the host key the host presents: a pinned
// key that differs fails the test ("Host key changed"), and an unpinned host
// answers its fingerprint for the pin step.
func (s *Server) aiTargetTest(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	id := r.PathValue("id")
	tc, ok := s.targetInUse(w, id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), aiTestWait)
	defer cancel()
	res := aiTestResult{Kinds: []string{}}
	if tc.Type == ai.TypeSSHAgent && tc.SSH != nil {
		host, port := sshAddr(tc.SSH)
		hk, err := ai.FetchHostKey(ctx, host, port)
		if err != nil {
			res.Status, res.Message = "error", aiMessage(err)
			writeJSON(w, res)
			return
		}
		s.aiPins.put(id, net.JoinHostPort(host, itoa(port)), hk)
		res.HostKeyFingerprint = hk.Fingerprint
		switch pinned := strings.TrimSpace(tc.SSH.PinnedHostKey); {
		case ai.PinnedIsPath(pinned):
			// The build reads the file and the connection checks the key.
		case pinned != "":
			fp, err := ai.Fingerprint(pinned)
			if err != nil {
				res.Status, res.Message = "error", "the pinned host key cannot be read: pin the host key again"
				writeJSON(w, res)
				return
			}
			if fp != hk.Fingerprint {
				res.Status, res.Message = "error", "Host key changed: the host presented another key than the pinned one"
				writeJSON(w, res)
				return
			}
		case tc.SSH.KnownHostsRef == "":
			res.Status, res.Message = "unpinned", "The host key is not pinned yet. Check the fingerprint, then pin it"
			writeJSON(w, res)
			return
		}
	}
	if s.AIBuild == nil {
		configError(w, http.StatusServiceUnavailable, "testing a target is not available", nil)
		return
	}
	tgt, err := s.AIBuild(tc)
	if err != nil {
		res.Status, res.Message = "error", aiMessage(err)
		writeJSON(w, res)
		return
	}
	pr, err := ai.TestConnection(ctx, tgt)
	if err != nil {
		res.Status, res.Message = "error", aiMessage(err)
		writeJSON(w, res)
		return
	}
	res.Status, res.Runner, res.Message = "ok", pr.Runner, pr.Message
	if pr.Kinds != nil {
		res.Kinds = pr.Kinds
	}
	writeJSON(w, res)
}

func itoa(n int) string { return strconv.Itoa(n) }

// aiMessage is an error text for the page, with credentials removed and cut.
func aiMessage(err error) string {
	m := ai.Redact(err.Error(), nil, "")
	if len(m) > 300 {
		m = m[:300] + " [...]"
	}
	return m
}

// savedSSHTarget answers the saved row of an ssh-agent target, or writes the
// reason there is none.
func (s *Server) savedSSHTarget(w http.ResponseWriter, cur *settings.Effective, id string) (map[string]any, bool) {
	for _, it := range cur.Lists[aiTargetsList] {
		if it.ID != id || it.Source != "db" || it.Hidden {
			continue
		}
		row := decodeObject(it.Config)
		if str(row, "type") != ai.TypeSSHAgent {
			configError(w, http.StatusBadRequest, "the target is not an ssh-agent target", nil)
			return nil, false
		}
		return row, true
	}
	for _, it := range cur.Lists[aiTargetsList] {
		if it.ID == id && it.Source == "file" {
			configError(w, http.StatusConflict, "this target is declared in the config file; change it there, or move it to the database first", nil)
			return nil, false
		}
	}
	configError(w, http.StatusNotFound, "no saved target with this id", nil)
	return nil, false
}

func ensureSub(m map[string]any, name string) map[string]any {
	v := sub(m, name)
	if v == nil {
		v = map[string]any{}
		m[name] = v
	}
	return v
}

// POST /api/ai/targets/{id}/pin pins the host key the host presented at the
// last test. Pinning again replaces the key and is audited with both
// fingerprints.
func (s *Server) aiTargetPin(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	if !s.sameOrigin(r) {
		configError(w, http.StatusForbidden, "the request must come from this Panopticon's own page", nil)
		return
	}
	id := r.PathValue("id")
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	shown, _ := body["fingerprint"].(string)
	if shown == "" {
		configError(w, http.StatusBadRequest, "fingerprint is required: the one the test returned", nil)
		return
	}
	s.Config.Lock()
	defer s.Config.Unlock()
	cur := s.Config.Get()
	row, ok := s.savedSSHTarget(w, cur, id)
	if !ok {
		return
	}
	sshm := ensureSub(row, "ssh")
	seen, have := s.aiPins.get(id)
	port := 22
	if p, ok := sshm["port"].(json.Number); ok {
		if n, err := p.Int64(); err == nil && n > 0 {
			port = int(n)
		}
	}
	if !have {
		configError(w, http.StatusConflict, "test the connection first, so there is a host key to pin", nil)
		return
	}
	if seen.addr != net.JoinHostPort(str(sshm, "host"), itoa(port)) {
		configError(w, http.StatusConflict, "the host changed since the last test; test the connection again", nil)
		return
	}
	if shown != seen.key.Fingerprint {
		configError(w, http.StatusConflict, "Host key changed since the test; test the connection again", nil)
		return
	}
	was := ""
	if pin := str(sshm, "pinned_host"); pin != "" {
		was, _ = ai.Fingerprint(pin)
		switch {
		case was != "":
		case ai.PinnedIsPath(pin):
			was = strings.TrimSpace(pin)
		default:
			was = "a pin that could not be read"
		}
	}
	sshm["pinned_host"] = seen.key.Line
	if _, code, err := s.commitRows(r, cur, rowChange{id: id, row: row}); err != nil {
		configError(w, code, err.Error(), nil)
		return
	}
	note := "pinned " + seen.key.Fingerprint
	if was != "" && was != seen.key.Fingerprint {
		note = "re-pinned " + was + " -> " + seen.key.Fingerprint
	}
	s.audit(r, "ai.targets["+id+"].pinned_host", note)
	writeJSON(w, map[string]any{"fingerprint": seen.key.Fingerprint, "repinned": was != "" && was != seen.key.Fingerprint})
}

// ---- keys ----

// POST /api/ai/targets/{id}/generate-key makes an ed25519 key for an
// ssh-agent target. The private half is stored sealed as ai.<id>.ssh_key and
// the target refers to it; the answer holds the public key and the
// authorized_keys line for the runner host, never the private key.
func (s *Server) aiTargetGenerateKey(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	if !s.sameOrigin(r) {
		configError(w, http.StatusForbidden, "the request must come from this Panopticon's own page", nil)
		return
	}
	id := r.PathValue("id")
	s.Config.Lock()
	defer s.Config.Unlock()
	cur := s.Config.Get()
	row, ok := s.savedSSHTarget(w, cur, id)
	if !ok {
		return
	}
	sshm := ensureSub(row, "ssh")
	command := str(sshm, "command")
	if ai.HasControl(command) {
		configError(w, http.StatusBadRequest, "the target's command must not contain control characters or line breaks", nil)
		return
	}
	command = strings.TrimSpace(command)
	if command == "" {
		configError(w, http.StatusBadRequest, "set the target's command first: the key is restricted to it", nil)
		return
	}
	priv, pub, err := ai.GenerateKey("panopticon-" + id)
	if err != nil {
		configError(w, http.StatusInternalServerError, "the key could not be generated", nil)
		return
	}
	name := ai.SecretName(id, ai.SSHKeySecret)
	undo := s.rememberSecret(name)
	if !s.storeSecret(w, r, name, priv) {
		return
	}
	sshm["key_env"] = "secret:" + name
	if _, code, err := s.commitRows(r, cur, rowChange{id: id, row: row}); err != nil {
		s.undoSecret(undo, actor.From(r.Context()))
		configError(w, code, err.Error(), nil)
		return
	}
	fp, _ := ai.Fingerprint(pub)
	note := "generated " + fp
	if undo.had {
		note = "replaced " + fp
	}
	s.audit(r, "ai.targets["+id+"].ssh_key", note)
	w.Header().Set("Cache-Control", "no-store")
	line, err := ai.AuthorizedKeysLine(command, pub)
	if err != nil {
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	writeJSON(w, map[string]any{"publicKey": pub, "fingerprint": fp, "authorizedKeysLine": line})
}

// POST /api/ai/targets/{id}/move-to-db reads the key file and the known_hosts
// of a target the config file declares, stores the key sealed as
// ai.<id>.ssh_key and pins the host key, and answers the lines to delete from
// the file. Until they are deleted the file's target is the one in use.
func (s *Server) aiTargetMoveToDB(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	if !s.sameOrigin(r) {
		configError(w, http.StatusForbidden, "the request must come from this Panopticon's own page", nil)
		return
	}
	id := r.PathValue("id")
	s.Config.Lock()
	defer s.Config.Unlock()
	cur := s.Config.Get()
	var fileItem *settings.ListItem
	for _, it := range cur.Lists[aiTargetsList] {
		if it.ID == id && it.Source == "file" {
			it := it
			fileItem = &it
		}
	}
	if fileItem == nil {
		configError(w, http.StatusNotFound, "no target with this id is declared in the config file", nil)
		return
	}
	row := decodeObject(fileItem.Config)
	if str(row, "type") != ai.TypeSSHAgent {
		configError(w, http.StatusBadRequest, "only an ssh-agent target has a key file to move", nil)
		return
	}
	sshm := ensureSub(row, "ssh")
	keys := s.fileKeyResolver()
	key, err := keys.Resolve(str(sshm, "key_env"))
	if err != nil || key == nil {
		configError(w, http.StatusBadRequest, "the key of the target cannot be read on the Panopticon host", nil)
		return
	}
	if _, err := parseKeyCheck(key.Reveal()); err != nil {
		configError(w, http.StatusBadRequest, "the key file does not hold an unencrypted private key", nil)
		return
	}
	pin := strings.TrimSpace(str(sshm, "pinned_host"))
	ref := str(sshm, "known_hosts_env")
	if ai.PinnedIsPath(pin) {
		// The pinned host key names a file (the old known_hosts setting); a
		// saved target may not name a path, so it becomes the key itself.
		ref = pin
		if !strings.HasPrefix(ref, "file:") {
			ref = "file:" + ref
		}
		pin = ""
	}
	if pin == "" {
		if ref == "" {
			configError(w, http.StatusBadRequest, "the target has neither a pinned host key nor a known_hosts file", nil)
			return
		}
		content, err := keys.Resolve(ref)
		if err != nil || content == nil {
			configError(w, http.StatusBadRequest, "the known_hosts of the target cannot be read on the Panopticon host", nil)
			return
		}
		port := 22
		if p, ok := sshm["port"].(json.Number); ok {
			if n, err := p.Int64(); err == nil && n > 0 {
				port = int(n)
			}
		}
		if pin, err = ai.HostKeyFromKnownHosts(content.Reveal(), str(sshm, "host"), port); err != nil {
			configError(w, http.StatusBadRequest, err.Error(), nil)
			return
		}
	}
	name := ai.SecretName(id, ai.SSHKeySecret)
	undo := s.rememberSecret(name)
	if !s.storeSecret(w, r, name, key.Reveal()) {
		return
	}
	sshm["key_env"] = "secret:" + name
	delete(sshm, "known_hosts_env")
	sshm["pinned_host"] = pin

	// The row repeats the id of the file's target, which a normal save
	// refuses; it is stored as it is and stays hidden behind the file's
	// target until the file's lines are deleted.
	who := actor.From(r.Context())
	b, err := json.Marshal(row)
	if err != nil {
		s.undoSecret(undo, who)
		configError(w, http.StatusInternalServerError, "the target could not be stored", nil)
		return
	}
	stored, err := s.ConfigStore.ListRows(aiTargetsList)
	if err != nil {
		s.undoSecret(undo, who)
		configError(w, http.StatusInternalServerError, "the saved targets could not be read", nil)
		return
	}
	now := time.Now().UTC()
	newRow := store.ListRow{ID: id, Config: b, ManagedBy: "ui", UpdatedAt: now}
	var all, inUse []store.ListRow
	replaced := false
	for _, sr := range stored {
		if sr.ID == id {
			newRow.Position = sr.Position
			sr = newRow
			replaced = true
		}
		all = append(all, sr)
	}
	if !replaced {
		newRow.Position = len(stored)
		all = append(all, newRow)
	}
	for _, sr := range cur.SavedItems(aiTargetsList) {
		if sr.ID != id {
			inUse = append(inUse, sr)
		}
	}
	inUse = append(inUse, newRow)
	next, err := settings.WithSavedItems(*cur, aiTargetsList, inUse)
	if err == nil {
		err = s.ConfigStore.PutConfig(nil, []store.ListPut{{List: aiTargetsList, Rows: all, Redact: settings.RedactListRow(aiTargetsList)}}, who, configVia)
	}
	if err != nil {
		s.undoSecret(undo, who)
		configError(w, http.StatusBadRequest, "the target could not be stored: "+aiMessage(err), nil)
		return
	}
	next = next.WithListActor(aiTargetsList, who)
	s.Config.Swap(&next, []string{"ai-targets"})
	fp, _ := ai.Fingerprint(pin)
	s.audit(r, "ai.targets["+id+"].ssh_key", "moved to the database from the config file")
	s.audit(r, "ai.targets["+id+"].pinned_host", "pinned "+fp+" from the config file")
	writeJSON(w, map[string]any{"id": id, "fingerprint": fp, "deleteFromConfigFile": s.fileLinesFor(cur, id, fileItem.Config)})
}

func parseKeyCheck(pem string) (ssh.Signer, error) { return ssh.ParsePrivateKey([]byte(pem)) }

// fileKeyResolver reads the key and known_hosts references of a target the
// config file declares, which may name any variable or path.
func (s *Server) fileKeyResolver() ai.KeyResolver {
	dir := s.Config.Get().Config.Integrations.SecretsDir
	return ai.KeyResolver{Trusted: true, Getenv: s.getenv, SecretsDir: dir,
		ReadFile: func(p string) ([]byte, error) {
			if !filepath.IsAbs(p) && dir != "" {
				p = filepath.Join(dir, p)
			}
			return os.ReadFile(p)
		}}
}

// fileLinesFor answers the lines of the config file the target comes from, to
// delete once its key and host key are in the database.
func (s *Server) fileLinesFor(cur *settings.Effective, id string, fileJSON json.RawMessage) string {
	switch id {
	case "claudecode", "claudeapi", "webhook", "mqtt":
		if cur.Config.Triage.Has(id) {
			return "triage:\n  " + id + ":   # delete this whole block\n"
		}
	}
	var m map[string]any
	if json.Unmarshal(fileJSON, &m) != nil {
		return ""
	}
	out, err := yaml.Marshal(map[string]any{"ai": map[string]any{"targets": []any{m}}})
	if err != nil {
		return ""
	}
	return "# delete this entry from ai.targets:\n" + string(out)
}

// ---- tasks ----

func (s *Server) aiTaskReady(w http.ResponseWriter, task string) bool {
	if !s.configReady(w) {
		return false
	}
	if s.AITasks == nil {
		configError(w, http.StatusServiceUnavailable, "task lists are off", nil)
		return false
	}
	if task != ai.TaskTriage && task != ai.TaskSmartReview {
		configError(w, http.StatusNotFound, "unknown task", nil)
		return false
	}
	return true
}

// GET /api/ai/tasks/{task} answers the saved target list of a task and the
// target types the task accepts.
func (s *Server) aiTaskGet(w http.ResponseWriter, r *http.Request) {
	task := r.PathValue("task")
	if !s.aiTaskReady(w, task) {
		return
	}
	lists, err := s.AITasks.TaskTargets()
	if err != nil {
		configError(w, http.StatusInternalServerError, "the task list could not be read", nil)
		return
	}
	var accepts []string
	for _, t := range ai.Types {
		if ai.TasksAccept(task, t) {
			accepts = append(accepts, t)
		}
	}
	ids, saved := lists[task]
	writeJSON(w, map[string]any{"task": task, "targets": nonNil(ids), "saved": saved, "accepts": accepts})
}

// PUT /api/ai/tasks/{task} saves the ordered target list of a task. A target
// must exist and be of a type the task accepts (smart-review refuses webhook
// and mqtt). The new list takes effect without a restart.
func (s *Server) aiTaskPut(w http.ResponseWriter, r *http.Request) {
	task := r.PathValue("task")
	if !s.aiTaskReady(w, task) {
		return
	}
	var in struct {
		Targets []string `json:"targets"`
	}
	if !decodeConfigBody(w, r, &in) {
		return
	}
	s.Config.Lock()
	defer s.Config.Unlock()
	types := map[string]string{}
	for _, it := range s.Config.Get().Lists[aiTargetsList] {
		if it.Error == "" && (it.Source == "file" || !it.Hidden) {
			types[it.ID] = str(decodeObject(it.Config), "type")
		}
	}
	for _, id := range in.Targets {
		typ, ok := types[id]
		switch {
		case !ok:
			configError(w, http.StatusBadRequest, "no target with id "+jsonQuote(id), nil)
			return
		case !ai.TasksAccept(task, typ):
			configError(w, http.StatusBadRequest, "the "+task+" task does not accept a target of type "+typ+" ("+jsonQuote(id)+")", nil)
			return
		}
	}
	if err := s.AITasks.PutTaskTargets(task, in.Targets, actor.From(r.Context()), configVia); err != nil {
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	// The list is not a setting, so nothing swaps on its own: tell the
	// followers of the task section to read it.
	s.Config.Swap(s.Config.Get(), []string{"ai-tasks"})
	writeJSON(w, map[string]any{"task": task, "targets": nonNil(in.Targets)})
}

func jsonQuote(s string) string { b, _ := json.Marshal(s); return string(b) }
