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
)

func get(t *testing.T, h http.Handler, path string, into any) int {
	t.Helper()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
	if into != nil && rr.Code == http.StatusOK {
		if err := json.Unmarshal(rr.Body.Bytes(), into); err != nil {
			t.Fatalf("GET %s: %v in %s", path, err, rr.Body)
		}
	}
	return rr.Code
}

type leaderboard struct {
	Mode    string
	Players []struct {
		Rank     int
		Username string
		Rating   int
		Games    int
		Wins     int
	}
}

func TestLeaderboardListsSettledRatingsBestFirstAndIsCached(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob, cy := newUser(t, pool, "Ada"), newUser(t, pool, "bob"), newUser(t, pool, "cy")
	var games []game.Result
	for range 10 { // 10 games settles a rating
		games = append(games, result("royale", true, ada, bob))
	}
	games = append(games, result("royale", true, cy, ada)) // cy: one game, still provisional
	rec := record(pool, games...)
	h := rec.Handler()

	var lb leaderboard
	if code := get(t, h, "/api/leaderboard/royale", &lb); code != 200 {
		t.Fatalf("status %d", code)
	}
	if len(lb.Players) != 2 || lb.Players[0].Username != "Ada" || lb.Players[0].Rank != 1 ||
		lb.Players[1].Username != "bob" || lb.Players[0].Rating <= lb.Players[1].Rating || lb.Players[0].Wins != 10 {
		t.Fatalf("leaderboard = %+v", lb)
	}

	// Within a minute, new results don't reach the leaderboard.
	for range 10 {
		games = append(games, result("royale", true, cy, ada))
	}
	record(pool, games[11:]...)
	get(t, h, "/api/leaderboard/royale", &lb)
	if len(lb.Players) != 2 {
		t.Fatal("leaderboard was not cached")
	}
	rec.AdvanceCache(61 * time.Second)
	get(t, h, "/api/leaderboard/royale", &lb)
	if len(lb.Players) != 3 {
		t.Fatalf("after the cache expired: %+v", lb)
	}

	if code := get(t, h, "/api/leaderboard/nope", nil); code != 404 {
		t.Fatalf("unknown mode: status %d", code)
	}
}

func TestGameLookup(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "ada"), newUser(t, pool, "bob")
	res := result("royale", true, ada, 0, bob)
	res.Placements[2].Disqualified = true
	rec := results.NewForTest(pool, 8, time.Millisecond)
	h := rec.Handler()

	// The client asks before the worker has saved it.
	path := "/api/games/" + res.GameID.String()
	if code := get(t, h, path, nil); code != 404 {
		t.Fatalf("unsaved game: status %d", code)
	}
	rec.Record(res)
	rec.Close()
	rec.AdvanceCache(3 * time.Second) // past the short not-found cache

	var g struct {
		ID      string
		Mode    string
		Rated   bool
		Rounds  int
		Players []struct {
			Placement    int
			Name         string
			SignedIn     bool
			Disqualified bool
			RatingBefore *int
			RatingAfter  *int
		}
	}
	if code := get(t, h, path, &g); code != 200 {
		t.Fatalf("status %d", code)
	}
	p := g.Players
	if g.ID != res.GameID.String() || !g.Rated || g.Rounds != 3 || len(p) != 3 {
		t.Fatalf("game = %+v", g)
	}
	if p[0].Name != "ada" || !p[0].SignedIn || *p[0].RatingBefore != 1500 || *p[0].RatingAfter <= 1500 {
		t.Fatalf("winner = %+v", p[0])
	}
	if p[1].Name != "p2" || p[1].SignedIn || p[1].RatingBefore != nil {
		t.Fatalf("guest = %+v", p[1])
	}
	if !p[2].Disqualified {
		t.Fatalf("third = %+v", p[2])
	}
	if code := get(t, h, "/api/games/not-a-uuid", nil); code != 400 {
		t.Fatalf("bad ID: status %d", code)
	}
}

func TestProfile(t *testing.T) {
	pool := dbtest.New(t)
	ada, bob := newUser(t, pool, "Ada"), newUser(t, pool, "bob")
	h := record(pool, result("royale", true, ada, bob), result("royale", false, bob, ada)).Handler()

	var prof struct {
		Username string
		Ratings  []struct {
			Mode        string
			Rating      int
			Provisional bool
			Games       int
		}
		RecentGames []struct {
			ID          string
			Rated       bool
			Placement   int
			Players     int
			RatingAfter *int
		}
	}
	if code := get(t, h, "/api/users/ADA", &prof); code != 200 { // usernames ignore case
		t.Fatalf("status %d", code)
	}
	if prof.Username != "Ada" || len(prof.Ratings) != 1 || prof.Ratings[0].Mode != "royale" || prof.Ratings[0].Games != 1 || !prof.Ratings[0].Provisional {
		t.Fatalf("profile = %+v", prof)
	}
	if len(prof.RecentGames) != 2 {
		t.Fatalf("recent games = %+v", prof.RecentGames)
	}
	rated := 0
	for _, g := range prof.RecentGames {
		if g.Rated {
			rated++
			if g.Placement != 1 || g.Players != 2 || g.RatingAfter == nil {
				t.Fatalf("rated game = %+v", g)
			}
		} else if g.RatingAfter != nil {
			t.Fatalf("unrated game shows a rating change: %+v", g)
		}
	}
	if rated != 1 {
		t.Fatalf("%d rated games, want 1", rated)
	}
	if code := get(t, h, "/api/users/nobody", nil); code != 404 {
		t.Fatalf("unknown user: status %d", code)
	}
}

func TestModesAndUnavailableDatabase(t *testing.T) {
	pool := dbtest.New(t)
	rec := results.NewForTest(pool, 8, time.Millisecond)
	rec.Close()
	h := rec.Handler()

	var modes []struct{ ID, Name string }
	get(t, h, "/api/modes", &modes)
	names := map[string]string{}
	for _, m := range modes {
		names[m.ID] = m.Name
	}
	if names["royale"] != "Battle royale" || names["duel"] != "1v1" {
		t.Fatalf("modes = %+v", modes)
	}

	pool.Close() // the database goes away
	if code := get(t, h, "/api/leaderboard/royale", nil); code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", code)
	}
}

func TestBrowsersDontKeepSavedData(t *testing.T) {
	pool := dbtest.New(t)
	ada := newUser(t, pool, "ada")
	res := result("royale", true, ada, 0)
	record(pool, res)
	rec := results.NewForTest(pool, 8, time.Millisecond)
	defer rec.Close()
	h := rec.Handler()
	for _, path := range []string{"/api/users/ada", "/api/games/" + res.GameID.String(), "/api/leaderboard/royale"} {
		for range 2 { // from the database, then from the cache
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
			if rr.Code != 200 || rr.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s: status %d, Cache-Control %q", path, rr.Code, rr.Header().Get("Cache-Control"))
			}
		}
	}
}
