package auth

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// Current argon2id parameters (RFC 9106, second recommended set).
const (
	argonMemory  = 64 * 1024 // KiB
	argonTime    = 3
	argonThreads = 4
	argonKeyLen  = 32
	argonSaltLen = 16

	minPasswordLen = 12
	maxPasswordLen = 256
	generatedLen   = 20
)

// argonSem caps concurrent argon2 work at two: each run needs 64 MiB.
var argonSem = make(chan struct{}, 2)

// argonHook, when set, runs inside the semaphore before each argon2 run.
// Tests use it to hold a slot.
var argonHook func()

func argonKey(pw string, salt []byte, t, m uint32, p uint8, n uint32) []byte {
	argonSem <- struct{}{}
	defer func() { <-argonSem }()
	if h := argonHook; h != nil {
		h()
	}
	return argon2.IDKey([]byte(pw), salt, t, m, p, n)
}

func encodeArgon(salt, key []byte, m, t uint32, p uint8) string {
	e := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, m, t, p, e.EncodeToString(salt), e.EncodeToString(key))
}

// Hash returns an argon2id PHC string for pw.
func Hash(pw string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argonKey(pw, salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return encodeArgon(salt, key, argonMemory, argonTime, argonThreads), nil
}

type argonHash struct {
	m, t uint32
	p    uint8
	salt []byte
	key  []byte
}

func parseArgon(h string) (argonHash, error) {
	var a argonHash
	parts := strings.Split(h, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return a, errors.New("not an argon2id hash")
	}
	var v int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return a, errors.New("unsupported argon2 version")
	}
	var p uint32
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &a.m, &a.t, &p); err != nil || p == 0 || p > 255 || a.t == 0 || a.m == 0 {
		return a, errors.New("bad argon2 parameters")
	}
	a.p = uint8(p)
	// A stored hash is trusted input, but a corrupt row must not cost gigabytes.
	if a.m > 1024*1024 || a.t > 100 {
		return a, errors.New("argon2 parameters out of range")
	}
	e := base64.RawStdEncoding
	var err error
	if a.salt, err = e.DecodeString(parts[4]); err != nil || len(a.salt) == 0 {
		return a, errors.New("bad argon2 salt")
	}
	if a.key, err = e.DecodeString(parts[5]); err != nil || len(a.key) == 0 {
		return a, errors.New("bad argon2 key")
	}
	return a, nil
}

// Verify checks pw against an argon2id or bcrypt hash. needsRehash is true
// when the hash is bcrypt or uses parameters other than the current ones;
// the caller should store a fresh Hash after a successful sign-in. A
// malformed hash returns an error; a wrong password returns ok=false, nil.
func Verify(hash, pw string) (ok bool, needsRehash bool, err error) {
	switch {
	case strings.HasPrefix(hash, "$argon2id$"):
		a, err := parseArgon(hash)
		if err != nil {
			return false, false, err
		}
		got := argonKey(pw, a.salt, a.t, a.m, a.p, uint32(len(a.key)))
		if subtle.ConstantTimeCompare(got, a.key) != 1 {
			return false, false, nil
		}
		old := a.m != argonMemory || a.t != argonTime || a.p != argonThreads || len(a.key) != argonKeyLen
		return true, old, nil
	case strings.HasPrefix(hash, "$2"):
		err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw))
		if err == nil {
			return true, true, nil
		}
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return false, false, nil
		}
		return false, false, err
	}
	return false, false, errors.New("unknown hash format")
}

var (
	dummyOnce sync.Once
	dummyHash string
)

// DummyVerify spends the time of a real check against a fixed hash, so an
// unknown user is not faster than a known one.
func DummyVerify() {
	Verify(dummyArgonHash(), "not the password")
}

func dummyArgonHash() string {
	dummyOnce.Do(func() {
		salt := []byte("panopticon-dummy")
		dummyHash = encodeArgon(salt, argonKey("dummy", salt, argonTime, argonMemory, argonThreads, argonKeyLen), argonMemory, argonTime, argonThreads)
	})
	return dummyHash
}

//go:embed common-passwords.txt
var commonRaw []byte

var (
	commonOnce sync.Once
	common     map[string]struct{}
)

func commonSet() map[string]struct{} {
	commonOnce.Do(func() {
		common = map[string]struct{}{}
		sc := bufio.NewScanner(bytes.NewReader(commonRaw))
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			common[strings.ToLower(l)] = struct{}{}
		}
	})
	return common
}

// CheckRules applies the password rules and returns the message to show.
func CheckRules(username, pw string) error {
	n := utf8.RuneCountInString(pw)
	switch {
	case n < minPasswordLen:
		return errors.New("At least 12 characters")
	case n > maxPasswordLen:
		return errors.New("At most 256 characters")
	case username != "" && strings.EqualFold(pw, username):
		return errors.New("Must not be the username")
	}
	if _, bad := commonSet()[strings.ToLower(pw)]; bad {
		return errors.New("Too common")
	}
	return nil
}

// No look-alike characters (0 O 1 l I), so a password read off the screen is typed right.
const generateAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// Generate returns a random 20-character password.
func Generate() string {
	max := big.NewInt(int64(len(generateAlphabet)))
	b := make([]byte, generatedLen)
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(err) // the system random source is gone
		}
		b[i] = generateAlphabet[n.Int64()]
	}
	return string(b)
}
