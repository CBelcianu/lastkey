package results_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/anticheat"
	"github.com/CBelcianu/lastkey/server/internal/db/dbtest"
	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/rating"
	_ "github.com/CBelcianu/lastkey/server/internal/rating/modes"
	"github.com/CBelcianu/lastkey/server/internal/results"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

func newUser(t *testing.T, pool *pgxpool.Pool, name string) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(ctx, "INSERT INTO users (google_sub, username) VALUES ($1, $1) RETURNING id", name).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// result builds a finished game; seats are user IDs in finishing order,
// with 0 for a guest.
func result(mode string, quick bool, seats ...int64) game.Result {
	res := game.Result{GameID: game.NewGameID(time.Now()), Mode: mode, Quick: quick, Code: "ABCDE", Rounds: 3, EndedAt: time.Now()}
	for i, id := range seats {
		res.Placements = append(res.Placements, game.Placement{UserID: id, Name: fmt.Sprintf("p%d", i+1)})
	}
	return res
}

// record saves results through a fresh Recorder and waits until it is done.
func record(pool *pgxpool.Pool, rs ...game.Result) *results.Recorder {
	rec := results.NewForTest(pool, 64, time.Millisecond)
	for _, r := range rs {
		rec.Record(r)
	}
	rec.Close()
	return rec
}

// recordRuns saves practice runs through a fresh Recorder and waits until
// it is done.
func recordRuns(pool *pgxpool.Pool, runs ...game.PracticeResult) *results.Recorder {
	rec := results.NewForTest(pool, 64, time.Millisecond)
	for _, r := range runs {
		rec.RecordPractice(r)
	}
	rec.Close()
	return rec
}

type ratingRow struct {
	state       []byte
	display     int
	provisional bool
	games, wins int
}

