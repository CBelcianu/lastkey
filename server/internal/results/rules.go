package results

import (
	"fmt"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/rating"
)

// Every rule about which games are rated, and which results count toward
// profile stats, lives in this file (docs/accounts-and-ratings.md, section 2,
// and docs/profile-stats.md, section 1).
//
//   - Only quick play counts. Private rooms don't: friends could trade wins.
//   - The mode must be registered with the rating package.
//   - At least the mode's MinRatedPlayers signed-in players, each in the
//     game once. Accounts deleted since the game ended count as guests.
//   - Where the mode limits it (MaxRepeats), games among the same signed-in
//     players stop being rated after that many in repeatWindow.
//   - Guests take part at the model's initial rating and are never updated.
//   - Disqualified players and leavers are already placed last or where they
//     left, so they are rated from their placement. Review flags change
//     nothing; they are saved with the game.
//   - A stored rating the model can't read makes the game unrated rather
//     than failing it.

const repeatWindow = 24 * time.Hour

// mayBeRated reports whether res can count, before looking at the database,
// and the mode's rating setup if so.
func mayBeRated(res game.Result) (rating.Mode, bool) {
	mode, ok := rating.Lookup(res.Mode)
	if !ok || !res.Quick {
		return rating.Mode{}, false
	}
	n, ok := accountsOnce(res)
	return mode, ok && n >= mode.MinRatedPlayers
}

// accountsOnce counts the signed-in players in res, and reports false if an
// account sits in two seats: such a game never counts.
func accountsOnce(res game.Result) (int, bool) {
	seen := make(map[int64]bool)
	for _, p := range res.Placements {
		if p.UserID == 0 {
			continue
		}
		if seen[p.UserID] {
			return 0, false
		}
		seen[p.UserID] = true
	}
	return len(seen), true
}

// Profile stats:
//
//   - A game counts under its mode's ID, in quick play of a mode registered
//     for ratings, whether or not it was rated. A mode that registers gets
//     stats with no other change.
//   - A practice run counts under practice-<seconds>, if it finished: runs
//     left early or disqualified are never reported.
//   - Only signed-in players' results count, and only while the account
//     exists.
//   - Every round of a game in which the player was disqualified is left
//     out, and so is any round or run with no correct characters.
//   - A round or run flagged for review counts toward the averages but can't
//     set a best.

// statsKind is the game type res's rounds count under, if they count.
func statsKind(res game.Result) (string, bool) {
	_, registered := rating.Lookup(res.Mode)
	_, once := accountsOnce(res)
	return res.Mode, registered && res.Quick && once
}

// countedRounds returns p's rounds that count toward their stats.
func countedRounds(p game.Placement) []game.Speed {
	if p.UserID == 0 || p.Disqualified {
		return nil
	}
	var out []game.Speed
	for _, r := range p.Rounds {
		if r.Correct > 0 {
			out = append(out, r)
		}
	}
	return out
}

// practiceKind is the game type a practice run counts under, if it counts.
func practiceKind(run game.PracticeResult) (string, bool) {
	return practiceKindOf(run.Seconds), run.UserID != 0 && run.Speed.Correct > 0
}

// signedIn returns the user IDs in res, in placement order.
func signedIn(res game.Result) []int64 {
	var ids []int64
	for _, p := range res.Placements {
		if p.UserID != 0 {
			ids = append(ids, p.UserID)
		}
	}
	return ids
}

func practiceKindOf(seconds int) string { return fmt.Sprintf("practice-%d", seconds) }
