package auth

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/config"
)

func mustArgon(t *testing.T, pw string) string {
	t.Helper()
	h, err := Hash(pw)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestEnvUsersNames(t *testing.T) {
	a := mustArgon(t, goodPW)
	b := mustBcrypt(t, goodPW)
	users, err := EnvUsers([]string{
		"PATH=/bin",
		"PANOPTICON_BASIC_USER_Zed=" + b,
		"PANOPTICON_BASIC_USER_ALEX=" + a,
		"PANOPTICON_BASIC_USER_triage_2=" + a,
		"PANOPTICON_BASIC_USER_EMPTY=",
		"PANOPTICON_BASIC_USER_BLANK=   ",
		"PANOPTICON_OTHER=x",
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, u := range users {
		names = append(names, u.Name)
	}
	if got := strings.Join(names, ","); got != "alex,triage_2,zed" {
		t.Fatalf("names %q", got)
	}
	if users[0].PasswordHash != a || users[0].PasswordHashEnv != "PANOPTICON_BASIC_USER_ALEX" {
		t.Errorf("user: %+v", users[0])
	}
	if users, err := EnvUsers(nil); err != nil || len(users) != 0 {
		t.Errorf("empty environ: %v %v", users, err)
	}
}

func TestEnvUsersRefusals(t *testing.T) {
	a := mustArgon(t, goodPW)
	secret := "$argon2id$v=19$m=65536,t=3,p=4$SECRETSALT$SECRETKEY!!"
	cases := []struct {
		name    string
		environ []string
		wantVar string
	}{
		{"bad hash", []string{"PANOPTICON_BASIC_USER_ALEX=" + secret}, "PANOPTICON_BASIC_USER_ALEX"},
		{"plain text", []string{"PANOPTICON_BASIC_USER_ALEX=hunter2hunter2"}, "PANOPTICON_BASIC_USER_ALEX"},
		{"bad bcrypt cost", []string{"PANOPTICON_BASIC_USER_ALEX=$2a$40$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyz01234"}, "PANOPTICON_BASIC_USER_ALEX"},
		{"empty name", []string{"PANOPTICON_BASIC_USER_=" + a}, "PANOPTICON_BASIC_USER_"},
		{"colon in name", []string{"PANOPTICON_BASIC_USER_AL:EX=" + a}, "PANOPTICON_BASIC_USER_AL:EX"},
		{"dash in name", []string{"PANOPTICON_BASIC_USER_AL-EX=" + a}, "PANOPTICON_BASIC_USER_AL-EX"},
		{"duplicate", []string{"PANOPTICON_BASIC_USER_ALEX=" + a, "PANOPTICON_BASIC_USER_alex=" + a}, "PANOPTICON_BASIC_USER_alex"},
	}
	for _, c := range cases {
		_, err := EnvUsers(c.environ)
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.wantVar) {
			t.Errorf("%s: error %q lacks %s", c.name, err, c.wantVar)
		}
		for _, kv := range c.environ {
			if _, v, _ := strings.Cut(kv, "="); len(v) > 8 && strings.Contains(err.Error(), v) {
				t.Errorf("%s: error carries the value: %q", c.name, err)
			}
		}
		if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: error carries hash text: %q", c.name, err)
		}
	}
}

func envApp(t *testing.T, environ ...string) http.Handler {
	t.Helper()
	users, err := EnvUsers(environ)
	if err != nil {
		t.Fatal(err)
	}
	_, _, h := formApp(t, func(c *config.Auth) { c.Basic.Users = users })
	return h
}

func TestBasicAuthArgon2idAndBcrypt(t *testing.T) {
	h := envApp(t,
		"PANOPTICON_BASIC_USER_ALEX="+mustArgon(t, goodPW),
		"PANOPTICON_BASIC_USER_OLD="+mustBcrypt(t, goodPW))
	for _, user := range []string{"alex", "old"} {
		if got := basicFrom(h, "192.0.2.70", user, goodPW).StatusCode; got != 200 {
			t.Errorf("%s right password: %d", user, got)
		}
		// the second check is served from the ok cache
		if got := basicFrom(h, "192.0.2.70", user, goodPW).StatusCode; got != 200 {
			t.Errorf("%s cached: %d", user, got)
		}
		if got := basicFrom(h, "192.0.2.71", user, "wrong password here").StatusCode; got != 401 {
			t.Errorf("%s wrong password: %d", user, got)
		}
	}
	if got := basicFrom(h, "192.0.2.72", "ALEX", goodPW).StatusCode; got != 401 {
		t.Errorf("upper-case name: %d", got)
	}
}

func TestBasicUnknownNameArgon2id(t *testing.T) {
	h := envApp(t, "PANOPTICON_BASIC_USER_ALEX="+mustArgon(t, goodPW))
	if got := basicFrom(h, "192.0.2.73", "nobody", goodPW).StatusCode; got != 401 {
		t.Errorf("unknown name: %d", got)
	}
	a, _, _ := formApp(t, func(c *config.Auth) {
		c.Basic.Users = []config.BasicUser{{Name: "alex", PasswordHash: mustArgon(t, goodPW)}}
	})
	if !strings.HasPrefix(string(a.dummy), "$argon2id$") {
		t.Errorf("dummy is not argon2id")
	}
	a.spendDummy("x")
	a.fillCost()
	if got := a.checkBasic("nobody", "x"); got {
		t.Error("unknown name accepted")
	}
}

func TestLogBasicUsersNamesOnly(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	hash := mustArgon(t, goodPW)
	users, err := EnvUsers([]string{"PANOPTICON_BASIC_USER_ALEX=" + hash})
	if err != nil {
		t.Fatal(err)
	}
	LogBasicUsers(log, users)
	out := buf.String()
	if !strings.Contains(out, "alex") || strings.Contains(out, hash) || strings.Contains(out, "argon2id") {
		t.Errorf("log: %s", out)
	}
	LogBasicUsers(nil, users)
}

// The dummy for unknown names follows the most expensive hash present, not
// the first user's: within a kind by its parameters, across kinds by time.
func TestBasicDummyFollowsCostliestHash(t *testing.T) {
	cheapArgon := encodeArgon([]byte("salt-salt-salt-1"), []byte("0123456789abcdef0123456789abcdef"), 8, 1, 1)
	richArgon := encodeArgon([]byte("salt-salt-salt-2"), []byte("0123456789abcdef0123456789abcdef"), 16*1024, 2, 1)
	d, err := newDummy([]config.BasicUser{{Name: "a", PasswordHash: cheapArgon}, {Name: "b", PasswordHash: richArgon}})
	if err != nil {
		t.Fatal(err)
	}
	if a, err := parseArgon(string(d)); err != nil || a.m != 16*1024 || a.t != 2 || a.p != 1 {
		t.Errorf("argon dummy %+v %v", a, err)
	}
	low, _ := bcrypt.GenerateFromPassword([]byte(goodPW), bcrypt.MinCost)
	high, _ := bcrypt.GenerateFromPassword([]byte(goodPW), bcrypt.MinCost+2)
	d, err = newDummy([]config.BasicUser{{Name: "a", PasswordHash: string(low)}, {Name: "b", PasswordHash: string(high)}})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := bcrypt.Cost(d); err != nil || c != bcrypt.MinCost+2 {
		t.Errorf("bcrypt dummy cost %d %v", c, err)
	}
	// A bcrypt hash far slower than a tiny argon2id one wins, whatever the
	// order of the users.
	slow, _ := bcrypt.GenerateFromPassword([]byte(goodPW), 12)
	d, err = newDummy([]config.BasicUser{{Name: "a", PasswordHash: cheapArgon}, {Name: "b", PasswordHash: string(slow)}})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := bcrypt.Cost(d); err != nil || c != 12 {
		t.Errorf("mixed: dummy %q is not the bcrypt one (%v)", strings.SplitN(string(d), "$", 4)[1], err)
	}
}
