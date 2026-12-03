package modes

import "github.com/CBelcianu/lastkey/server/internal/rating"

// Battle royale: everyone types the same text and the slowest are cut each
// round, which gives a full finishing order, so OpenSkill's Plackett-Luce
// model fits.
func init() {
	model := rating.DefaultOpenSkill()
	// What players see: a new player is 1500, each point of skill is 60,
	// provisional until sigma < 3 or 10 games. Changing these is safe; stored
	// ratings don't depend on them.
	model.DisplayBase = 1500
	model.DisplayScale = 60
	model.ProvisionalSigma = 3
	model.ProvisionalGames = 10

	rating.Register(rating.Mode{
		ID:              "royale",
		Name:            "Battle royale",
		Model:           model,
		MinRatedPlayers: 2,
	})
}
