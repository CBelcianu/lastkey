// Package results saves finished games and updates ratings, and serves them
// back: leaderboards, profiles and single games.
//
// It owns the games, game_players and ratings tables, and every rule about
// which games count (see rules.go). Rooms hand over results through Record,
// which never blocks and never fails; a background worker saves them, so a
// game never waits on the database.
package results

import (
	"context"
	"fmt"
	"io"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	queueSize    = 1024
	saveTimeout  = 15 * time.Second
	closeTimeout = 10 * time.Second // how long Close keeps saving what's queued
)

// retryDelays are the waits between attempts to save one game. Neon may be
// waking up, which takes a moment; after the last attempt the game is
// dropped and counted.
var retryDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

// Recorder saves finished games in the background and serves the saved
// data over HTTP.
type Recorder struct {
	pool        *pgxpool.Pool
	queue       chan game.Result
	retryDelays []time.Duration

	closing   atomic.Bool
	closeOnce sync.Once
	stopCtx   context.Context // cancelled closeTimeout into Close
	stop      context.CancelFunc
	drain     chan struct{} // closed by Close: save what's queued, then exit
	done      chan struct{} // closed when the worker exits

	stats struct {
		saved, rated, unratedCorrupt   atomic.Uint64
		queueFull, failed, closedEarly atomic.Uint64
	}

	cache   *ttlCache    // answers for Handler
	ratings *ratingCache // answers for Rating
}

// New starts a Recorder on pool, whose schema db.Open has brought up to date.
// The caller keeps ownership of pool and closes it after Close.
func New(pool *pgxpool.Pool) *Recorder {
	return newRecorder(pool, queueSize, retryDelays)
}

func newRecorder(pool *pgxpool.Pool, size int, delays []time.Duration) *Recorder {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Recorder{
		pool:        pool,
		queue:       make(chan game.Result, size),
		retryDelays: delays,
		stopCtx:     ctx,
		stop:        cancel,
		drain:       make(chan struct{}),
		done:        make(chan struct{}),
		cache:       newTTLCache(),
		ratings:     newRatingCache(),
	}
	go r.work()
	return r
}

// Record queues a finished game to be saved. It returns at once. If the queue
// is full, or the Recorder is closed, the game is dropped and counted.
// Suitable as game.Hub.OnResult.
func (r *Recorder) Record(res game.Result) {
	if r.closing.Load() {
		r.stats.closedEarly.Add(1)
		return
	}
	select {
	case r.queue <- res:
	default:
		r.stats.queueFull.Add(1)
	}
}

// Close stops accepting games, saves the ones already queued (for up to
// closeTimeout), and returns when the worker has stopped.
func (r *Recorder) Close() {
	r.closeOnce.Do(func() {
		r.closing.Store(true)
		close(r.drain)
		t := time.AfterFunc(closeTimeout, r.stop)
		<-r.done
		t.Stop()
		r.stop()
	})
}

func (r *Recorder) work() {
	defer close(r.done)
	for {
		select {
		case res := <-r.queue:
			r.saveWithRetries(res)
		case <-r.drain:
			for {
				select {
				case res := <-r.queue:
					if r.stopCtx.Err() != nil {
						r.stats.closedEarly.Add(1)
						continue
					}
					r.saveWithRetries(res)
				default:
					return
				}
			}
		}
	}
}

func (r *Recorder) saveWithRetries(res game.Result) {
	for attempt := 0; ; attempt++ {
		ctx, cancel := context.WithTimeout(r.stopCtx, saveTimeout)
		rated, err := r.save(ctx, res)
		cancel()
		if err == nil {
			r.stats.saved.Add(1)
			if rated {
				r.stats.rated.Add(1)
			}
			return
		}
		closing := r.closing.Load()
		if attempt == len(r.retryDelays) || closing {
			r.stats.failed.Add(1)
			log.Printf("results: game %s not saved after %d attempts: %v", res.GameID, attempt+1, err)
			return
		}
		select {
		case <-time.After(r.retryDelays[attempt]):
		case <-r.drain: // closing: one last attempt, no more waiting
		}
	}
}

// WriteMetrics writes the Recorder's counters in Prometheus text format.
func (r *Recorder) WriteMetrics(w io.Writer) {
	s := &r.stats
	fmt.Fprintf(w, "lastkey_results_saved_total %d\n", s.saved.Load())
	fmt.Fprintf(w, "lastkey_results_rated_total %d\n", s.rated.Load())
	fmt.Fprintf(w, "lastkey_results_unrated_bad_state_total %d\n", s.unratedCorrupt.Load())
	fmt.Fprintf(w, "lastkey_results_dropped_total{reason=\"queue_full\"} %d\n", s.queueFull.Load())
	fmt.Fprintf(w, "lastkey_results_dropped_total{reason=\"save_failed\"} %d\n", s.failed.Load())
	fmt.Fprintf(w, "lastkey_results_dropped_total{reason=\"shutdown\"} %d\n", s.closedEarly.Load())
	fmt.Fprintf(w, "lastkey_results_queued %d\n", len(r.queue))
}
