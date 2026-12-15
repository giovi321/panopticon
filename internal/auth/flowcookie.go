package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const (
	// retryCookie marks that the callback already started one automatic new
	// sign-in, so a second consecutive failure shows the error page instead of
	// looping.
	retryCookie = "panopticon_oidc_retry"

	flowKeyMeta   = "oidc_flow_key"
	flowSealedTag = "v1."
	flowAAD       = "panopticon oidc flow v1"
)

// signInFlow is a sign-in in progress. It lives in the flow cookie, sealed, so
// the server keeps nothing: a restart loses no sign-in and the application sets
// no time limit on it. The identity provider decides how long its own login
// and authorization code last.
type signInFlow struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"x"`
}

// flowAEAD returns the cipher that seals flow cookies. Its key is 32 random
// bytes kept in the database (meta row oidc_flow_key), created on first use, so
// it is the same after a restart. The secrets key is not used: it is optional,
// and an instance without it still signs people in. Without a database (basic
// auth only, where no flow is ever sealed) the key lives for the process.
func (a *Authenticator) flowAEAD() (cipher.AEAD, error) {
	a.keyMu.Lock()
	defer a.keyMu.Unlock()
	if a.flowKey != nil {
		return a.flowKey, nil
	}
	var key []byte
	if a.store != nil {
		v, ok, err := a.store.Meta(flowKeyMeta)
		if err != nil {
			return nil, fmt.Errorf("read flow key: %w", err)
		}
		if ok {
			if key, err = base64.RawURLEncoding.DecodeString(v); err != nil || len(key) != 32 {
				return nil, errors.New("flow key in the database is malformed")
			}
		}
	}
	if key == nil {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if a.store != nil {
			if err := a.store.SetMeta(flowKeyMeta, base64.RawURLEncoding.EncodeToString(key)); err != nil {
				return nil, fmt.Errorf("store flow key: %w", err)
			}
		}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	a.flowKey = g
	return g, nil
}

// sealFlow returns the cookie value for f.
func (a *Authenticator) sealFlow(f signInFlow) (string, error) {
	g, err := a.flowAEAD()
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(f)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return flowSealedTag + base64.RawURLEncoding.EncodeToString(g.Seal(nonce, nonce, plain, []byte(flowAAD))), nil
}

// openFlow reads a sealed cookie value. It fails for a value that is not
// sealed, was altered, or was sealed under another key.
func (a *Authenticator) openFlow(v string) (signInFlow, error) {
	var f signInFlow
	raw, ok := strings.CutPrefix(v, flowSealedTag)
	if !ok {
		return f, errors.New("not a sealed flow")
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return f, err
	}
	g, err := a.flowAEAD()
	if err != nil {
		return f, err
	}
	if len(b) < g.NonceSize() {
		return f, errors.New("flow too short")
	}
	plain, err := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], []byte(flowAAD))
	if err != nil {
		return f, errors.New("flow does not authenticate")
	}
	if err := json.Unmarshal(plain, &f); err != nil {
		return f, err
	}
	return f, nil
}

// setFlowCookie sets the flow cookie. It has no MaxAge or Expires: the browser
// drops it when it closes, and the application sets no limit of its own.
func (a *Authenticator) setFlowCookie(w http.ResponseWriter, r *http.Request, v string) {
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: v, Path: "/",
		HttpOnly: true, Secure: a.secure(r), SameSite: http.SameSiteLaxMode})
}

func (a *Authenticator) clearCookie(w http.ResponseWriter, r *http.Request, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: a.secure(r), SameSite: http.SameSiteLaxMode})
}

// restartSignIn answers a callback that does not belong to a valid sign-in in
// this browser (no cookie, altered cookie, state that does not match, a second
// tab that overwrote the cookie). The first time it sends the browser to a new
// sign-in, once; the marker cookie makes a second consecutive failure show the
// error page.
func (a *Authenticator) restartSignIn(w http.ResponseWriter, r *http.Request, next string) {
	if _, err := r.Cookie(retryCookie); err == nil {
		a.clearCookie(w, r, retryCookie)
		a.page(w, http.StatusBadRequest, "Sign-in failed", "Sign-in could not be completed, start again", `<p><a href="/auth/login">Start again</a></p>`)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: retryCookie, Value: "1", Path: "/",
		HttpOnly: true, Secure: a.secure(r), SameSite: http.SameSiteLaxMode})
	dest := "/auth/login?retry=1"
	if next = safeNext(next); next != "/" {
		dest += "&next=" + url.QueryEscape(next)
	}
	http.Redirect(w, r, dest, http.StatusFound)
}
