package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/integrations"
)

// integrationRoutes adds /api/integrations. Without a manager every route
// answers 404.
func (s *Server) integrationRoutes(mux *http.ServeMux) {
	if s.Integrations == nil {
		return
	}
	mux.HandleFunc("GET /api/integrations/types", s.intTypes)
	mux.HandleFunc("GET /api/integrations/secret-refs", s.intSecretRefs)
	mux.HandleFunc("PUT /api/integration-secrets/{name}", s.intSecretPut)
	mux.HandleFunc("GET /api/integration-secrets/{name}", s.intSecretExists)
	mux.HandleFunc("GET /api/integrations/export", s.intExport)
	mux.HandleFunc("POST /api/integrations/test", s.intTestUnsaved)
	mux.HandleFunc("POST /api/integrations/catalog", s.intCatalog)
	mux.HandleFunc("GET /api/integrations", s.intList)
	mux.HandleFunc("POST /api/integrations", s.intCreate)
	mux.HandleFunc("GET /api/integrations/{id}", s.intGet)
	mux.HandleFunc("PATCH /api/integrations/{id}", s.intPatch)
	mux.HandleFunc("DELETE /api/integrations/{id}", s.intDelete)
	mux.HandleFunc("POST /api/integrations/{id}/test", s.intTestSaved)
	mux.HandleFunc("POST /api/integrations/{id}/reload", s.intReload)
	mux.HandleFunc("GET /api/integrations/{id}/discovered", s.intDiscovered)
	mux.HandleFunc("POST /api/integrations/{id}/bindings", s.intDecide)
	mux.HandleFunc("POST /api/integrations/{id}/push", s.intPush)
	mux.HandleFunc("POST /api/integrations/{id}/webhook", s.intWebhook)
	mux.HandleFunc("GET /api/integrations/{id}/receipts", s.intReceipts)
}

func intErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, integrations.ErrUnauthorized):
		code = http.StatusUnauthorized
	case errors.Is(err, integrations.ErrBadBody), errors.Is(err, integrations.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, integrations.ErrForbidden):
		code = http.StatusForbidden
	case errors.Is(err, integrations.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, integrations.ErrConflict):
		code = http.StatusConflict
	case errors.Is(err, integrations.ErrRateLimited):
		code = http.StatusTooManyRequests
	case errors.Is(err, integrations.ErrUnreachable):
		code = http.StatusBadGateway
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// changedBy names the signed-in user for the change log.
func changedBy(r *http.Request) string {
	if u := who(r); u != "" {
		return u
	}
	return "anonymous"
}

// testKey is what "Test connection" is rate-limited by: the user, or the
// client address without auth.
func testKey(r *http.Request) string {
	if u := auth.UserFrom(r.Context()); u != nil && u.Name != "" {
		return "user:" + u.Name
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return "addr:" + host
}

// decodeInt reads a JSON body with numbers as float64, the way the
// schema checks expect them.
func decodeInt(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		badRequest(w, "body: "+err.Error())
		return false
	}
	return true
}

type typesAnswer struct {
	Types []integrations.TypeInfo `json:"types"`
}

func (s *Server) intTypes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, typesAnswer{Types: s.Integrations.TypeInfos()})
}

type secretRefsAnswer struct {
	// SecretsDir says whether file: references can be used.
	SecretsDir bool `json:"secretsDir"`
	// Sealed says whether keys can be stored sealed in the database
	// (PANOPTICON_SECRETS_KEY is set).
	Sealed    bool                    `json:"sealed"`
	EnvPrefix string                  `json:"envPrefix"`
	Refs      []integrations.RefState `json:"refs"`
}

func (s *Server) intSecretRefs(w http.ResponseWriter, r *http.Request) {
	refs := s.Integrations.SecretRefs()
	if refs == nil {
		refs = []integrations.RefState{}
	}
	writeJSON(w, secretRefsAnswer{SecretsDir: s.Integrations.SecretsDirSet(), Sealed: s.Integrations.SealedOn(), EnvPrefix: integrations.EnvPrefix, Refs: refs})
}

// requireAdmin refuses a request that came in with an MCP bearer token.
// Bearer tokens are accepted on /mcp only, so this is a second lock.
func requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if u := auth.UserFrom(r.Context()); u != nil && u.Method == "token" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]string{"error": "an MCP token cannot store keys; sign in as a user"})
		return false
	}
	return true
}

