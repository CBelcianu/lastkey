package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	minUsername        = 3
	maxUsername        = 16
	usernameChangeWait = 30 * 24 * time.Hour
	requestTimeout     = 5 * time.Second
)

// validUsername: 3 to 16 letters, digits, '_' or '-'. Uniqueness ignores
// case, so "Ada" and "ada" can't both exist.
func validUsername(s string) bool {
	if len(s) < minUsername || len(s) > maxUsername {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

type meJSON struct {
	Username      string `json:"username,omitempty"`
	PendingSignup bool   `json:"pendingSignup,omitempty"` // signed in with Google, no username yet
}

// me answers who is signed in: a username, a new player who still has to
// choose one, or 401.
func (a *Accounts) me(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	if c, err := r.Cookie(sessionCookie); err == nil {
		if s, ok := a.lookupSession(ctx, c.Value); ok {
			a.renewSession(ctx, w, c.Value, s)
			writeJSON(w, http.StatusOK, meJSON{Username: s.user.Username})
			return
		}
	}
	var su signupState
	if c, err := r.Cookie(signupCookie); err == nil && a.signer.open("signup", c.Value, &su, a.now()) {
		writeJSON(w, http.StatusOK, meJSON{PendingSignup: true})
		return
	}
	writeError(w, http.StatusUnauthorized, "not signed in")
}

// setUsername finishes signing up a new player, or renames a signed-in one
// (once every 30 days).
func (a *Accounts) setUsername(w http.ResponseWriter, r *http.Request) {
	var body struct{ Username string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil || !validUsername(body.Username) {
		writeError(w, http.StatusBadRequest, "usernames are 3 to 16 letters, digits, _ or -")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	if c, err := r.Cookie(sessionCookie); err == nil {
		if s, ok := a.lookupSession(ctx, c.Value); ok {
			a.rename(ctx, w, s.user, body.Username)
			return
		}
	}
	var su signupState
	if c, err := r.Cookie(signupCookie); err == nil && a.signer.open("signup", c.Value, &su, a.now()) {
		a.signup(ctx, w, su.Sub, body.Username)
		return
	}
	writeError(w, http.StatusUnauthorized, "sign in first")
}

func (a *Accounts) signup(ctx context.Context, w http.ResponseWriter, sub, username string) {
	var id int64
	err := a.pool.QueryRow(ctx, `INSERT INTO users (google_sub, username) VALUES ($1, $2)
		ON CONFLICT (google_sub) DO NOTHING RETURNING id`, sub, username).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		// Signed up meanwhile (another tab): sign in to that account.
		err = a.pool.QueryRow(ctx, "SELECT id, username FROM users WHERE google_sub = $1", sub).Scan(&id, &username)
	}
	switch {
	case usernameTaken(err):
		writeError(w, http.StatusConflict, "that username is taken")
		return
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "sign-in is unavailable right now")
		return
	}
	if err := a.startSession(ctx, w, id); err != nil {
		writeError(w, http.StatusServiceUnavailable, "sign-in is unavailable right now")
		return
	}
	a.clearCookie(w, signupCookie, "/api/me")
	writeJSON(w, http.StatusOK, meJSON{Username: username})
}

func (a *Accounts) rename(ctx context.Context, w http.ResponseWriter, u User, username string) {
	if username == u.Username {
		writeJSON(w, http.StatusOK, meJSON{Username: username})
		return
	}
	tag, err := a.pool.Exec(ctx, `UPDATE users SET username = $2, username_changed_at = $3
		WHERE id = $1 AND (username_changed_at IS NULL OR username_changed_at <= $4)`,
		u.ID, username, a.now(), a.now().Add(-usernameChangeWait))
	switch {
	case usernameTaken(err):
		writeError(w, http.StatusConflict, "that username is taken")
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "could not change the username, try again")
	case tag.RowsAffected() == 0:
		writeError(w, http.StatusForbidden, "you can change your username once every 30 days")
	default:
		a.sessions.forgetUser(u.ID)
		writeJSON(w, http.StatusOK, meJSON{Username: username})
	}
}

func usernameTaken(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "users_username_lower"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
