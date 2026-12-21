package results

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/rating"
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

// statJSON is one game type and device on a profile.
type statJSON struct {
	Kind     string    `json:"kind"`     // a mode ID or practice-<seconds>
	Name     string    `json:"name"`     // "Battle royale", "Practice 30s"
	Practice bool      `json:"practice"` // results are practice runs, not rounds
	Touch    bool      `json:"touch"`
	Results  int       `json:"results"`
	Average  int       `json:"average"`  // WPM
	Accuracy int       `json:"accuracy"` // average, per 10,000
	Best     *bestJSON `json:"best,omitempty"`
}

type bestJSON struct {
	WPM      int       `json:"wpm"`
	Accuracy int       `json:"accuracy"` // per 10,000
	At       time.Time `json:"at"`
	Game     string    `json:"game,omitempty"` // the game, for a best set in a match
}

// statsOf reads a player's totals for their profile: rated modes first, then
// practice by length, keyboard before touch screen.
func statsOf(ctx context.Context, q pgxQuerier, userID int64) ([]statJSON, error) {
	rows, err := q.Query(ctx, `SELECT kind, touch, results, wpm_sum, accuracy_sum,
			best_wpm, best_accuracy, best_at, best_game
		FROM player_stats WHERE user_id = $1 AND results > 0`, userID)
	if err != nil {
		return nil, err
	}
	out := []statJSON{}
	var (
		s              statJSON
		wpmSum, accSum int64
		bestWPM, acc   *int
		at             *time.Time
		gameID         *game.GameID
	)
	_, err = pgx.ForEachRow(rows, []any{&s.Kind, &s.Touch, &s.Results, &wpmSum, &accSum, &bestWPM, &acc, &at, &gameID}, func() error {
		s.Name, s.Practice = kindName(s.Kind)
		s.Average = int((wpmSum + int64(s.Results)/2) / int64(s.Results))
		s.Accuracy = int((accSum + int64(s.Results)/2) / int64(s.Results))
		s.Best = nil
		if bestWPM != nil && acc != nil && at != nil {
			s.Best = &bestJSON{WPM: *bestWPM, Accuracy: *acc, At: *at}
			if gameID != nil {
				s.Best.Game = gameID.String()
			}
		}
		out = append(out, s)
		return nil
	})
	slices.SortStableFunc(out, func(a, b statJSON) int {
		return cmp.Or(cmp.Compare(kindOrder(a.Kind), kindOrder(b.Kind)), cmp.Compare(a.Kind, b.Kind), cmpBool(a.Touch, b.Touch))
	})
	return out, err
}

type pgxQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// kindName is how a game type shows on a profile, and whether its results
// are practice runs.
func kindName(kind string) (string, bool) {
	if m, ok := rating.Lookup(kind); ok {
		return m.Name, false
	}
	if s, ok := strings.CutPrefix(kind, "practice-"); ok {
		return "Practice " + s + "s", true
	}
	return kind, false
}

// kindOrder places rated modes first, in their order, then practice lengths,
// then anything no longer offered.
func kindOrder(kind string) int {
	modes := rating.All()
	if i := slices.IndexFunc(modes, func(m rating.Mode) bool { return m.ID == kind }); i >= 0 {
		return i
	}
	for i, s := range game.PracticeLengths {
		if kind == practiceKindOf(s) {
			return len(modes) + i
		}
	}
	return math.MaxInt
}

func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	default:
		return -1
	}
}
