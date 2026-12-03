package results

import (
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AdvanceCache moves the API cache's clock forward by d.
func (r *Recorder) AdvanceCache(d time.Duration) {
	r.cache.mu.Lock()
	defer r.cache.mu.Unlock()
	now := r.cache.now
	r.cache.now = func() time.Time { return now().Add(d) }
}

// NewForTest starts a Recorder that retries quickly.
func NewForTest(pool *pgxpool.Pool, queue int, delays ...time.Duration) *Recorder {
	return newRecorder(pool, queue, delays)
}
