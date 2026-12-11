package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/mcptoken"
	"github.com/giovi321/panopticon/internal/store"
)

// mcpTokenOut is a token as the API lists it: never the token or its hash.
type mcpTokenOut struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	CreatedAt  string `json:"createdAt"`
	CreatedBy  string `json:"createdBy"`
	LastUsedAt string `json:"lastUsedAt,omitempty"`
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func tokenOut(t store.MCPToken) mcpTokenOut {
	return mcpTokenOut{ID: t.ID, Name: t.Name, Prefix: t.Prefix, CreatedAt: fmtTime(t.CreatedAt), CreatedBy: t.CreatedBy,
		LastUsedAt: fmtTime(t.LastUsedAt)}
}

func (s *Server) noMCPTokens(w http.ResponseWriter) bool {
	if s.MCPTokens == nil {
		writeStatus(w, http.StatusServiceUnavailable, "MCP tokens are off")
		return true
	}
	return false
}

func (s *Server) mcpTokensList(w http.ResponseWriter, r *http.Request) {
	if s.noMCPTokens(w) {
		return
	}
	ts, err := s.MCPTokens.List()
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]mcpTokenOut, 0, len(ts))
	for _, t := range ts {
		out = append(out, tokenOut(t))
	}
	writeJSON(w, out)
}

func (s *Server) mcpTokensCreate(w http.ResponseWriter, r *http.Request) {
	if s.noMCPTokens(w) {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	t, plain, err := s.MCPTokens.Create(in.Name, who(r))
	switch {
	case errors.Is(err, mcptoken.ErrInvalid):
		badRequest(w, err.Error())
		return
	case errors.Is(err, mcptoken.ErrExists):
		writeStatus(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(struct {
		mcpTokenOut
		Token string `json:"token"`
	}{tokenOut(t), plain})
}

func (s *Server) mcpTokensDelete(w http.ResponseWriter, r *http.Request) {
	if s.noMCPTokens(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	err := s.MCPTokens.Delete(id)
	if errors.Is(err, store.ErrMCPTokenNotFound) {
		writeErr(w, errors.Join(engine.ErrNotFound, err))
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mcpWithToken lets an MCP token reach /mcp and nothing else. A request to
// /mcp without a bearer header goes through the normal sign-in. With the
// token service off, /mcp keeps the sign-in alone.
func (s *Server) mcpWithToken(mux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" || s.MCPTokens == nil || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			next.ServeHTTP(w, r)
			return
		}
		name, ok := s.MCPTokens.Authenticate(strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")))
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="panopticon"`)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintln(w, `{"error":"missing, unknown or deleted bearer token"}`)
			return
		}
		mux.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), &auth.User{Name: name, Method: "token"})))
	})
}
