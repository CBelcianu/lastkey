package accounts

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	sessionCookie   = "lk_session"
	sessionTTL      = 30 * 24 * time.Hour
	renewWhenLeft   = 15 * 24 * time.Hour // renew on use, at most about twice a month
	identifyTimeout = 2 * time.Second

	// A validated session is trusted from memory for this long, so a busy
	// server doesn't ask the database on every connection. A logout on
	// another game node takes up to this long to reach this one.
	sessionCacheTTL = 5 * time.Minute
	missCacheTTL    = time.Minute // unknown tokens, so junk cookies can't hammer the database
	maxCachedTokens = 10_000
)

type session struct {
	user    User
	expires time.Time
}

// startSession creates a session for userID and sets its cookie. The
// database keeps only a SHA-256 of the token, so a leaked database doesn't
// leak sessions. The player's expired sessions are deleted at the same
// time: nothing runs on a timer (the database may be asleep), so this is
// when they go.
func (a *Accounts) startSession(ctx context.Context, w http.ResponseWriter, userID int64) error {
	token := randomToken()
	hash := sha256.Sum256([]byte(token))
	now := a.now()
	b := &pgx.Batch{}
	b.Queue("DELETE FROM sessions WHERE user_id = $1 AND expires_at <= $2", userID, now)
	b.Queue("INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)", hash[:], userID, now.Add(sessionTTL))
	if err := a.pool.SendBatch(ctx, b).Close(); err != nil {
		return err
	}
	a.setCookie(w, sessionCookie, token, "/", sessionTTL)
	return nil
}

// lookupSession finds the live session for token. A database error reads
// as no session, and isn't cached, so it heals as soon as the database does.
func (a *Accounts) lookupSession(ctx context.Context, token string) (session, bool) {
	hash := sha256.Sum256([]byte(token))
	now := a.now()
	if s, found, ok := a.sessions.get(hash, now); ok {
		return s, found && now.Before(s.expires)
	}
	var s session
	err := a.pool.QueryRow(ctx, `SELECT u.id, u.username, s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > $2`, hash[:], now).
		Scan(&s.user.ID, &s.user.Username, &s.expires)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		a.sessions.put(hash, session{}, false, now.Add(missCacheTTL))
		return session{}, false
	case err != nil:
		return session{}, false
	}
	a.sessions.put(hash, s, true, now.Add(sessionCacheTTL))
	return s, true
}

// renewSession pushes a session's expiry 30 days out once it is half used,
// and resends the cookie with the new lifetime.
func (a *Accounts) renewSession(ctx context.Context, w http.ResponseWriter, token string, s session) {
	now := a.now()
	if s.expires.Sub(now) > renewWhenLeft {
		return
	}
	hash := sha256.Sum256([]byte(token))
	s.expires = now.Add(sessionTTL)
	if _, err := a.pool.Exec(ctx, "UPDATE sessions SET expires_at = $2 WHERE token_hash = $1", hash[:], s.expires); err != nil {
		return // try again next time
	}
	a.sessions.put(hash, s, true, now.Add(sessionCacheTTL))
	a.setCookie(w, sessionCookie, token, "/", sessionTTL)
}

func (a *Accounts) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		hash := sha256.Sum256([]byte(c.Value))
		a.sessions.forget(hash)
		if _, err := a.pool.Exec(r.Context(), "DELETE FROM sessions WHERE token_hash = $1", hash[:]); err != nil {
			writeError(w, http.StatusServiceUnavailable, "could not sign out, try again")
			return
		}
	}
	a.clearCookie(w, sessionCookie, "/")
	w.WriteHeader(http.StatusNoContent)
}

// sessionCache remembers recent lookups, found or not.
type sessionCache struct {
	mu      sync.Mutex
	entries map[[32]byte]cachedSession
}

type cachedSession struct {
	s     session
	found bool
	until time.Time
}

func newSessionCache() *sessionCache {
	return &sessionCache{entries: make(map[[32]byte]cachedSession)}
}

// get returns a cached lookup; ok is false if there is none or it is stale.
func (c *sessionCache) get(hash [32]byte, now time.Time) (s session, found, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[hash]
	if !ok || !now.Before(e.until) {
		return session{}, false, false
	}
	return e.s, e.found, true
}

func (c *sessionCache) put(hash [32]byte, s session, found bool, until time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCachedTokens {
		clear(c.entries) // simplest bound; the database answers the next ones
	}
	c.entries[hash] = cachedSession{s, found, until}
}

func (c *sessionCache) forget(hash [32]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, hash)
}

// forgetUser drops a user's cached sessions, after their username changes.
func (c *sessionCache) forgetUser(id int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.entries {
		if e.s.user.ID == id {
			delete(c.entries, k)
		}
	}
}
