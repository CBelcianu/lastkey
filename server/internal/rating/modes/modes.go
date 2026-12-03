// Package modes registers the game modes the rating system knows about.
// Import it for its side effect wherever ratings are used:
//
//	import _ "github.com/CBelcianu/lastkey/server/internal/rating/modes"
//
// A new mode is a new file here with one rating.Register call. Its ID is
// stored in the database, so never rename one.
package modes
