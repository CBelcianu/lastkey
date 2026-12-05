// Package accounts signs players in with Google and keeps them signed in.
//
// It owns the users and sessions tables and everything about identity:
// the OpenID Connect flow, session cookies, usernames. The rest of the
// server asks one question, Identify, which never fails: anyone it can't
// identify, for whatever reason (signed out, expired, database down), is a
// guest.
//
// Privacy: only Google's account ID (sub) is stored. Sign-in asks for the
// openid scope alone, so Google doesn't even send an email or a name.
// Players choose a public username instead.
package accounts

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"
)

// User is a signed-in player, or a guest (the zero User).
type User struct {
	ID       int64
	Username string
}

// SignedIn reports whether u is a signed-in player rather than a guest.
func (u User) SignedIn() bool { return u.ID != 0 }

// Config sets up sign-in.
type Config struct {
	// PublicURL is where players reach the game, such as
	// https://lastkeygame.com. Google redirects back to
	// PublicURL/auth/google/callback, which must be registered with the
	// OAuth client. Cookies are marked Secure when it is https.
	PublicURL string

	GoogleClientID     string
	GoogleClientSecret string

	// SessionKey signs the short-lived cookies that carry sign-in state.
	// At least 32 random bytes; changing it only cancels sign-ins in
	// progress.
	SessionKey []byte

	// Issuer is the OpenID provider. Empty means Google; tests use a fake.
	Issuer string

	// Eraser, if set, removes a deleted account's data that other modules
	// hold (saved games).
	Eraser Eraser
}

const googleIssuer = "https://accounts.google.com"

// Accounts handles sign-in, sessions and usernames.
type Accounts struct {
	pool   *pgxpool.Pool
	cfg    Config
	secure bool // cookies only over HTTPS
	oauth  oauth2.Config
	signer signer

	providerMu sync.Mutex
	provider   *oidc.Provider // discovered on first sign-in

	sessions *sessionCache
	now      func() time.Time
}

// New sets up sign-in on pool, whose schema db.Open has brought up to date.
// It only checks cfg; nothing is fetched from Google until someone signs
// in, so a slow or unreachable Google never delays startup.
func New(pool *pgxpool.Pool, cfg Config) (*Accounts, error) {
	if cfg.Issuer == "" {
		cfg.Issuer = googleIssuer
	}
	u, err := url.Parse(cfg.PublicURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("accounts: PublicURL must look like https://example.com")
	}
	if cfg.GoogleClientID == "" || cfg.GoogleClientSecret == "" {
		return nil, errors.New("accounts: Google client ID and secret are required")
	}
	if len(cfg.SessionKey) < 32 {
		return nil, errors.New("accounts: SessionKey must be at least 32 bytes")
	}
	base := strings.TrimSuffix(cfg.PublicURL, "/")
	return &Accounts{
		pool:   pool,
		cfg:    cfg,
		secure: u.Scheme == "https",
		oauth: oauth2.Config{
			ClientID:     cfg.GoogleClientID,
			ClientSecret: cfg.GoogleClientSecret,
			RedirectURL:  base + callbackPath,
			Scopes:       []string{oidc.ScopeOpenID},
		},
		signer:   signer{key: cfg.SessionKey},
		sessions: newSessionCache(),
		now:      time.Now,
	}, nil
}

// Handler serves sign-in and the signed-in player's own account:
//
//	GET    /auth/google/login?return=/path   start signing in with Google
//	GET    /auth/google/callback             Google sends the player back here
//	POST   /auth/logout                      end the session
//	GET    /api/me                           who is signed in
//	POST   /api/me/username                  choose or change the username
//	DELETE /api/me                           delete the account
//
// Mount it for /auth/, /api/me and /api/me/.
func (a *Accounts) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+loginPath, a.login)
	mux.HandleFunc("GET "+callbackPath, a.callback)
	mux.HandleFunc("POST /auth/logout", sameOrigin(a.logout))
	mux.HandleFunc("GET /api/me", a.me)
	mux.HandleFunc("POST /api/me/username", sameOrigin(a.setUsername))
	mux.HandleFunc("DELETE /api/me", sameOrigin(a.deleteAccount))
	return mux
}

// Identify returns the player making r, from their session cookie. It never
// fails: no cookie, an unknown or expired session, or a database that
// doesn't answer quickly all mean a guest.
func (a *Accounts) Identify(r *http.Request) User {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return User{}
	}
	ctx, cancel := context.WithTimeout(r.Context(), identifyTimeout)
	defer cancel()
	s, ok := a.lookupSession(ctx, c.Value)
	if !ok {
		return User{}
	}
	return s.user
}

// sameOrigin rejects requests that change state unless they come from a
// page on this site, on top of SameSite cookies, to block cross-site
// request forgery.
func sameOrigin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin, err := url.Parse(r.Header.Get("Origin"))
		if err != nil || origin.Host == "" || origin.Host != r.Host {
			writeError(w, http.StatusForbidden, "cross-site request refused")
			return
		}
		h(w, r)
	}
}
