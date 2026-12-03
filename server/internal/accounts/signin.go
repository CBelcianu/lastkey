package accounts

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"
)

const (
	loginPath    = "/auth/google/login"
	callbackPath = "/auth/google/callback"

	loginCookie  = "lk_login"  // state, nonce and PKCE verifier while at Google
	signupCookie = "lk_signup" // a new player's Google ID until they choose a username
	loginTTL     = 10 * time.Minute
	signupTTL    = 30 * time.Minute
	googleWait   = 10 * time.Second
)

// login sends the player to Google, remembering what to check when they
// come back in a signed cookie that only the callback receives.
func (a *Accounts) login(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), googleWait)
	defer cancel()
	p, err := a.getProvider(ctx)
	if err != nil {
		log.Printf("accounts: sign-in provider: %v", err)
		signinFailed(w, r, "unavailable")
		return
	}
	st := loginState{
		State:    randomToken(),
		Nonce:    randomToken(),
		Verifier: oauth2.GenerateVerifier(),
		Return:   safeReturn(r.URL.Query().Get("return")),
	}
	a.setCookie(w, loginCookie, a.signer.seal("login", st, a.now().Add(loginTTL)), "/auth/google/", loginTTL)
	cfg := a.oauth
	cfg.Endpoint = p.Endpoint()
	http.Redirect(w, r, cfg.AuthCodeURL(st.State, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier)), http.StatusFound)
}

type loginState struct {
	State, Nonce, Verifier, Return string
}

type signupState struct {
	Sub, Return string
}

// callback finishes signing in: it checks Google's answer against the login
// cookie, then signs in a known player, or holds a new one's Google ID
// until they choose a username.
func (a *Accounts) callback(w http.ResponseWriter, r *http.Request) {
	a.clearCookie(w, loginCookie, "/auth/google/")
	var st loginState
	c, err := r.Cookie(loginCookie)
	if err != nil || !a.signer.open("login", c.Value, &st, a.now()) {
		signinFailed(w, r, "expired") // took over 10 minutes, or cookies are blocked
		return
	}
	q := r.URL.Query()
	if q.Get("error") != "" {
		signinFailed(w, r, "cancelled")
		return
	}
	if !equal(q.Get("state"), st.State) {
		signinFailed(w, r, "failed")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), googleWait)
	defer cancel()
	sub, err := a.verify(ctx, q.Get("code"), st)
	if err != nil {
		log.Printf("accounts: sign-in rejected: %v", err)
		signinFailed(w, r, "failed")
		return
	}

	var userID int64
	err = a.pool.QueryRow(ctx, "UPDATE users SET last_seen_at = now() WHERE google_sub = $1 RETURNING id", sub).Scan(&userID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		a.setCookie(w, signupCookie, a.signer.seal("signup", signupState{sub, st.Return}, a.now().Add(signupTTL)), "/api/me", signupTTL)
		http.Redirect(w, r, st.Return, http.StatusFound)
	case err != nil:
		log.Printf("accounts: sign-in: %v", err)
		signinFailed(w, r, "unavailable")
	default:
		if err := a.startSession(ctx, w, userID); err != nil {
			log.Printf("accounts: sign-in: %v", err)
			signinFailed(w, r, "unavailable")
			return
		}
		http.Redirect(w, r, st.Return, http.StatusFound)
	}
}

// verify exchanges the authorization code (proving it with the PKCE
// verifier) and checks the ID token: signature, issuer, audience, expiry and
// nonce. It returns the player's Google account ID.
func (a *Accounts) verify(ctx context.Context, code string, st loginState) (string, error) {
	p, err := a.getProvider(ctx)
	if err != nil {
		return "", err
	}
	cfg := a.oauth
	cfg.Endpoint = p.Endpoint()
	tok, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return "", err
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return "", errors.New("no ID token")
	}
	idt, err := p.Verifier(&oidc.Config{ClientID: a.cfg.GoogleClientID, Now: a.now}).Verify(ctx, raw)
	if err != nil {
		return "", err
	}
	if !equal(idt.Nonce, st.Nonce) {
		return "", errors.New("nonce mismatch")
	}
	if idt.Subject == "" {
		return "", errors.New("no subject")
	}
	return idt.Subject, nil
}

// getProvider fetches the provider's OpenID configuration once, on first
// use; a failed fetch is retried on the next sign-in.
func (a *Accounts) getProvider(ctx context.Context) (*oidc.Provider, error) {
	a.providerMu.Lock()
	defer a.providerMu.Unlock()
	if a.provider == nil {
		p, err := oidc.NewProvider(ctx, a.cfg.Issuer)
		if err != nil {
			return nil, err
		}
		a.provider = p
	}
	return a.provider, nil
}

// signinFailed sends the player home with a reason the client can show.
func signinFailed(w http.ResponseWriter, r *http.Request, reason string) {
	http.Redirect(w, r, "/?signin="+reason, http.StatusFound)
}

// safeReturn keeps the return address on this site: a path, never another
// host (which "//host" or "/\host" would be in a browser).
func safeReturn(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return "/"
	}
	return p
}

// signer seals small values into tamper-proof, expiring cookie values.
// Purpose is mixed into the signature, so a cookie made for one use can't be
// replayed as another.
type signer struct{ key []byte }

type sealed struct {
	Exp int64           `json:"exp"`
	V   json.RawMessage `json:"v"`
}

func (s signer) seal(purpose string, v any, expires time.Time) string {
	inner, _ := json.Marshal(v)
	body, _ := json.Marshal(sealed{Exp: expires.Unix(), V: inner})
	payload := base64.RawURLEncoding.EncodeToString(body)
	return payload + "." + base64.RawURLEncoding.EncodeToString(s.mac(purpose, payload))
}

func (s signer) open(purpose, token string, v any, now time.Time) bool {
	payload, sig, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.mac(purpose, payload)) {
		return false
	}
	body, err := base64.RawURLEncoding.DecodeString(payload)
	var sl sealed
	if err != nil || json.Unmarshal(body, &sl) != nil || now.Unix() >= sl.Exp {
		return false
	}
	return json.Unmarshal(sl.V, v) == nil
}

func (s signer) mac(purpose, payload string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(purpose))
	m.Write([]byte{0})
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// randomToken returns 32 random bytes, URL-safe.
func randomToken() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

func equal(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (a *Accounts) setCookie(w http.ResponseWriter, name, value, path string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: path, MaxAge: int(ttl.Seconds()),
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode,
		// No Domain: host-only, so other sites on the parent domain never see it.
	})
}

func (a *Accounts) clearCookie(w http.ResponseWriter, name, path string) {
	http.SetCookie(w, &http.Cookie{Name: name, Path: path, MaxAge: -1, HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode})
}
