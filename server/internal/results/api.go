package results

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/rating"
	"github.com/jackc/pgx/v5"
)

// How long answers are cached in memory. Neon's free tier has a monthly
// compute budget and sleeps when idle, so popular reads must not reach it
// on every request.
const (
	leaderboardTTL  = time.Minute
	profileTTL      = time.Minute
	gameTTL         = 10 * time.Minute // a saved game changes only when a player deletes their account, which clears this cache
	gameNotFoundTTL = 2 * time.Second  // clients poll for a game the worker hasn't saved yet
	leaderboardSize = 100
	recentGames     = 20
	readTimeout     = 5 * time.Second
	maxCacheEntries = 10_000
)

// Handler serves the saved data:
//
//	GET /api/modes                 registered game modes
//	GET /api/leaderboard/{mode}    top players by score, settled ratings only
//	GET /api/users/{username}      a player's ratings, speeds and recent games
//	GET /api/games/{id}            one game's placements and rating changes
func (r *Recorder) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/modes", r.modes)
	mux.HandleFunc("GET /api/leaderboard/{mode}", r.leaderboard)
	mux.HandleFunc("GET /api/users/{username}", r.profile)
	mux.HandleFunc("GET /api/games/{id}", r.gameByID)
	return mux
}

// errNotFound is a read that found nothing; it becomes a 404.
var errNotFound = errors.New("not found")

type modeJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (r *Recorder) modes(w http.ResponseWriter, _ *http.Request) {
	out := []modeJSON{}
	for _, m := range rating.All() {
		out = append(out, modeJSON{m.ID, m.Name})
	}
	b, _ := json.Marshal(out)
	writeJSON(w, http.StatusOK, b, time.Hour)
}

type leaderboardJSON struct {
	Mode    string            `json:"mode"`
	Players []leaderboardSeat `json:"players"`
}

type leaderboardSeat struct {
	Rank     int    `json:"rank"`
	Username string `json:"username"`
	Rating   int    `json:"rating"`
	Games    int    `json:"games"`
	Wins     int    `json:"wins"`
}

func (r *Recorder) leaderboard(w http.ResponseWriter, req *http.Request) {
	mode, ok := rating.Lookup(req.PathValue("mode"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such game mode")
		return
	}
	r.cached(w, req, "leaderboard/"+mode.ID, leaderboardTTL, func(ctx context.Context) (any, error) {
		rows, err := r.pool.Query(ctx, `SELECT u.username, r.display, r.games, r.wins
			FROM ratings r JOIN users u ON u.id = r.user_id
			WHERE r.mode = $1 AND NOT r.provisional
			ORDER BY r.score DESC, r.user_id LIMIT $2`, mode.ID, leaderboardSize)
		if err != nil {
			return nil, err
		}
		out := leaderboardJSON{Mode: mode.ID, Players: []leaderboardSeat{}}
		var s leaderboardSeat
		_, err = pgx.ForEachRow(rows, []any{&s.Username, &s.Rating, &s.Games, &s.Wins}, func() error {
			s.Rank = len(out.Players) + 1
			out.Players = append(out.Players, s)
			return nil
		})
		return out, err
	})
}

type profileJSON struct {
	Username    string          `json:"username"`
	Ratings     []ratingJSON    `json:"ratings"`
	Stats       []statJSON      `json:"stats"`
	RecentGames []profileGameJS `json:"recentGames"`
}

type ratingJSON struct {
	Mode        string `json:"mode"`
	Rating      int    `json:"rating"`
	Provisional bool   `json:"provisional"`
	Games       int    `json:"games"`
	Wins        int    `json:"wins"`
}

type profileGameJS struct {
	ID           string    `json:"id"`
	Mode         string    `json:"mode"`
	Rated        bool      `json:"rated"`
	EndedAt      time.Time `json:"endedAt"`
	Placement    int       `json:"placement"`
	Players      int       `json:"players"`
	RatingBefore *int      `json:"ratingBefore,omitempty"`
	RatingAfter  *int      `json:"ratingAfter,omitempty"`
}

func (r *Recorder) profile(w http.ResponseWriter, req *http.Request) {
	name := strings.ToLower(req.PathValue("username"))
	r.cached(w, req, "user/"+name, profileTTL, func(ctx context.Context) (any, error) {
		var out profileJSON
		var userID int64
		err := r.pool.QueryRow(ctx, "SELECT id, username FROM users WHERE lower(username) = $1", name).Scan(&userID, &out.Username)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNotFound
		}
		if err != nil {
			return nil, err
		}

		rows, err := r.pool.Query(ctx, `SELECT mode, display, provisional, games, wins
			FROM ratings WHERE user_id = $1 AND games > 0 ORDER BY mode`, userID)
		if err != nil {
			return nil, err
		}
		out.Ratings = []ratingJSON{}
		var rt ratingJSON
		if _, err := pgx.ForEachRow(rows, []any{&rt.Mode, &rt.Rating, &rt.Provisional, &rt.Games, &rt.Wins}, func() error {
			out.Ratings = append(out.Ratings, rt)
			return nil
		}); err != nil {
			return nil, err
		}

		if out.Stats, err = statsOf(ctx, r.pool, userID); err != nil {
			return nil, err
		}

		rows, err = r.pool.Query(ctx, `SELECT g.id, g.mode, g.rated, g.ended_at, gp.placement,
				(SELECT count(*) FROM game_players o WHERE o.game_id = g.id),
				gp.display_before, gp.display_after
			FROM game_players gp JOIN games g ON g.id = gp.game_id
			WHERE gp.user_id = $1 ORDER BY g.id DESC LIMIT $2`, userID, recentGames)
		if err != nil {
			return nil, err
		}
		out.RecentGames = []profileGameJS{}
		var g profileGameJS
		var id game.GameID
		if _, err := pgx.ForEachRow(rows, []any{&id, &g.Mode, &g.Rated, &g.EndedAt, &g.Placement, &g.Players, &g.RatingBefore, &g.RatingAfter}, func() error {
			g.ID = id.String()
			out.RecentGames = append(out.RecentGames, g)
			return nil
		}); err != nil {
			return nil, err
		}
		return out, nil
	})
}