func ratingOf(t *testing.T, pool *pgxpool.Pool, user int64, mode string) (ratingRow, bool) {
	t.Helper()
	var r ratingRow
	err := pool.QueryRow(ctx, "SELECT state, display, provisional, games, wins FROM ratings WHERE user_id = $1 AND mode = $2", user, mode).
		Scan(&r.state, &r.display, &r.provisional, &r.games, &r.wins)
	if err == pgx.ErrNoRows {
		return r, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return r, true
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func metrics(rec *results.Recorder) string {
	var b bytes.Buffer
	rec.WriteMetrics(&b)
	return b.String()
}

func TestRatedQuickPlayGame(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob, cy := newUser(t, pool, "ada"), newUser(t, pool, "bob"), newUser(t, pool, "cy")
	res := result("royale", true, bob, 0, ada, cy) // a guest in second place
	rec := record(pool, res)

	if !strings.Contains(metrics(rec), "lastkey_results_rated_total 1") {
		t.Fatalf("metrics:\n%s", metrics(rec))
	}
	winner, _ := ratingOf(t, pool, bob, "royale")
	last, _ := ratingOf(t, pool, cy, "royale")
	if winner.games != 1 || winner.wins != 1 || winner.display <= 1500 || !winner.provisional {
		t.Fatalf("winner = %+v, want 1 game, 1 win, above 1500, provisional", winner)
	}
	if last.games != 1 || last.wins != 0 || last.display >= 1500 {
		t.Fatalf("last place = %+v", last)
	}
	if n := count(t, pool, "SELECT count(*) FROM ratings"); n != 3 {
		t.Fatalf("%d rating rows, want one per signed-in player", n)
	}

	// The saved game: placements, the guest kept anonymous, rating changes.
	if n := count(t, pool, "SELECT count(*) FROM games WHERE id = $1 AND rated AND mode = 'royale' AND rounds = 3", res.GameID); n != 1 {
		t.Fatal("game not saved as rated")
	}
	rows, _ := pool.Query(ctx, `SELECT placement, coalesce(user_id, 0), name, display_before, display_after, state_before IS NOT NULL
		FROM game_players WHERE game_id = $1 ORDER BY placement`, res.GameID)
	type gp struct {
		place          int
		user           int64
		name           string
		before, after  *int
		hasStateBefore bool
	}
	var got []gp
	for rows.Next() {
		var g gp
		if err := rows.Scan(&g.place, &g.user, &g.name, &g.before, &g.after, &g.hasStateBefore); err != nil {
			t.Fatal(err)
		}
		got = append(got, g)
	}
	if len(got) != 4 || got[0].user != bob || got[1].user != 0 || got[1].name != "p2" {
		t.Fatalf("game players = %+v", got)
	}
	if got[1].before != nil || got[1].hasStateBefore {
		t.Fatal("a guest got a rating change")
	}
	if *got[0].before != 1500 || *got[0].after != winner.display {
		t.Fatalf("winner's change %d -> %d, want 1500 -> %d", *got[0].before, *got[0].after, winner.display)
	}
}

func TestRatingsCarryOverBetweenGames(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	record(pool, result("royale", true, ada, bob), result("royale", true, ada, bob))
	a, _ := ratingOf(t, pool, ada, "royale")
	if a.games != 2 || a.wins != 2 {
		t.Fatalf("after two wins: %+v", a)
	}
	// One game started from 1500, the other from where the first one ended.
	var first, second int
	pool.QueryRow(ctx, "SELECT min(display_before), max(display_before) FROM game_players WHERE user_id = $1", ada).Scan(&first, &second)
	if first != 1500 || second <= 1500 {
		t.Fatalf("games started from %d and %d, want 1500 and the first game's result", first, second)
	}
}

func TestGamesThatDontCount(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	cases := map[string]game.Result{
		"private room":          result("royale", false, ada, bob),
		"one signed-in player":  result("royale", true, ada, 0, 0),
		"same account twice":    result("royale", true, ada, ada),
		"mode that isn't rated": result("practice", true, ada, bob),
	}
	for name, res := range cases {
		record(pool, res)
		if n := count(t, pool, "SELECT count(*) FROM games WHERE id = $1 AND NOT rated", res.GameID); n != 1 {
			t.Errorf("%s: not saved as an unrated game", name)
		}
	}
	if n := count(t, pool, "SELECT count(*) FROM ratings"); n != 0 {
		t.Fatalf("unrated games created %d ratings", n)
	}
}

func TestDisqualifiedPlayersAreRatedLastAndFlagsAreKept(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	res := result("royale", true, ada, bob)
	res.Placements[1].Disqualified = true
	res.Placements[1].Flags = []anticheat.Flag{{Reason: anticheat.ReasonCadence, Severity: anticheat.Disqualify, Detail: "cv 0.02"}}
	record(pool, res)

	cheat, _ := ratingOf(t, pool, bob, "royale")
	if cheat.display >= 1500 {
		t.Fatalf("disqualified player rated %d, want below 1500", cheat.display)
	}
	var flags []byte
	var dq bool
	pool.QueryRow(ctx, "SELECT disqualified, flags FROM game_players WHERE game_id = $1 AND placement = 2", res.GameID).Scan(&dq, &flags)
	var parsed []map[string]string
	json.Unmarshal(flags, &parsed)
	if !dq || len(parsed) != 1 || parsed[0]["reason"] != "cadence" || parsed[0]["severity"] != "disqualify" {
		t.Fatalf("disqualified=%v flags=%s", dq, flags)
	}
}

func TestDeletedAccountsPlayOnAsGuests(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob, cy := newUser(t, pool, "ada"), newUser(t, pool, "bob"), newUser(t, pool, "cy")
	pool.Exec(ctx, "DELETE FROM users WHERE id = $1", cy)
	res := result("royale", true, cy, ada, bob)
	record(pool, res)
	if n := count(t, pool, "SELECT count(*) FROM game_players WHERE game_id = $1 AND user_id IS NULL AND name = '' AND account_deleted", res.GameID); n != 1 {
		t.Fatal("the deleted account was not saved without its name")
	}
	if n := count(t, pool, "SELECT count(*) FROM game_players WHERE game_id = $1 AND account_deleted", res.GameID); n != 1 {
		t.Fatal("players who still have accounts were marked deleted")
	}
	if _, ok := ratingOf(t, pool, ada, "royale"); !ok {
		t.Fatal("the game should still be rated for the two remaining players")
	}

	// With only one account left, the game doesn't count.
	pool.Exec(ctx, "DELETE FROM users WHERE id = $1", bob)
	res2 := result("royale", true, ada, bob)
	record(pool, res2)
	if n := count(t, pool, "SELECT count(*) FROM games WHERE id = $1 AND NOT rated", res2.GameID); n != 1 {
		t.Fatal("rated with only one remaining account")
	}
}

func TestSavingTheSameGameTwiceSavesItOnce(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	res := result("royale", true, ada, bob)
	record(pool, res, res)
	if a, _ := ratingOf(t, pool, ada, "royale"); a.games != 1 {
		t.Fatalf("ada has %d games after one game saved twice", a.games)
	}
}

func TestAnUnreadableRatingMakesTheGameUnrated(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	pool.Exec(ctx, `INSERT INTO ratings (user_id, mode, state, score, display, provisional) VALUES ($1, 'royale', '{"mu":"x"}', 0, 0, true)`, bob)
	res := result("royale", true, ada, bob)
	rec := record(pool, res)
	if n := count(t, pool, "SELECT count(*) FROM games WHERE id = $1 AND NOT rated", res.GameID); n != 1 {
		t.Fatal("game not saved unrated")
	}
	if !strings.Contains(metrics(rec), "lastkey_results_unrated_bad_state_total 1") {
		t.Fatalf("not counted:\n%s", metrics(rec))
	}
}

// countModel is a trivial rating model: the state is the number of games.
type countModel struct{}

func (countModel) Initial() rating.State { return rating.State("0") }
func (countModel) Update(s []rating.Standing) ([]rating.State, error) {
	out := make([]rating.State, len(s))
	for i, st := range s {
		var n int
		if err := json.Unmarshal(st.State, &n); err != nil {
			return nil, err
		}
		out[i] = rating.State(fmt.Sprint(n + 1))
	}
	return out, nil
}
func (countModel) Score(s rating.State) float64 { var n float64; json.Unmarshal(s, &n); return n }
func (countModel) Display(s rating.State, games int) (int, bool) {
	var n int
	json.Unmarshal(s, &n)
	return n, false
}

// Open for extension: a new mode with its own model is rated end to end
// without any change to this package, and other modes are untouched.
func init() {
	rating.Register(rating.Mode{ID: "test-count", Name: "Test", Model: countModel{}, MinRatedPlayers: 2})
}

func TestANewModePlugsIn(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	record(pool, result("royale", true, ada, bob))
	royaleBefore, _ := ratingOf(t, pool, ada, "royale")

	record(pool, result("test-count", true, bob, ada), result("test-count", true, bob, ada))
	r, ok := ratingOf(t, pool, ada, "test-count")
	if !ok || string(r.state) != "2" || r.display != 2 || r.games != 2 {
		t.Fatalf("test-count rating = %+v (state %s)", r, r.state)
	}
	if after, _ := ratingOf(t, pool, ada, "royale"); after.display != royaleBefore.display || after.games != 1 {
		t.Fatalf("royale rating changed from %+v to %+v", royaleBefore, after)
	}
}

// Two accounts could trade wins in 1v1, so only a few matches a day between
// the same two are rated.
func TestRepeatedDuelsStopBeingRated(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob, cy := newUser(t, pool, "ada"), newUser(t, pool, "bob"), newUser(t, pool, "cy")
	rated := func(res game.Result) bool {
		record(pool, res)
		return count(t, pool, "SELECT count(*) FROM games WHERE id = $1 AND rated", res.GameID) == 1
	}
	record(pool, result("royale", true, ada, bob)) // another mode: not counted
	for i := range 5 {
		if !rated(result("duel", true, ada, bob)) {
			t.Fatalf("match %d wasn't rated", i+1)
		}
	}
	before, _ := ratingOf(t, pool, ada, "duel")
	if rated(result("duel", true, bob, ada)) {
		t.Error("a sixth match in a day was rated, whoever wins")
	}
	if after, _ := ratingOf(t, pool, ada, "duel"); after.games != 5 || after.display != before.display {
		t.Errorf("the unrated match changed the rating from %+v to %+v", before, after)
	}
	if n := count(t, pool, "SELECT count(*) FROM games WHERE mode = 'duel'"); n != 6 {
		t.Errorf("%d matches saved, want 6", n)
	}
	if !rated(result("duel", true, ada, cy)) {
		t.Error("a match against someone else wasn't rated")
	}
	if !rated(result("royale", true, ada, bob)) {
		t.Error("a battle royale wasn't rated")
	}
	tomorrow := result("duel", true, ada, bob)
	tomorrow.EndedAt = time.Now().Add(25 * time.Hour)
	tomorrow.GameID = game.NewGameID(tomorrow.EndedAt)
	if !rated(tomorrow) {
		t.Error("a match the next day wasn't rated")
	}
}

// Two game nodes saving games with the same players at the same time.
func TestConcurrentGamesWithOverlappingPlayers(t *testing.T) {
	pool := dbtest.New(t)
	users := make([]int64, 6)
	for i := range users {
		users[i] = newUser(t, pool, fmt.Sprintf("u%d", i))
	}
	nodes := []*results.Recorder{results.NewForTest(pool, 64, time.Millisecond), results.NewForTest(pool, 64, time.Millisecond)}
	const perNode = 20
	var wg sync.WaitGroup
	for n, rec := range nodes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for g := range perNode {
				// Opposite seat orders on the two nodes.
				seats := []int64{users[(g+n)%6], users[(g+n+1)%6], users[(g+n+2)%6], users[5-(g+n)%6]}
				if n == 1 {
					seats[0], seats[3] = seats[3], seats[0]
				}
				rec.Record(result("royale", true, seats...))
			}
			rec.Close()
		}()
	}
	wg.Wait()
	for _, rec := range nodes {
		if m := metrics(rec); !strings.Contains(m, fmt.Sprintf("lastkey_results_saved_total %d", perNode)) {
			t.Fatalf("a node didn't save all its games:\n%s", m)
		}
	}
	// Every seat in every rated game added exactly one game to someone.
	seats := count(t, pool, "SELECT count(*) FROM game_players gp JOIN games g ON g.id = gp.game_id WHERE g.rated")
	games := count(t, pool, "SELECT sum(games) FROM ratings")
	if seats != games {
		t.Fatalf("%d rated seats but %d games counted in ratings", seats, games)
	}
}

