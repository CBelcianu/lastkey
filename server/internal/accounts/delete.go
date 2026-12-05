package accounts

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// Eraser removes a deleted account's data that other modules own, such as
// the player's name in saved games.
type Eraser interface {
	// EraseUser runs inside the transaction that deletes the account, after
	// the users row is locked FOR UPDATE and before it is deleted. An error
	// cancels the deletion.
	EraseUser(ctx context.Context, tx pgx.Tx, userID int64) error
	// UserErased runs once the deletion has committed, to drop caches.
	UserErased(userID int64)
}

// deleteAccount deletes the signed-in player's account: the users row,
// and with it (ON DELETE CASCADE) their sessions and ratings, plus whatever
// the Eraser holds. Other game nodes may trust a cached session for up to
// sessionCacheTTL; games played in that window are saved without the
// player's name, as the account no longer exists.
func (a *Accounts) deleteAccount(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "sign in first")
		return
	}
	s, ok := a.lookupSession(ctx, c.Value)
	if !ok {
		writeError(w, http.StatusUnauthorized, "sign in first")
		return
	}
	id := s.user.ID
	err = pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		// Lock first: a game being saved with this player now waits for
		// the deletion and then finds the account gone (see Eraser).
		var found int64
		if err := tx.QueryRow(ctx, "SELECT id FROM users WHERE id = $1 FOR UPDATE", id).Scan(&found); err != nil {
			return err
		}
		if a.cfg.Eraser != nil {
			if err := a.cfg.Eraser.EraseUser(ctx, tx, id); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "DELETE FROM users WHERE id = $1", id)
		return err
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) { // no rows: already deleted
		log.Printf("accounts: deleting account %d: %v", id, err)
		writeError(w, http.StatusServiceUnavailable, "could not delete the account, try again")
		return
	}
	a.sessions.forgetUser(id)
	if a.cfg.Eraser != nil {
		a.cfg.Eraser.UserErased(id)
	}
	a.clearCookie(w, sessionCookie, "/")
	w.WriteHeader(http.StatusNoContent)
}