type gameJSON struct {
	ID      string       `json:"id"`
	Mode    string       `json:"mode"`
	Rated   bool         `json:"rated"`
	Rounds  int          `json:"rounds"`
	EndedAt time.Time    `json:"endedAt"`
	Players []gameSeatJS `json:"players"`
}

type gameSeatJS struct {
	Placement    int    `json:"placement"`
	Name         string `json:"name"`
	SignedIn     bool   `json:"signedIn"` // Name is a username, not a guest's chosen name
	Deleted      bool   `json:"deleted"`  // the player has since deleted their account; Name is empty
	Disqualified bool   `json:"disqualified"`
	RatingBefore *int   `json:"ratingBefore,omitempty"`
	RatingAfter  *int   `json:"ratingAfter,omitempty"`
}

func (r *Recorder) gameByID(w http.ResponseWriter, req *http.Request) {
	id, err := game.ParseGameID(req.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	r.cached(w, req, "game/"+id.String(), gameTTL, func(ctx context.Context) (any, error) {
		out := gameJSON{ID: id.String()}
		err := r.pool.QueryRow(ctx, "SELECT mode, rated, rounds, ended_at FROM games WHERE id = $1", id).
			Scan(&out.Mode, &out.Rated, &out.Rounds, &out.EndedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNotFound
		}
		if err != nil {
			return nil, err
		}
		// Anti-cheat flags stay private; only disqualification is public.
		rows, err := r.pool.Query(ctx, `SELECT gp.placement, coalesce(u.username, gp.name), u.id IS NOT NULL,
				gp.account_deleted, gp.disqualified, gp.display_before, gp.display_after
			FROM game_players gp LEFT JOIN users u ON u.id = gp.user_id
			WHERE gp.game_id = $1 ORDER BY gp.placement`, id)
		if err != nil {
			return nil, err
		}
		out.Players = []gameSeatJS{}
		var s gameSeatJS
		_, err = pgx.ForEachRow(rows, []any{&s.Placement, &s.Name, &s.SignedIn, &s.Deleted, &s.Disqualified, &s.RatingBefore, &s.RatingAfter}, func() error {
			out.Players = append(out.Players, s)
			return nil
		})
		return out, err
	})
}

// cached answers from the cache, or runs load and caches its answer: found
// for ttl, not found briefly, errors not at all.
func (r *Recorder) cached(w http.ResponseWriter, req *http.Request, key string, ttl time.Duration, load func(context.Context) (any, error)) {
	if e, ok := r.cache.get(key); ok {
		writeJSON(w, e.status, e.body, 0)
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), readTimeout)
	defer cancel()
	v, err := load(ctx)
	switch {
	case errors.Is(err, errNotFound):
		body := errorBody("not found")
		r.cache.put(key, cacheEntry{status: http.StatusNotFound, body: body}, gameNotFoundTTL)
		writeJSON(w, http.StatusNotFound, body, 0)
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "game history is unavailable right now")
	default:
		body, _ := json.Marshal(v)
		r.cache.put(key, cacheEntry{status: http.StatusOK, body: body}, ttl)
		// Browsers don't keep it: a deleted account must vanish from
		// profiles and games at once, and this cache already spares the
		// database.
		writeJSON(w, http.StatusOK, body, 0)
	}
}

func writeJSON(w http.ResponseWriter, status int, body []byte, maxAge time.Duration) {
	w.Header().Set("Content-Type", "application/json")
	if maxAge > 0 {
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(int(maxAge.Seconds())))
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	w.Write(body)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorBody(msg), 0)
}

func errorBody(msg string) []byte {
	b, _ := json.Marshal(map[string]string{"error": msg})
	return b
}

// ttlCache holds encoded answers until they expire. It is bounded: when
// full, expired entries go, and if that isn't enough, everything does.
type ttlCache struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]cacheEntry
}

type cacheEntry struct {
	status  int
	body    []byte
	expires time.Time
}

func newTTLCache() *ttlCache {
	return &ttlCache{now: time.Now, entries: make(map[string]cacheEntry)}
}

func (c *ttlCache) get(key string) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || !c.now().Before(e.expires) {
		return cacheEntry{}, false
	}
	return e, true
}

func (c *ttlCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
}

func (c *ttlCache) put(key string, e cacheEntry, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= maxCacheEntries {
		for k, old := range c.entries {
			if !now.Before(old.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxCacheEntries {
			clear(c.entries)
		}
	}
	e.expires = now.Add(ttl)
	c.entries[key] = e
}
