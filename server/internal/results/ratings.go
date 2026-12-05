package results

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/rating"
	"github.com/jackc/pgx/v5"
)

const (
	// A rating changes only when this node rates a game, which updates the
	// cache itself, or when another node does; so it can be kept a while.
	ratingCacheTTL = 10 * time.Minute
	// After a failed lookup, show no rating for a moment instead of asking
	// again on every join while the database is down.
	ratingRetryAfter = 10 * time.Second
	maxCachedRatings = 50_000
)

// Rating returns a player's displayed rating in a mode, for showing next to
// their name; a player new to the mode has the initial rating. It returns 0
// when it can't tell: an unknown mode, or a database that is unavailable or
// slower than ctx allows. Answers are cached, and the cache is updated as
// this node rates games, so lookups rarely reach the database.
func (r *Recorder) Rating(ctx context.Context, userID int64, modeID string) (display int, provisional bool) {
	mode, ok := rating.Lookup(modeID)
	if !ok || userID == 0 {
		return 0, false
	}
	key := ratingKey{userID, modeID}
	if e, ok := r.ratings.get(key); ok {
		return e.display, e.provisional
	}
	var e shownRating
	err := r.pool.QueryRow(ctx, "SELECT display, provisional FROM ratings WHERE user_id = $1 AND mode = $2",
		userID, modeID).Scan(&e.display, &e.provisional)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		e.display, e.provisional = mode.Model.Display(mode.Model.Initial(), 0)
	case err != nil:
		r.ratings.put(key, shownRating{}, ratingRetryAfter)
		return 0, false
	}
	r.ratings.put(key, e, ratingCacheTTL)
	return e.display, e.provisional
}

type ratingKey struct {
	userID int64
	mode   string
}

type shownRating struct {
	display     int
	provisional bool
	expires     time.Time
}

// ratingCache holds recently shown ratings. Bounded like ttlCache.
type ratingCache struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[ratingKey]shownRating
}

func newRatingCache() *ratingCache {
	return &ratingCache{now: time.Now, entries: make(map[ratingKey]shownRating)}
}

func (c *ratingCache) get(k ratingKey) (shownRating, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if !ok || !c.now().Before(e.expires) {
		return shownRating{}, false
	}
	return e, true
}

func (c *ratingCache) forgetUser(id int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.entries {
		if k.userID == id {
			delete(c.entries, k)
		}
	}
}

func (c *ratingCache) put(k ratingKey, e shownRating, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCachedRatings {
		clear(c.entries) // simplest bound; the database answers the next ones
	}
	e.expires = c.now().Add(ttl)
	c.entries[k] = e
}
