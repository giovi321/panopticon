package auth

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

func TestHashIsArgon2idPHC(t *testing.T) {
	h, err := Hash("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Fatalf("unexpected hash prefix: %q", h)
	}
	h2, _ := Hash("correct horse battery")
	if h == h2 {
		t.Fatal("two hashes of one password must differ (random salt)")
	}
	ok, rehash, err := Verify(h, "correct horse battery")
	if err != nil || !ok || rehash {
		t.Fatalf("verify own hash: ok=%v rehash=%v err=%v", ok, rehash, err)
	}
	ok, _, err = Verify(h, "wrong password here")
	if err != nil || ok {
		t.Fatalf("wrong password: ok=%v err=%v", ok, err)
	}
}

func TestVerifyBcrypt(t *testing.T) {
	b, err := bcrypt.GenerateFromPassword([]byte("bcrypt password 1"), 4)
	if err != nil {
		t.Fatal(err)
	}
	ok, rehash, err := Verify(string(b), "bcrypt password 1")
	if err != nil || !ok {
		t.Fatalf("bcrypt right password: ok=%v err=%v", ok, err)
	}
	if !rehash {
		t.Fatal("a bcrypt hash should be upgraded")
	}
	ok, _, err = Verify(string(b), "nope")
	if err != nil || ok {
		t.Fatalf("bcrypt wrong password: ok=%v err=%v", ok, err)
	}
}

func TestVerifyMalformed(t *testing.T) {
	for _, h := range []string{"", "plain", "$argon2id$v=19$m=1,t=1,p=1$bad", "$argon2i$v=19$m=65536,t=3,p=4$AAAA$AAAA"} {
		ok, _, err := Verify(h, "whatever")
		if ok || err == nil {
			t.Errorf("hash %q: want error and not ok, got ok=%v err=%v", h, ok, err)
		}
	}
}

func TestNeedsRehashOnOldParams(t *testing.T) {
	salt := make([]byte, 16)
	rand.Read(salt)
	key := argon2.IDKey([]byte("old params password"), salt, 2, 19*1024, 1, 32)
	enc := base64.RawStdEncoding
	h := fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", 19*1024, 2, 1, enc.EncodeToString(salt), enc.EncodeToString(key))
	ok, rehash, err := Verify(h, "old params password")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if !rehash {
		t.Fatal("older parameters must ask for a rehash")
	}
}

func TestRulesTable(t *testing.T) {
	long := strings.Repeat("a1", 128)
	cases := []struct {
		name, user, pw, want string
	}{
		{"ok", "alex", "a fine passphrase", ""},
		{"11 chars", "alex", "elevenchars", "At least 12 characters"},
		{"12 chars", "alex", "twelvechars1", ""},
		{"multibyte counts characters", "alex", "ééééééééééé", "At least 12 characters"},
		{"256 chars", "alex", long, ""},
		{"257 chars", "alex", long + "x", "At most 256 characters"},
		{"username", "alexander.long", "alexander.long", "Must not be the username"},
		{"username other case", "Alexander.Long", "ALEXANDER.long", "Must not be the username"},
		{"common", "alex", "unbelievable", "Too common"},
		{"common other case", "alex", "UnBelievable", "Too common"},
		{"common digits", "alex", "password1234", "Too common"},
		{"common keyboard run", "alex", "QwertyUiop12", "Too common"},
	}
	for _, c := range cases {
		err := CheckRules(c.user, c.pw)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestGenerate(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		p := Generate()
		if len(p) != 20 {
			t.Fatalf("length %d", len(p))
		}
		if seen[p] {
			t.Fatal("duplicate generated password")
		}
		seen[p] = true
		if err := CheckRules("alex", p); err != nil {
			t.Fatalf("generated password fails the rules: %v", err)
		}
	}
}

func TestDummyVerifyRuns(t *testing.T) {
	DummyVerify() // builds the fixed hash, if not built yet
	runs := 0
	argonHook = func() { runs++ }
	defer func() { argonHook = nil }()
	DummyVerify()
	if runs != 1 {
		t.Fatalf("DummyVerify should run exactly one argon2 check, ran %d", runs)
	}
}

func TestSemaphoreTwo(t *testing.T) {
	h, err := Hash("semaphore password")
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{}, 3)
	release := make(chan struct{})
	argonHook = func() {
		entered <- struct{}{}
		<-release
	}
	defer func() { argonHook = nil }()

	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			Verify(h, "semaphore password")
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			t.Fatal("two checks should start")
		}
	}
	select {
	case <-entered:
		t.Fatal("a third check started while two were running")
	case <-time.After(300 * time.Millisecond):
	}
	release <- struct{}{}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the third check should start once one finished")
	}
	close(release)
	wg.Wait()
}
