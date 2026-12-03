package results

import (
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// NewForTest starts a Recorder that retries quickly.
func NewForTest(pool *pgxpool.Pool, queue int, delays ...time.Duration) *Recorder {
	return newRecorder(pool, queue, delays)
}
