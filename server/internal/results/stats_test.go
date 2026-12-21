package results_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/db/dbtest"
	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type statsRow struct {
	results          int
	wpmSum, accSum   int64
	bestWPM, bestAcc *int
	bestAt           *time.Time
	bestGame         *game.GameID
}

func statsOf(t *testing.T, pool *pgxpool.Pool, user int64, kind string, touch bool) (statsRow, bool) {
	t.Helper()
	var s statsRow
	err := pool.QueryRow(ctx, `SELECT results, wpm_sum, accuracy_sum, best_wpm, best_accuracy, best_at, best_game
		FROM player_stats WHERE user_id = $1 AND kind = $2 AND touch = $3`, user, kind, touch).
		Scan(&s.results, &s.wpmSum, &s.accSum, &s.bestWPM, &s.bestAcc, &s.bestAt, &s.bestGame)
	if err == pgx.ErrNoRows {
		return s, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return s, true
}

func speed(round int, wpm, accuracy uint16, flagged bool) game.Speed {
	return game.Speed{Round: round, WPM: wpm, Accuracy: accuracy, Correct: int(wpm), Flagged: flagged}
}

func best(s statsRow) int {
	if s.bestWPM == nil {
		return -1
	}
	return *s.bestWPM
}

func TestAGameAddsItsRoundsToEachPlayersStats(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob, cy := newUser(t, pool, "ada"), newUser(t, pool, "bob"), newUser(t, pool, "cy")
	res := result("royale", true, ada, 0, cy, bob)
	p := res.Placements
	p[0].Touch = true
	p[0].Rounds = []game.Speed{
		speed(1, 80, 9500, false),
		speed(2, 120, 9900, true), // flagged for review: counts, but can't be the best
		speed(3, 90, 9700, false),
	}
	p[1].Rounds = []game.Speed{speed(1, 70, 9000, false)} // a guest
	p[2].Rounds = []game.Speed{
		{Round: 1, Correct: 0}, // away from the keyboard: doesn't count
		speed(2, 60, 9000, false),
	}
	p[3].Disqualified = true // none of bob's rounds count
	p[3].Rounds = []game.Speed{speed(1, 200, 10000, false)}
	record(pool, res, res) // saved twice: the second changes nothing

	a, ok := statsOf(t, pool, ada, "royale", true)
	if !ok || a.results != 3 || a.wpmSum != 290 || a.accSum != 29100 || best(a) != 90 || *a.bestAcc != 9700 ||
		a.bestGame == nil || *a.bestGame != res.GameID || a.bestAt == nil || !a.bestAt.Equal(res.EndedAt.Truncate(time.Microsecond)) {
		t.Errorf("ada's touch-screen stats = %+v, %v", a, ok)
	}
	if _, ok := statsOf(t, pool, ada, "royale", false); ok {
		t.Error("ada has keyboard stats from a game on a phone")
	}
	if c, ok := statsOf(t, pool, cy, "royale", false); !ok || c.results != 1 || best(c) != 60 {
		t.Errorf("cy's stats = %+v, %v", c, ok)
	}
	if _, ok := statsOf(t, pool, bob, "royale", false); ok {
		t.Error("a disqualified player's rounds counted")
	}
	if n := count(t, pool, "SELECT count(*) FROM player_stats"); n != 2 {
		t.Errorf("%d stats rows, want 2", n)
	}
	// The rounds that count are kept, so the totals can be rebuilt.
	if n := count(t, pool, `SELECT count(*) FROM round_results WHERE game_id = $1`, res.GameID); n != 4 {
		t.Errorf("%d round rows, want 4", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM round_results
		WHERE game_id = $1 AND placement = 1 AND round = 2 AND wpm = 120 AND accuracy = 9900 AND touch AND flagged`, res.GameID); n != 1 {
		t.Error("ada's flagged round not kept as it was")
	}
}

func TestOnlyQuickPlayOfRatedModesCounts(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	private := result("royale", false, ada, bob)
	unknown := result("no-such-mode", true, ada, bob)
	twice := result("royale", true, ada, ada) // one account in two seats
	for _, res := range []*game.Result{&private, &unknown, &twice} {
		for i := range res.Placements {
			res.Placements[i].Rounds = []game.Speed{speed(1, 80, 9500, false)}
		}
	}
	record(pool, private, unknown, twice)
	if n := count(t, pool, "SELECT count(*) FROM player_stats"); n != 0 {
		t.Errorf("%d stats rows, want none", n)
	}
	if n := count(t, pool, "SELECT count(*) FROM round_results"); n != 0 {
		t.Errorf("%d round rows, want none", n)
	}
}

func TestABestIsReplacedOnlyByAFasterOne(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	games := make([]game.Result, 3)
	for i, wpm := range []uint16{90, 70, 95} {
		games[i] = result("royale", true, ada, bob)
		games[i].Placements[0].Rounds = []game.Speed{speed(1, wpm, 9000, false)}
	}
	record(pool, games[0], games[1])
	if a, _ := statsOf(t, pool, ada, "royale", false); a.results != 2 || a.wpmSum != 160 || best(a) != 90 || *a.bestGame != games[0].GameID {
		t.Errorf("after 90 and 70: %+v", a)
	}
	record(pool, games[2])
	if a, _ := statsOf(t, pool, ada, "royale", false); a.results != 3 || best(a) != 95 || *a.bestGame != games[2].GameID {
		t.Errorf("after 95: %+v", a)
	}
}

func practiceRun(user int64, seconds int, touch bool, s game.Speed) game.PracticeResult {
	now := time.Now()
	return game.PracticeResult{RunID: game.NewGameID(now), UserID: user, Seconds: seconds, Touch: touch, EndedAt: now, Speed: s}
}

func TestPracticeRunsAddToTheirLengthsTotals(t *testing.T) {
	pool := dbtest.New(t)
	ada := newUser(t, pool, "ada")
	first := practiceRun(ada, 30, false, speed(0, 70, 9600, false))

	rec := recordRuns(pool, first, first) // saved twice: counted once
	if !strings.Contains(metrics(rec), "lastkey_results_practice_saved_total 2") {
		t.Errorf("metrics:\n%s", metrics(rec))
	}
	a, ok := statsOf(t, pool, ada, "practice-30", false)
	if !ok || a.results != 1 || a.wpmSum != 70 || a.accSum != 9600 || best(a) != 70 || a.bestGame != nil ||
		!a.bestAt.Equal(first.EndedAt.Truncate(time.Microsecond)) {
		t.Fatalf("after one run: %+v, %v", a, ok)
	}

	recordRuns(pool,
		practiceRun(ada, 30, false, speed(0, 150, 10000, true)), // flagged: no best
		practiceRun(ada, 30, false, speed(0, 80, 9000, false)),
		practiceRun(ada, 30, true, speed(0, 40, 9000, false)), // on a phone
		practiceRun(ada, 15, false, speed(0, 60, 9000, false)),
		practiceRun(ada, 60, false, game.Speed{}), // nothing typed right
	)
	if a, _ := statsOf(t, pool, ada, "practice-30", false); a.results != 3 || a.wpmSum != 300 || best(a) != 80 {
		t.Errorf("30 s on a keyboard: %+v", a)
	}
	if a, _ := statsOf(t, pool, ada, "practice-30", true); a.results != 1 || best(a) != 40 {
		t.Errorf("30 s on a phone: %+v", a)
	}
	if a, _ := statsOf(t, pool, ada, "practice-15", false); a.results != 1 {
		t.Errorf("15 s: %+v", a)
	}
	if _, ok := statsOf(t, pool, ada, "practice-60", false); ok {
		t.Error("a run with nothing typed right counted")
	}
}

func TestDeletingAnAccountDeletesItsStatsButNotItsRounds(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	res := result("royale", true, ada, bob)
	res.Placements[0].Rounds = []game.Speed{speed(1, 80, 9500, false)}
	rec := record(pool, res)
	recordRuns(pool, practiceRun(ada, 15, false, speed(0, 70, 9000, false)))

	deleteAccount(t, pool, rec, ada)
	if n := count(t, pool, "SELECT count(*) FROM player_stats"); n != 0 {
		t.Errorf("%d stats rows left", n)
	}
	if n := count(t, pool, "SELECT count(*) FROM round_results"); n != 1 {
		t.Errorf("%d round rows, want the game's one kept", n)
	}

	// A run or game saved after the account is gone adds nothing.
	late := result("royale", true, ada, bob)
	late.Placements[0].Rounds = []game.Speed{speed(1, 80, 9500, false)}
	record(pool, late)
	recordRuns(pool, practiceRun(ada, 15, false, speed(0, 70, 9000, false)))
	if n := count(t, pool, "SELECT count(*) FROM player_stats"); n != 0 {
		t.Errorf("%d stats rows after the deletion", n)
	}
	if n := count(t, pool, "SELECT count(*) FROM round_results WHERE game_id = $1", late.GameID); n != 0 {
		t.Errorf("%d round rows for a deleted account", n)
	}
}

func TestAProfileShowsSpeedsByTypeAndDevice(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	res := result("royale", true, ada, bob)
	res.Placements[0].Rounds = []game.Speed{speed(1, 80, 9500, false), speed(2, 91, 9800, false)}
	rec := record(pool, res)
	recordRuns(pool,
		practiceRun(ada, 30, true, speed(0, 60, 9000, false)),
		practiceRun(ada, 30, false, speed(0, 70, 9600, false)),
		practiceRun(ada, 15, false, speed(0, 150, 9900, true)), // flagged: no best
	)

	type stat struct {
		Kind, Name       string
		Practice, Touch  bool
		Results, Average int
		Accuracy         int
		Best             *struct {
			WPM, Accuracy int
			At            time.Time
			Game          string
		}
	}
	var prof struct{ Stats []stat }
	if code := get(t, rec.Handler(), "/api/users/ada", &prof); code != 200 {
		t.Fatalf("status %d", code)
	}
	var got []string
	for _, s := range prof.Stats {
		got = append(got, fmt.Sprintf("%s/%v", s.Kind, s.Touch))
	}
	if want := "royale/false practice-15/false practice-30/false practice-30/true"; strings.Join(got, " ") != want {
		t.Fatalf("stats in order %v, want %s", got, want)
	}
	royale, p15 := prof.Stats[0], prof.Stats[1]
	if royale.Name != "Battle royale" || royale.Practice || royale.Results != 2 || royale.Average != 86 || royale.Accuracy != 9650 ||
		royale.Best == nil || royale.Best.WPM != 91 || royale.Best.Accuracy != 9800 || royale.Best.Game != res.GameID.String() {
		t.Errorf("royale = %+v, best %+v", royale, royale.Best)
	}
	if p15.Name != "Practice 15s" || !p15.Practice || p15.Results != 1 || p15.Average != 150 || p15.Best != nil {
		t.Errorf("practice 15 = %+v", p15)
	}
	if b := prof.Stats[2].Best; b == nil || b.WPM != 70 || b.Game != "" || b.At.IsZero() {
		t.Errorf("practice 30's best = %+v", b)
	}
}
