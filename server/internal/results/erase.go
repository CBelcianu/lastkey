package results

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// EraseUser removes what identifies userID from saved games, inside tx, the
// transaction that deletes their account: their seats keep the placement,
// disqualification and rating numbers (which other players' rating changes
// depend on), and lose the name. The user ID goes when the users row does
// (ON DELETE SET NULL); their ratings go with it (ON DELETE CASCADE).
//
// The caller must lock the users row FOR UPDATE first. A game being saved
// with this player meanwhile then either commits before the lock (and is
// erased here), or fails its foreign key check and is retried, by which
// time the account is gone and save stores the seat as deleted.
func (r *Recorder) EraseUser(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, "UPDATE game_players SET name = '', account_deleted = true WHERE user_id = $1", userID)
	return err
}

// UserErased is called once the deletion has committed: answers cached
// before it may still show the player, so they are dropped.
func (r *Recorder) UserErased(userID int64) {
	r.cache.clear()
	r.ratings.forgetUser(userID)
}
