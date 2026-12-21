package results

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/rating"
	"github.com/jackc/pgx/v5"
)

// seat is what gets saved for one placement.
type seat struct {
	before, after               []byte // rating states; nil unless rated and signed in
	displayBefore, displayAfter *int
	provisional                 bool // after this game
}

// save writes one game, its rating changes if it is rated, and its players'
// speeds and stats, in one transaction. Saving a game that is already saved does nothing, so a retry
// after a lost commit acknowledgement is harmless.
func (r *Recorder) save(ctx context.Context, res game.Result) (rated bool, err error) {
	var seats []seat
	err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		rated = false // this function may run more than once
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM games WHERE id = $1)", res.GameID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}

		seats = make([]seat, len(res.Placements))
		b := &pgx.Batch{}
		if mode, ok := mayBeRated(res); ok {
			var err error
			if rated, err = r.rate(ctx, tx, res, mode, seats, b); err != nil {
				return err
			}
		}

		b.Queue("INSERT INTO games (id, mode, rated, rounds, ended_at) VALUES ($1, $2, $3, $4, $5)",
			res.GameID, res.Mode, rated, int16(res.Rounds), res.EndedAt)
		for i, p := range res.Placements {
			s := seats[i]
			// A player whose account was deleted since the game is saved
			// the way EraseUser leaves past games: no ID, no name.
			b.Queue(`WITH acct AS (SELECT (SELECT id FROM users WHERE id = $3) AS id)
				INSERT INTO game_players
				(game_id, placement, user_id, name, account_deleted, disqualified, flags,
				 state_before, state_after, display_before, display_after)
				SELECT $1, $2, acct.id,
					CASE WHEN $3 <> 0 AND acct.id IS NULL THEN '' ELSE $4 END,
					$3 <> 0 AND acct.id IS NULL,
					$5, $6, $7, $8, $9, $10
				FROM acct`,
				res.GameID, int16(i+1), p.UserID, p.Name, p.Disqualified, flagsJSON(p),
				jsonOrNull(s.before), jsonOrNull(s.after), s.displayBefore, s.displayAfter)
		}
		queueGameStats(res, b)
		return tx.SendBatch(ctx, b).Close()
	})
	if err == nil && rated {
		// Committed: show the new ratings in lobbies from now on.
		for i, p := range res.Placements {
			if s := seats[i]; s.displayAfter != nil {
				r.ratings.put(ratingKey{p.UserID, res.Mode}, shownRating{display: *s.displayAfter, provisional: s.provisional}, ratingCacheTTL)
			}
		}
	}
	return rated, err
}

// rate locks the signed-in players' ratings for the mode, runs the model,
// and queues the updates on b. It reports false, queuing nothing, if the
// game turns out not to count.
func (r *Recorder) rate(ctx context.Context, tx pgx.Tx, res game.Result, mode rating.Mode, seats []seat, b *pgx.Batch) (bool, error) {
	model := mode.Model
	ids := signedIn(res)
	slices.Sort(ids) // lock rows in one order everywhere, so concurrent saves can't deadlock

	// Players new to the mode start at the initial rating. Accounts deleted
	// since the game get no row and play on as guests.
	initial := model.Initial()
	initialDisplay, initialProvisional := model.Display(initial, 0)
	if _, err := tx.Exec(ctx, `INSERT INTO ratings (user_id, mode, state, score, display, provisional)
		SELECT id, $2, $3, $4, $5, $6 FROM users WHERE id = ANY($1) ORDER BY id
		ON CONFLICT DO NOTHING`,
		ids, mode.ID, []byte(initial), model.Score(initial), initialDisplay, initialProvisional); err != nil {
		return false, err
	}

	type current struct {
		state []byte
		games int
	}
	cur := make(map[int64]current, len(ids))
	rows, err := tx.Query(ctx, `SELECT user_id, state, games FROM ratings
		WHERE mode = $1 AND user_id = ANY($2) ORDER BY user_id FOR UPDATE`, mode.ID, ids)
	if err != nil {
		return false, err
	}
	var id int64
	var c current
	if _, err := pgx.ForEachRow(rows, []any{&id, &c.state, &c.games}, func() error {
		cur[id] = current{slices.Clone(c.state), c.games}
		return nil
	}); err != nil {
		return false, err
	}
	if len(cur) < mode.MinRatedPlayers {
		return false, nil
	}
	if mode.MaxRepeats > 0 {
		n, err := ratedAmong(ctx, tx, mode.ID, slices.Collect(maps.Keys(cur)), res.EndedAt.Add(-repeatWindow))
		if err != nil {
			return false, err
		}
		if n >= mode.MaxRepeats {
			return false, nil
		}
	}

	standings := make([]rating.Standing, len(res.Placements))
	for i, p := range res.Placements {
		st := initial
		if c, ok := cur[p.UserID]; ok {
			st = rating.State(c.state)
		}
		standings[i] = rating.Standing{State: st, Rank: i + 1}
	}
	after, err := model.Update(standings)
	if err != nil {
		r.stats.unratedCorrupt.Add(1)
		return false, nil
	}

	for i, p := range res.Placements {
		c, ok := cur[p.UserID]
		if !ok {
			continue // guest
		}
		dBefore, _ := model.Display(standings[i].State, c.games)
		dAfter, provisional := model.Display(after[i], c.games+1)
		win := 0
		if i == 0 {
			win = 1
		}
		b.Queue(`UPDATE ratings SET state = $3, score = $4, display = $5, provisional = $6,
			games = games + 1, wins = wins + $7, updated_at = now()
			WHERE user_id = $1 AND mode = $2`,
			p.UserID, mode.ID, []byte(after[i]), model.Score(after[i]), dAfter, provisional, win)
		seats[i] = seat{before: c.state, after: after[i], displayBefore: &dBefore, displayAfter: &dAfter, provisional: provisional}
	}
	return true, nil
}

// ratedAmong counts the mode's rated games since a time in which all of ids
// played.
func ratedAmong(ctx context.Context, tx pgx.Tx, mode string, ids []int64, since time.Time) (n int, err error) {
	// Game IDs begin with their time, so the index on (user_id, game_id)
	// finds the recent ones without reading a player's whole history.
	err = tx.QueryRow(ctx, `SELECT count(*) FROM (
			SELECT game_id FROM game_players
			WHERE user_id = ANY($1) AND game_id >= $2
			GROUP BY game_id HAVING count(*) = cardinality($1::bigint[])
		) together JOIN games g ON g.id = together.game_id
		WHERE g.mode = $3 AND g.rated`, ids, game.NewGameID(since), mode).Scan(&n)
	return n, err
}

type flagJSON struct {
	Reason   string `json:"reason"`
	Severity string `json:"severity"`
	Detail   string `json:"detail"`
}

// flagsJSON returns p's anti-cheat flags for the flags column, or nil.
func flagsJSON(p game.Placement) any {
	if len(p.Flags) == 0 {
		return nil
	}
	out := make([]flagJSON, len(p.Flags))
	for i, f := range p.Flags {
		out[i] = flagJSON{f.Reason.String(), f.Severity.String(), f.Detail}
	}
	b, _ := json.Marshal(out) // strings always encode
	return b
}

func jsonOrNull(b []byte) any {
	if b == nil {
		return nil
	}
	return b
}
