package results

import (
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AdvanceCache moves the clock of the API and rating caches forward by d.
func (r *Recorder) AdvanceCache(d time.Duration) {
	r.cache.mu.Lock()
	now := r.cache.now
	r.cache.now = func() time.Time { return now().Add(d) }
	r.cache.mu.Unlock()

	r.ratings.mu.Lock()
	now2 := r.ratings.now
	r.ratings.now = func() time.Time { return now2().Add(d) }
	r.ratings.mu.Unlock()
}

// NewForTest starts a Recorder that retries quickly.
func NewForTest(pool *pgxpool.Pool, queue int, delays ...time.Duration) *Recorder {
	return newRecorder(pool, queue, delays)
}
