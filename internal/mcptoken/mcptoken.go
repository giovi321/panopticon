// Package mcptoken issues and checks the bearer tokens of the MCP server.
// A token is 32 random bytes with the prefix "pnp_"; only its SHA-256 is
// stored. A token grants whatever the MCP tools grant; there are no scopes.
package mcptoken

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

const (
	// Prefix starts every token, so a leaked one is recognisable.
	Prefix = "pnp_"
	// DisplayLen is how many characters of the token are kept for display.
	DisplayLen = 8
	// TouchEvery bounds the last-used writes to one per token per interval.
	TouchEvery = time.Minute
)

var (
	// ErrInvalid is returned for a bad token name.
	ErrInvalid = errors.New("name must be 1 to 64 characters: letters, digits, space, dot, dash and underscore")
	// ErrExists is returned when the name is taken, in any case.
	ErrExists = store.ErrMCPTokenName
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9 ._-]{1,64}$`)

// Store is what the service needs from the database.
type Store interface {
	CreateMCPToken(name, hash, prefix, by string, at time.Time) (store.MCPToken, error)
	MCPTokens() ([]store.MCPToken, error)
	MCPTokenByHash(hash string) (store.MCPToken, bool, error)
	TouchMCPToken(id int64, at time.Time) error
	DeleteMCPToken(id int64) error
}

type Service struct {
	Store Store
	Now   func() time.Time

	mu    sync.Mutex
	touch map[int64]time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Hash returns the hex SHA-256 of a token.
func Hash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// Create makes a token named name. The plain token is returned once.
func (s *Service) Create(name, by string) (store.MCPToken, string, error) {
	name = strings.TrimSpace(name)
	if !nameRe.MatchString(name) {
		return store.MCPToken{}, "", ErrInvalid
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return store.MCPToken{}, "", err
	}
	plain := Prefix + base64.RawURLEncoding.EncodeToString(b)
	t, err := s.Store.CreateMCPToken(name, Hash(plain), plain[:DisplayLen], by, s.now())
	return t, plain, err
}

func (s *Service) List() ([]store.MCPToken, error) { return s.Store.MCPTokens() }

// Delete removes a token; its name can be used again.
func (s *Service) Delete(id int64) error { return s.Store.DeleteMCPToken(id) }

// Authenticate resolves a plain token to its name. Unknown (deleted)
// tokens fail. The last-used time is written at most once per TouchEvery
// per token.
func (s *Service) Authenticate(plain string) (string, bool) {
	if !strings.HasPrefix(plain, Prefix) || len(plain) > 200 {
		return "", false
	}
	h := Hash(plain)
	t, ok, err := s.Store.MCPTokenByHash(h)
	if err != nil || !ok || subtle.ConstantTimeCompare([]byte(t.Hash), []byte(h)) != 1 {
		return "", false
	}
	now := s.now()
	s.mu.Lock()
	if s.touch == nil {
		s.touch = map[int64]time.Time{}
	}
	last, seen := s.touch[t.ID]
	due := !seen || now.Sub(last) >= TouchEvery
	if due {
		s.touch[t.ID] = now
	}
	s.mu.Unlock()
	if due {
		_ = s.Store.TouchMCPToken(t.ID, now)
	}
	return t.Name, true
}
