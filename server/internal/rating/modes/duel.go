package modes

import "github.com/CBelcianu/lastkey/server/internal/rating"

// 1v1: OpenSkill also covers two players. Two accounts can easily meet on
// purpose here, so only their first few matches a day are rated.
func init() {
	rating.Register(rating.Mode{
		ID:              "duel",
		Name:            "1v1",
		Model:           openSkill(),
		MinRatedPlayers: 2,
		MaxRepeats:      5,
		Order:           2,
	})
}
