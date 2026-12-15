package auth

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/config"
)

// BasicUserPrefix starts the name of every variable that defines a
// break-glass user: PANOPTICON_BASIC_USER_<NAME>=<password hash>.
const BasicUserPrefix = "PANOPTICON_BASIC_USER_"

const (
	maxBasicNameLen    = 64
	maxBasicBcryptCost = 16
)

// EnvUsers reads the break-glass users from environ (os.Environ form). Each
// variable PANOPTICON_BASIC_USER_<NAME> with a non-empty value is a user whose
// name is the lower-cased <NAME>; the value is an argon2id hash made by Hash,
// or a bcrypt hash. A variable with an empty value is skipped. Users come back
// sorted by name. An error names the variable and never the value.
func EnvUsers(environ []string) ([]config.BasicUser, error) {
	byName := map[string]string{} // user name -> variable that defined it
	var users []config.BasicUser
	for _, kv := range environ {
		k, v, found := strings.Cut(kv, "=")
		if !found || !strings.HasPrefix(k, BasicUserPrefix) {
			continue
		}
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		suffix := strings.TrimPrefix(k, BasicUserPrefix)
		if !validBasicName(suffix) {
			return nil, fmt.Errorf("%s: the user name after %s must be 1 to %d letters, digits or underscores", k, BasicUserPrefix, maxBasicNameLen)
		}
		name := strings.ToLower(suffix)
		if prev, dup := byName[name]; dup {
			return nil, fmt.Errorf("%s and %s name the same user %q", prev, k, name)
		}
		if err := checkBasicHash(v); err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		byName[name] = k
		users = append(users, config.BasicUser{Name: name, PasswordHash: v, PasswordHashEnv: k})
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Name < users[j].Name })
	return users, nil
}

func validBasicName(s string) bool {
	if s == "" || len(s) > maxBasicNameLen {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_':
		default:
			return false
		}
	}
	return true
}

// checkBasicHash accepts an argon2id PHC string or a bcrypt hash. The error
// never carries the hash.
func checkBasicHash(h string) error {
	switch {
	case strings.HasPrefix(h, "$argon2id$"):
		if _, err := parseArgon(h); err != nil {
			return errors.New("the value is not a valid argon2id hash (make one with: panopticon hash-password)")
		}
		return nil
	case strings.HasPrefix(h, "$2a$"), strings.HasPrefix(h, "$2b$"), strings.HasPrefix(h, "$2y$"):
		c, err := bcrypt.Cost([]byte(h))
		if err != nil || c < bcrypt.MinCost || c > maxBasicBcryptCost {
			return errors.New("the value is not a valid bcrypt hash (make an argon2id one with: panopticon hash-password)")
		}
		return nil
	}
	return errors.New("the value is not an argon2id or bcrypt hash (make one with: panopticon hash-password)")
}

// LogBasicUsers logs the break-glass user names, never a hash.
func LogBasicUsers(log *slog.Logger, users []config.BasicUser) {
	if log == nil {
		return
	}
	for _, u := range users {
		log.Info("break-glass user from the environment", "user", u.Name, "variable", u.PasswordHashEnv)
	}
}

// BasicUserVar is the variable that defines the break-glass user name, and
// whether name can form one (1 to 64 letters, digits or underscores).
func BasicUserVar(name string) (string, bool) {
	return BasicUserPrefix + strings.ToUpper(name), validBasicName(name)
}

// newDummy returns a hash for a password nobody knows that costs what the
// most expensive of the users' hashes costs, so a failure for an unknown name
// takes at least as long as a real check. Within a kind the parameters
// decide (argon2id: memory times passes, then fewer lanes; bcrypt: the cost);
// with both kinds present the slower of the two dummies, timed once, is kept.
func newDummy(users []config.BasicUser) ([]byte, error) {
	var argon *argonHash
	bcryptCost := -1
	for _, u := range users {
		h := u.PasswordHash
		switch {
		case strings.HasPrefix(h, "$argon2id$"):
			a, err := parseArgon(h)
			if err != nil {
				continue
			}
			if argon == nil || argonCostlier(a, *argon) {
				argon = &a
			}
		case strings.HasPrefix(h, "$2"):
			if c, err := bcrypt.Cost([]byte(h)); err == nil && c > bcryptCost {
				bcryptCost = c
			}
		}
	}
	var candidates [][]byte
	if argon != nil {
		candidates = append(candidates, []byte(dummyArgonLike(*argon)))
	}
	if bcryptCost >= 0 {
		b, err := bcrypt.GenerateFromPassword([]byte(random()[:32]), bcryptCost)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, b)
	}
	switch len(candidates) {
	case 0:
		return []byte(dummyArgonHash()), nil
	case 1:
		return candidates[0], nil
	}
	var best []byte
	var bestTook time.Duration
	for _, c := range candidates {
		start := time.Now()
		Verify(string(c), "not the password")
		if took := time.Since(start); best == nil || took > bestTook {
			best, bestTook = c, took
		}
	}
	return best, nil
}

// argonCostlier reports whether a takes longer to check than b.
func argonCostlier(a, b argonHash) bool {
	wa, wb := uint64(a.m)*uint64(a.t), uint64(b.m)*uint64(b.t)
	if wa != wb {
		return wa > wb
	}
	if a.p != b.p {
		return a.p < b.p
	}
	return len(a.key) > len(b.key)
}

// dummyArgonLike is an argon2id hash with the parameters of a, for a
// password nobody knows.
func dummyArgonLike(a argonHash) string {
	if a.m == argonMemory && a.t == argonTime && a.p == argonThreads && len(a.key) == argonKeyLen {
		return dummyArgonHash()
	}
	salt := []byte("panopticon-dummy")
	n := uint32(len(a.key))
	return encodeArgon(salt, argonKey(random()[:32], salt, a.t, a.m, a.p, n), a.m, a.t, a.p)
}

// spendDummy runs one check against the dummy hash. An argon2id dummy goes
// through argonKey, so it takes the same two-slot semaphore as a real check.
func (a *Authenticator) spendDummy(pw string) {
	if a.dummy == nil {
		return
	}
	Verify(string(a.dummy), pw)
}
