package modes

import "github.com/CBelcianu/lastkey/server/internal/rating"

// Battle royale: everyone types the same text and the slowest are cut each
// round, which gives a full finishing order, so OpenSkill's Plackett-Luce
// model fits.
func init() {
	rating.Register(rating.Mode{
		ID:              "royale",
		Name:            "Battle royale",
		Model:           openSkill(),
		MinRatedPlayers: 2,
		Order:           1,
	})
}