type secretPutBody struct {
	Value string `json:"value"`
	// Store is "file" (the default) or "sealed".
	Store string `json:"store"`
}

type secretPutAnswer struct {
	Ref string `json:"ref"`
}

// intSecretPut stores a pasted key. The value is never logged, echoed or
// returned; the answer is the reference only.
func (s *Server) intSecretPut(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	var b secretPutBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 80<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			badRequest(w, "the key is larger than 64 KiB")
			return
		}
		badRequest(w, "body must be {\"value\": \"...\", \"store\": \"file\" or \"sealed\"}")
		return
	}
	ref, err := s.Integrations.StoreSecret(r.PathValue("name"), b.Value, b.Store, changedBy(r))
	if err != nil {
		intErr(w, err)
		return
	}
	writeJSON(w, secretPutAnswer{Ref: ref})
}

type secretExistsAnswer struct {
	Ref    string `json:"ref"`
	Stored bool   `json:"stored"`
}

// intSecretExists says whether the named file holds a key. Never the key.
func (s *Server) intSecretExists(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	name := r.PathValue("name")
	switch r.URL.Query().Get("store") {
	case "", integrations.StoreFile:
	case integrations.StoreSealed:
		if !integrations.ValidSealedName(name) {
			badRequest(w, "not a valid stored secret name")
			return
		}
		writeJSON(w, secretExistsAnswer{Ref: "secret:" + name, Stored: s.Integrations.SealedSecretExists(name)})
		return
	default:
		badRequest(w, "store: file or sealed")
		return
	}
	if !integrations.ValidFileName(name) {
		badRequest(w, "not a valid secret file name")
		return
	}
	writeJSON(w, secretExistsAnswer{Ref: "file:" + name, Stored: s.Integrations.SecretFileExists(name)})
}

