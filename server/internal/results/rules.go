package results

import (
	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/rating"
)

// Every rule about which games are rated lives in this file
// (docs/accounts-and-ratings.md, section 2).
//
//   - Only quick play counts. Private rooms don't: friends could trade wins.
//   - The mode must be registered with the rating package.
//   - At least the mode's MinRatedPlayers signed-in players, each in the
//     game once. Accounts deleted since the game ended count as guests.
//   - Guests take part at the model's initial rating and are never updated.
//   - Disqualified players and leavers are already placed last or where they
//     left, so they are rated from their placement. Review flags change
//     nothing; they are saved with the game.
//   - A stored rating the model can't read makes the game unrated rather
//     than failing it.

// mayBeRated reports whether res can count, before looking at the database,
// and the mode's rating setup if so.
func mayBeRated(res game.Result) (rating.Mode, bool) {
	mode, ok := rating.Lookup(res.Mode)
	if !ok || !res.Quick {
		return rating.Mode{}, false
	}
	seen := make(map[int64]bool)
	for _, p := range res.Placements {
		if p.UserID == 0 {
			continue
		}
		if seen[p.UserID] {
			return rating.Mode{}, false // one account in two seats: never rate it
		}
		seen[p.UserID] = true
	}
	return mode, len(seen) >= mode.MinRatedPlayers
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
