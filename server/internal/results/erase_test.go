package results_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/db/dbtest"
	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/results"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// deleteAccount does what accounts does when a player deletes their
// account, with rec erasing them from saved games.
func deleteAccount(t *testing.T, pool *pgxpool.Pool, rec *results.Recorder, id int64) {
	t.Helper()
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", id); err != nil {
			return err
		}
		if err := rec.EraseUser(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM users WHERE id = $1", id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	rec.UserErased(id)
}

type seatJSON struct {
	Name              string
	SignedIn, Deleted bool
	RatingAfter       *int
}

func gameSeats(t *testing.T, h http.Handler, id game.GameID) []seatJSON {
	t.Helper()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/api/games/"+id.String(), nil))
	var g struct{ Players []seatJSON }
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &g) != nil {
		t.Fatalf("game: status %d %s", rr.Code, rr.Body)
	}
	return g.Players
}

func TestDeletingAnAccountErasesItFromSavedGames(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	res := result("royale", true, ada, bob, 0)
	record(pool, res)

	rec := results.NewForTest(pool, 8, time.Millisecond)
	defer rec.Close()
	h := rec.Handler()
	if seats := gameSeats(t, h, res.GameID); seats[0].Name != "ada" { // cached now
		t.Fatalf("before: %+v", seats)
	}
	rec.Rating(ctx, ada, "royale") // cached too

	deleteAccount(t, pool, rec, ada)

	seats := gameSeats(t, h, res.GameID)
	if s := seats[0]; s.Name != "" || !s.Deleted || s.SignedIn || s.RatingAfter == nil {
		t.Fatalf("deleted player's seat = %+v, want no name, deleted, rating numbers kept", s)
	}
	if s := seats[1]; s.Name != "bob" || s.Deleted || !s.SignedIn {
		t.Fatalf("other player's seat = %+v", s)
	}
	if s := seats[2]; s.Name != "p3" || s.Deleted || s.SignedIn {
		t.Fatalf("guest's seat = %+v", s)
	}
	if n := count(t, pool, "SELECT count(*) FROM game_players WHERE name = 'ada'"); n != 0 {
		t.Fatal("the username is still stored")
	}
	if n := count(t, pool, "SELECT count(*) FROM ratings WHERE user_id = $1", ada); n != 0 {
		t.Fatal("ratings kept")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/api/users/ada", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("profile after deletion: status %d", rr.Code)
	}
}

// A game with the player can be saved while they delete their account. The
// dangerous moment is between erasing their seats and deleting the user: a
// save committed then would keep their name. Locking the user row first
// makes that save wait, fail its foreign key check, and retry once the
// account is gone.
func TestAGameSavedWhileTheAccountIsDeletedLosesTheName(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	rec := results.NewForTest(pool, 8, time.Millisecond, time.Millisecond, 5*time.Millisecond)
	res := result("royale", true, ada, bob)
	res.Placements[0].Name = "ada"

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", ada); err != nil {
		t.Fatal(err)
	}
	if err := rec.EraseUser(ctx, tx, ada); err != nil {
		t.Fatal(err)
	}
	rec.Record(res)                    // saved now, mid-deletion
	time.Sleep(300 * time.Millisecond) // long enough for an unblocked save to commit
	if _, err := tx.Exec(ctx, "DELETE FROM users WHERE id = $1", ada); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	// The blocked save fails once the account is gone, and is retried.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if count(t, pool, "SELECT count(*) FROM games WHERE id = $1", res.GameID) == 1 {
			break
		}
	}
	rec.Close()

	if n := count(t, pool, "SELECT count(*) FROM game_players WHERE game_id = $1", res.GameID); n != 2 {
		t.Fatalf("game saved with %d seats", n)
	}
	if n := count(t, pool, "SELECT count(*) FROM game_players WHERE name = 'ada'"); n != 0 {
		t.Fatal("the deleted player's name was saved")
	}
	if n := count(t, pool, "SELECT count(*) FROM game_players WHERE account_deleted AND user_id IS NULL"); n != 1 {
		t.Fatal("the deleted player's seat is not marked deleted")
	}
}
