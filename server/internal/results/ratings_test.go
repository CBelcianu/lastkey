package results_test

import (
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/db/dbtest"
	"github.com/CBelcianu/lastkey/server/internal/results"
)

func TestRatingShowsNewPlayersAtTheInitialRating(t *testing.T) {
	pool := dbtest.New(t)
	rec := results.NewForTest(pool, 8, time.Millisecond)
	defer rec.Close()
	ada := newUser(t, pool, "ada")

	if d, prov := rec.Rating(ctx, ada, "royale"); d != 1500 || !prov {
		t.Fatalf("new player: %d provisional=%v, want 1500 provisional", d, prov)
	}
	if d, _ := rec.Rating(ctx, ada, "no-such-mode"); d != 0 {
		t.Fatalf("unknown mode: %d, want 0", d)
	}
	if d, _ := rec.Rating(ctx, 0, "royale"); d != 0 {
		t.Fatalf("guest: %d, want 0", d)
	}
}

func TestRatingFollowsGamesThisNodeRates(t *testing.T) {
	pool := dbtest.New(t)
	rec := results.NewForTest(pool, 8, time.Millisecond)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	rec.Rating(ctx, ada, "royale") // cached at 1500

	rec.Record(result("royale", true, ada, bob))
	rec.Close() // waits until saved

	row, _ := ratingOf(t, pool, ada, "royale")
	if d, prov := rec.Rating(ctx, ada, "royale"); d != row.display || prov != row.provisional || d <= 1500 {
		t.Fatalf("winner after the game: %d provisional=%v, want %d provisional=%v (above 1500)", d, prov, row.display, row.provisional)
	}
}

func TestRatingIsCachedUntilItExpires(t *testing.T) {
	pool := dbtest.New(t)
	rec := results.NewForTest(pool, 8, time.Millisecond)
	defer rec.Close()
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	record(pool, result("royale", true, ada, bob)) // rated by another node
	row, _ := ratingOf(t, pool, ada, "royale")

	if d, _ := rec.Rating(ctx, ada, "royale"); d != row.display {
		t.Fatalf("rating = %d, want %d", d, row.display)
	}
	if _, err := pool.Exec(ctx, "UPDATE ratings SET display = 2000, provisional = false WHERE user_id = $1", ada); err != nil {
		t.Fatal(err)
	}
	if d, _ := rec.Rating(ctx, ada, "royale"); d != row.display {
		t.Fatalf("within the cache time: %d, want the cached %d", d, row.display)
	}
	rec.AdvanceCache(11 * time.Minute)
	if d, prov := rec.Rating(ctx, ada, "royale"); d != 2000 || prov {
		t.Fatalf("after the cache time: %d provisional=%v, want 2000", d, prov)
	}
}

func TestRatingIsZeroWhenTheDatabaseIsDown(t *testing.T) {
	pool := dbtest.New(t)
	rec := results.NewForTest(pool, 8, time.Millisecond)
	defer rec.Close()
	ada := newUser(t, pool, "ada")
	pool.Close()

	start := time.Now()
	if d, _ := rec.Rating(ctx, ada, "royale"); d != 0 {
		t.Fatalf("rating = %d, want 0", d)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
}