func TestSavingResumesWhenTheDatabaseComesBack(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	admin, err := pgx.Connect(ctx, os.Getenv(dbtest.EnvVar))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	name := pool.Config().ConnConfig.Database

	// Take the database away: refuse new connections and end current ones.
	admin.Exec(ctx, "ALTER DATABASE "+name+" ALLOW_CONNECTIONS false")
	admin.Exec(ctx, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1", name)

	rec := results.NewForTest(pool, 64, 200*time.Millisecond, 400*time.Millisecond, 800*time.Millisecond, time.Second)
	start := time.Now()
	res := result("royale", true, ada, bob)
	rec.Record(res)
	if d := time.Since(start); d > 10*time.Millisecond {
		t.Fatalf("Record took %v while the database was down", d)
	}

	time.Sleep(300 * time.Millisecond)
	admin.Exec(ctx, "ALTER DATABASE "+name+" ALLOW_CONNECTIONS true")
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(metrics(rec), "lastkey_results_saved_total 1") {
		if time.Now().After(deadline) {
			t.Fatalf("game not saved after the database came back:\n%s", metrics(rec))
		}
		time.Sleep(50 * time.Millisecond)
	}
	rec.Close()
}

func TestRecordAfterCloseIsDroppedNotPanicking(t *testing.T) {
	pool := dbtest.New(t)
	rec := results.NewForTest(pool, 1, time.Millisecond)
	rec.Close()
	rec.Record(result("royale", true, 0, 0))
	rec.Close() // twice is fine
	if !strings.Contains(metrics(rec), `reason="shutdown"} 1`) {
		t.Fatalf("not counted:\n%s", metrics(rec))
	}
}
