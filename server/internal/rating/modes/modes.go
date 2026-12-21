// Package modes registers the game modes the rating system knows about.
// Import it for its side effect wherever ratings are used:
//
//	import _ "github.com/CBelcianu/lastkey/server/internal/rating/modes"
//
// A new mode is a new file here with one rating.Register call. Its ID is
// stored in the database, so never rename one.
package modes

import "github.com/CBelcianu/lastkey/server/internal/rating"

// openSkill is the OpenSkill model with the display the modes here share: a
// new player is 1500, each point of skill is 60, provisional until sigma < 3
// or 10 games. Changing these is safe; stored ratings don't depend on them.
func openSkill() rating.Model {
	model := rating.DefaultOpenSkill()
	model.DisplayBase = 1500
	model.DisplayScale = 60
	model.ProvisionalSigma = 3
	model.ProvisionalGames = 10
	return model
}
