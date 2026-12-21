package results

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/jackc/pgx/v5"
)

// totals is what one game or practice run adds to a player's stats for one
// game type and device.
type totals struct {
	userID  int64
	kind    string
	touch   bool
	results int
	wpmSum  int64
	accSum  int64

	// The best result that may set a best, if any: unflagged ones only.
	best     *game.Speed
	bestAt   time.Time
	bestGame *game.GameID

	run *game.GameID // a practice run, added once however often it's saved
}

// add folds one result into t.
func (t *totals) add(s game.Speed) {
	t.results++
	t.wpmSum += int64(s.WPM)
	t.accSum += int64(s.Accuracy)
	if !s.Flagged && (t.best == nil || s.WPM > t.best.WPM) {
		t.best = &s
	}
}

// queueTotals adds t to the player's running totals, keeping the higher
// best, unless the account is gone or t's practice run was added already.
// Rows are locked as the statements run, so callers queue them in
// (user_id, kind, touch) order.
func queueTotals(b *pgx.Batch, t totals) {
	var bestWPM, bestAcc, bestAt, bestGame, run any
	if t.best != nil {
		bestWPM, bestAcc, bestAt = int16(t.best.WPM), int16(t.best.Accuracy), t.bestAt
		if t.bestGame != nil {
			bestGame = *t.bestGame
		}
	}
	if t.run != nil {
		run = *t.run
	}
	b.Queue(`INSERT INTO player_stats AS s (user_id, kind, touch, results, wpm_sum, accuracy_sum,
			best_wpm, best_accuracy, best_at, best_game, last_run)
		SELECT id, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11 FROM users WHERE id = $1
		ON CONFLICT (user_id, kind, touch) DO UPDATE SET
			results = s.results + EXCLUDED.results,
			wpm_sum = s.wpm_sum + EXCLUDED.wpm_sum,
			accuracy_sum = s.accuracy_sum + EXCLUDED.accuracy_sum,
			best_wpm = CASE WHEN EXCLUDED.best_wpm > coalesce(s.best_wpm, -1) THEN EXCLUDED.best_wpm ELSE s.best_wpm END,
			best_accuracy = CASE WHEN EXCLUDED.best_wpm > coalesce(s.best_wpm, -1) THEN EXCLUDED.best_accuracy ELSE s.best_accuracy END,
			best_at = CASE WHEN EXCLUDED.best_wpm > coalesce(s.best_wpm, -1) THEN EXCLUDED.best_at ELSE s.best_at END,
			best_game = CASE WHEN EXCLUDED.best_wpm > coalesce(s.best_wpm, -1) THEN EXCLUDED.best_game ELSE s.best_game END,
			last_run = coalesce(EXCLUDED.last_run, s.last_run)
		WHERE EXCLUDED.last_run IS NULL OR s.last_run IS DISTINCT FROM EXCLUDED.last_run`,
		t.userID, t.kind, t.touch, t.results, t.wpmSum, t.accSum, bestWPM, bestAcc, bestAt, bestGame, run)
}

// queueGameStats queues the rounds of res that count, and what they add to
// each player's totals, on b, which saves the game itself.
func queueGameStats(res game.Result, b *pgx.Batch) {
	kind, ok := statsKind(res)
	if !ok {
		return
	}
	var all []totals
	for i, p := range res.Placements {
		rounds := countedRounds(p)
		if len(rounds) == 0 {
			continue
		}
		t := totals{userID: p.UserID, kind: kind, touch: p.Touch, bestAt: res.EndedAt, bestGame: &res.GameID}
		for _, r := range rounds {
			t.add(r)
			b.Queue(`INSERT INTO round_results (game_id, placement, round, wpm, accuracy, touch, flagged)
				SELECT $1, $2, $3, $4, $5, $6, $7 WHERE EXISTS (SELECT 1 FROM users WHERE id = $8)`,
				res.GameID, int16(i+1), int16(r.Round), int16(r.WPM), int16(r.Accuracy), p.Touch, r.Flagged, p.UserID)
		}
		all = append(all, t)
	}
	// One kind per game, and each account once: user ID order is row order.
	slices.SortFunc(all, func(a, b totals) int { return cmp.Compare(a.userID, b.userID) })
	for _, t := range all {
		queueTotals(b, t)
	}
}

// savePractice adds a finished practice run to its player's totals. Saving
// it again does nothing.
func (r *Recorder) savePractice(ctx context.Context, run game.PracticeResult) error {
	kind, ok := practiceKind(run)
	if !ok {
		return nil
	}
	t := totals{userID: run.UserID, kind: kind, touch: run.Touch, bestAt: run.EndedAt, run: &run.RunID}
	t.add(run.Speed)
	b := &pgx.Batch{}
	queueTotals(b, t)
	return r.pool.SendBatch(ctx, b).Close()
}