func (s *Server) intExport(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	b, err := s.Integrations.ExportYAML(id)
	if err != nil {
		intErr(w, err)
		return
	}
	// The full export carries the map node bindings too, as a map.bindings
	// block next to integrations.instances.
	if id == "" && s.Bindings != nil {
		mb, err := s.Bindings.ExportYAML()
		if err != nil {
			bindErr(w, err)
			return
		}
		b = append(b, mb...)
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="integrations.yaml"`)
	w.Write(b)
}

// seesSecretRefs reports whether the caller may see the secret references
// in an instance's config: an admin, or a request without an identity, which
// the sign-in and role layers already let through.
func seesSecretRefs(r *http.Request) bool {
	p, ok := principalOf(r)
	return !ok || p.Role == "admin"
}

func (s *Server) intList(w http.ResponseWriter, r *http.Request) {
	list := s.Integrations.List()
	if !seesSecretRefs(r) {
		for i := range list {
			list[i] = list[i].WithoutSecretRefs()
		}
	}
	writeJSON(w, list)
}

func (s *Server) intGet(w http.ResponseWriter, r *http.Request) {
	v, err := s.Integrations.Get(r.PathValue("id"))
	if err != nil {
		intErr(w, err)
		return
	}
	if !seesSecretRefs(r) {
		v = v.WithoutSecretRefs()
	}
	writeJSON(w, v)
}

func (s *Server) intCreate(w http.ResponseWriter, r *http.Request) {
	var in integrations.Input
	if !decodeInt(w, r, &in) {
		return
	}
	v, err := s.Integrations.Create(in, changedBy(r))
	if err != nil {
		intErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	writeJSONBody(w, v)
}

func (s *Server) intPatch(w http.ResponseWriter, r *http.Request) {
	var p integrations.Patch
	if !decodeInt(w, r, &p) {
		return
	}
	v, err := s.Integrations.Update(r.PathValue("id"), p, changedBy(r))
	if err != nil {
		intErr(w, err)
		return
	}
	writeJSON(w, v)
}

func (s *Server) intDelete(w http.ResponseWriter, r *http.Request) {
	nodes := r.URL.Query().Get("nodes")
	if nodes != "" && nodes != "keep" && nodes != "forget" {
		badRequest(w, "nodes: keep or forget")
		return
	}
	if err := s.Integrations.Delete(r.PathValue("id"), nodes == "forget", changedBy(r)); err != nil {
		intErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) intTestUnsaved(w http.ResponseWriter, r *http.Request) {
	var in integrations.Input
	if !decodeInt(w, r, &in) {
		return
	}
	res, err := s.Integrations.Test(r.Context(), in, testKey(r))
	if err != nil {
		intErr(w, err)
		return
	}
	writeJSON(w, res)
}

// intCatalog asks a source what it offers, for the entity picker. The body
// is the same as a test's: a type and config, or an id and a patch.
func (s *Server) intCatalog(w http.ResponseWriter, r *http.Request) {
	var in integrations.Input
	if !decodeInt(w, r, &in) {
		return
	}
	res, err := s.Integrations.Catalog(r.Context(), in, testKey(r))
	if err != nil {
		intErr(w, err)
		return
	}
	writeJSON(w, res)
}

func (s *Server) intTestSaved(w http.ResponseWriter, r *http.Request) {
	res, err := s.Integrations.TestSaved(r.Context(), r.PathValue("id"), testKey(r))
	if err != nil {
		intErr(w, err)
		return
	}
	writeJSON(w, res)
}

func (s *Server) intReload(w http.ResponseWriter, r *http.Request) {
	v, err := s.Integrations.Reload(r.PathValue("id"), changedBy(r))
	if err != nil {
		intErr(w, err)
		return
	}
	writeJSON(w, v)
}

func (s *Server) intDiscovered(w http.ResponseWriter, r *http.Request) {
	list, err := s.Integrations.Bindings(r.PathValue("id"))
	if err != nil {
		intErr(w, err)
		return
	}
	writeJSON(w, list)
}

type decisions struct {
	Decisions []integrations.Decision `json:"decisions"`
}

func (s *Server) intDecide(w http.ResponseWriter, r *http.Request) {
	var d decisions
	if !decodeInt(w, r, &d) {
		return
	}
	if len(d.Decisions) == 0 || len(d.Decisions) > integrations.MaxDecisions {
		badRequest(w, fmt.Sprintf("decisions: 1 to %d", integrations.MaxDecisions))
		return
	}
	list, err := s.Integrations.Decide(r.PathValue("id"), d.Decisions, changedBy(r))
	if err != nil {
		intErr(w, err)
		return
	}
	writeJSON(w, list)
}

// intReceipts is GET /api/integrations/{id}/receipts: the last pushes a push
// instance received, newest first.
func (s *Server) intReceipts(w http.ResponseWriter, r *http.Request) {
	list, err := s.Integrations.Receipts(r.PathValue("id"))
	if err != nil {
		intErr(w, err)
		return
	}
	writeJSON(w, list)
}

// maxPushBody caps a push payload.
const maxPushBody = 4 << 20

// intPush is POST /api/integrations/{id}/push: the push contract for
// out-of-process integrations. Only the bearer token of an ingest sender
// reaches it, and only the sender the instance names.
func (s *Server) intPush(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	if u == nil || u.Method != "token" || !strings.HasPrefix(u.Name, "sender:") {
		w.Header().Set("WWW-Authenticate", `Bearer realm="panopticon"`)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "push needs the bearer token of an ingest sender"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPushBody))
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		json.NewEncoder(w).Encode(map[string]string{"error": "body larger than 4 MiB"})
		return
	}
	res, err := s.Integrations.Push(r.PathValue("id"), strings.TrimPrefix(u.Name, "sender:"), body)
	if err != nil {
		intErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(res)
}

// webhookReadTimeout is how long a webhook post may take to send its body.
var webhookReadTimeout = 10 * time.Second

// maxWebhookBody caps a webhook post.
const maxWebhookBody = 1 << 20

// intWebhook is POST /api/integrations/{id}/webhook: scripts post JSON and
// prove themselves with the instance's own secret, so it needs no sign-in.
// A 401 carries no WWW-Authenticate header: there is no realm to offer.
func (s *Server) intWebhook(w http.ResponseWriter, r *http.Request) {
	release, err := s.Integrations.AllowWebhook(r.PathValue("id"), r.Header)
	if err != nil {
		if errors.Is(err, integrations.ErrRateLimited) {
			w.Header().Set("Retry-After", "1")
		}
		intErr(w, err)
		return
	}
	defer release()
	// The slot is held while the body is read, so a slow sender must not keep it.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(webhookReadTimeout))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		code, msg := http.StatusBadRequest, "body could not be read"
		if errors.As(err, &tooBig) {
			code, msg = http.StatusRequestEntityTooLarge, "body larger than 1 MiB"
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"error": msg})
		return
	}
	res, err := s.Integrations.Webhook(r.PathValue("id"), r.Header, body)
	if err != nil {
		intErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(res)
}
