# Accounts and ratings: design

Status: **built.** All seven steps of the build order are done: players
sign in with Google from the web client, choose a username, play under it
with their rating in the lobby, see their rating change after each rated
game, browse the leaderboard, profiles and saved games, and can delete their
account. The privacy notice is at `/privacy`.
Hosting context (Neon Postgres, Google sign-in, secrets) is in
[hosting-handoff.md](hosting-handoff.md).

## Goals

- Players can sign in with Google, pick a public username, and get a rating.
- **Ratings are per game mode** (battle royale and 1v1; others later).
- The rating system is **closed for modification, open for extension**:
  adding a game mode adds code for that mode and changes nothing in the
  results pipeline, storage, API or leaderboards.
- Guests keep playing without an account, unrated.
- Saving results and updating ratings never slows down a game.
- The game keeps working when the database is unavailable (everyone plays as
  a guest, unrated).
- Fit Neon's free tier: little storage, and a database that sleeps when idle.

Not in scope yet: matchmaking by rating (needs more players), other sign-in
providers, friends lists, a review UI for anti-cheat flags.

## 0. Module structure

The design follows SOLID and *A Philosophy of Software Design* (APoSD): a few
**deep modules** with small interfaces that hide a lot, split by what each
module *knows* rather than by layer. There is deliberately **no generic
`store` or repository layer**: a package of thin CRUD wrappers would be
shallow, and knowledge of each table would be spread across modules. Instead,
each module owns its tables and SQL.

| Package | Knows (hides) | Interface |
|---|---|---|
| `rating` | Rating math: OpenSkill, display scale, provisional rules. No database, no HTTP. | `Model`, `Mode`, `Register`, `Lookup`, `All` |
| `results` | Everything about finished games: the queue, retries, transactions, row-locking order, **which games are rated** (all rules in one place), guests, disqualifications. Owns `games`, `game_players`, `ratings`. Also answers reads: leaderboards, profiles, game lookups, with caching. | `New(db) *Recorder`; `(*Recorder).Record(game.Result)`, which never blocks or fails; `(*Recorder).Handler() http.Handler`; `Close()` |
| `accounts` | Google sign-in (OIDC, PKCE, state, nonce), sessions (cookies, hashing, cache), usernames, account deletion. Owns `users` and `sessions`. | `New(db, cfg) *Accounts`; `Handler() http.Handler`; `Identify(*http.Request) User` (returns a guest when signed out *or* the database is down) |
| `db` | Connecting to Postgres and applying migrations. Nothing else. | `Open(ctx, url) (*pgxpool.Pool, error)` |
| `game` | Rooms and play, as today. Knows nothing about accounts, ratings or storage. | `Result` gains `GameID`, `Mode`, `Quick`, and a `UserID` per placement |

One deliberate exception to "each module owns its tables": leaderboards and
profiles need usernames, so `results` reads `users (id, username)` in its
queries. That is the only cross-module table access; a join is far simpler
than an API round trip between packages in one process.

How the principles show up:

- **Information hiding.** A model's state is opaque JSON that only the model
  reads. The `score`, `display` and `provisional` columns are computed by the
  model when a rating is written, so readers never need rating math.
- **Define errors out of existence.** `Record` can't fail: it queues, retries
  and, at worst, drops and counts a result internally. `Identify` can't fail:
  any problem means "guest". Callers never handle database errors, and "the
  database is down" needs no special case outside these two modules.
- **Pull complexity downward.** Rules like "private rooms are unrated" and
  "at least two signed-in players" live inside `results`, not in rooms or
  handlers.
- **Open/closed.** New game modes plug in through `rating.Register` (below).
- **Dependency inversion.** The game node depends on two small functions:
  `hub.OnResult = recorder.Record` and an identify function for the WebSocket
  handler. `game` and `server` never import `accounts` or `results`.
- **Single responsibility** at module level: each package has one reason to
  change (rating math, game recording, identity, connectivity, play).
- **Interface segregation:** `Model` has four methods, and every model needs
  all four.

## 1. Game modes and ratings

### Concepts

- A **mode** is a kind of game: `royale` (battle royale) or `duel`
  (1v1). Its ID is a short, stable string stored in the database; never rename
  one.
- A **rating model** is the math that turns a game's result into new ratings.
  Several modes may share a model.
- Each player has **one rating per mode**. A battle royale rating says
  nothing about 1v1, and the two never mix.

### The extension point

Everything outside a mode talks to it through these types
(`server/internal/rating`):

```go
// Model is a rating system. It owns the shape of its own state, so models
// with different parameters (OpenSkill: mu and sigma; Glicko-2: rating,
// deviation and volatility) fit the same storage.
type Model interface {
    // Initial is the state of a player with no games in this mode.
    Initial() State

    // Update takes one finished game's players in finishing order (Rank 1
    // is the winner; equal ranks are ties) and returns their new states,
    // in the same order. The only possible error is a stored state the
    // model can't decode (corruption); `results` handles it in one place by
    // recording that game unrated and counting it.
    Update(standings []Standing) ([]State, error)

    // Score is the number leaderboards sort by. It should be conservative,
    // so a lucky new player doesn't top the board (OpenSkill: mu - 3*sigma).
    Score(s State) float64

    // Display is what players see, and whether it is still provisional.
    Display(s State, games int) (value int, provisional bool)
}

// State is a model's per-player data, stored as JSON the model encodes and
// decodes itself. Storage and the API never look inside.
type State json.RawMessage

type Standing struct {
    State State
    Rank  int
}

// Mode describes a game mode to the rating system.
type Mode struct {
    ID              string // "royale", "duel"; stable, stored in the database
    Name            string // "Battle royale", for the UI
    Model           Model
    MinRatedPlayers int    // a game needs this many signed-in players to be rated
    MaxRepeats      int    // rated games a day among the same players; 0: no limit
    Order           int    // where the mode is listed
}

func Register(m Mode)            // called from the mode's init()
func Lookup(id string) (Mode, bool)
func All() []Mode                // for the API and leaderboard listings
```

The `results` module (recording, leaderboards, profiles) and the API only use
`Lookup`, `Model` and the columns every model fills (`score`, `display`,
`provisional`, `games`, `wins`). They contain no mode names and no rating
math.

### Adding a game mode

1. Describe the game: a `game.Config` like `DuelConfig`, passed to `NewHub` in
   `cmd/gamenode`. Rules a config can't express yet go in `game.Room`; it must
   end with an ordered result.
2. Add a file in `rating/modes` with one `rating.Register(rating.Mode{...})`.
   Reuse the OpenSkill model, or add a new `Model` in its own file.
3. Add the mode to the client's menu (`Menu.svelte`).

No changes to `results`, the database schema, the API handlers or the
leaderboard. The new mode's ratings start empty; existing ratings are
untouched. A test (below) guards this: it registers a fake mode and runs a
game through the whole pipeline.

### 1v1

Two players, first to win two rounds. Quick play pairs the first two players
waiting and starts at once. A round is won as in battle royale: more correct
characters, then the earlier finish, then fewer typos (and in an exact tie,
whoever joined first). Leaving or being disqualified loses the match. It uses
the OpenSkill model, which covers two players, with its own ratings.

### The first model: OpenSkill (Plackett-Luce)

Battle royale is a free-for-all with a full finishing order, which is what
OpenSkill's Plackett-Luce model is built for (Weng and Lin's Bayesian
approximation; the open alternative to Microsoft's TrueSkill).

- State: `{"mu": 25, "sigma": 8.333}` for a new player.
- **We implement it ourselves** in `rating/openskill.go` (around 100 lines for
  free-for-all games of individual players). The only Go library found is
  small and little used. Correctness is pinned by tests whose expected values
  come from the reference Python `openskill` package (6.2.0, default
  settings): 38 games including ties, 16 players, uneven skill and a chain
  of 30 games. `rating/testdata/gen_openskill.py` regenerates them.
- Like the reference, it adds `tau` (25/300) to sigma before each game, so a
  regular player's rating can still move instead of freezing.
- **Leaderboard score:** `mu - 3*sigma`. It rises as the system grows
  confident, so ranking by it keeps lucky newcomers off the top.
- **Displayed rating:** `round(1500 + 60 * (mu - 25))`, so a new player shows
  1500 and a typical spread is about 1000 to 2000. It is marked provisional
  ("1500?") until `sigma < 3` or 10 games, whichever comes first.

These display constants are a product choice and live in the mode's
registration, so changing them later is a one-line change that doesn't alter
the stored state.

## 2. Which games count

| Situation | Rated? |
|---|---|
| Quick play with at least `MinRatedPlayers` (2) signed-in players | Yes |
| Private rooms | **No.** Friends could otherwise trade wins to farm rating. |
| Fewer than 2 signed-in players | No |
| 1v1 between two players who already have 5 rated matches with each other in the last 24 hours | **No** (it is saved). Two accounts can meet on purpose at quiet times and trade wins. |
| The database is unavailable | No; the game runs as normal |

Within a rated game:

- **Guests** take part in the ranking with the model's initial state and are
  never updated. Beating a room of guests still counts, but not for much.
- **Leavers** are already placed where they left (eliminated at that moment),
  so quitting counts as losing.
- **Disqualified players** (anti-cheat) are placed last and rated as last.
  The game still counts for everyone else.
- **Review flags** don't change the result. Every rating change is stored
  with its before and after state, so a game can be reverted later if a
  review finds cheating.
- **One game at a time:** a signed-in user can't be in two games at once
  (prevents playing two tabs against each other). When the account joins a
  game on another connection, the old connection leaves its room first and
  is closed with a message ("you joined a game in another tab or window").
  The newest join wins, so a reloaded tab is never locked out by a dead
  connection the server hasn't noticed yet. Enforced per game node now;
  across nodes once matchmaking exists.

## 3. Sign-in, sessions and privacy

### Google sign-in

Standard OpenID Connect authorization code flow with PKCE, all server-side,
using `golang.org/x/oauth2` and `github.com/coreos/go-oidc/v3`. No Google
script is loaded on our pages, which keeps the client small and fast.

1. `GET /auth/google/login`: create `state`, `nonce` and a PKCE verifier;
   store them in a short-lived (10 min), signed, HttpOnly cookie; redirect to
   Google asking for the `openid` scope only.
2. `GET /auth/google/callback`: check `state`, exchange the code with the
   verifier, verify the ID token (signature, issuer, audience, expiry,
   nonce). Look up the user by Google's `sub` (a stable account ID).
3. A returning user gets a session and goes back to the page they came from.
   A new user is **not created yet**: their `sub` goes into a signed,
   30-minute cookie, `GET /api/me` answers `{"pendingSignup": true}`, and
   the account is created when they choose a username
   (`POST /api/me/username`). So every account has a username. Failures
   send the player to `/?signin=failed|expired|cancelled|unavailable`.

### Sessions

- An opaque random token (32 bytes) in a cookie: `HttpOnly`, `Secure`,
  `SameSite=Lax`, host-only (no `Domain` attribute, so no subdomain ever
  receives it), 30-day expiry, renewed on use.
- The database stores only a SHA-256 hash of the token, so a database leak
  doesn't leak sessions. Logging out or deleting the account deletes it.
- Validated sessions are cached in memory for 5 minutes, so a busy server
  doesn't query the database on every connection. A logout on another game
  node therefore takes up to 5 minutes to reach this one.
- Renewal happens in `GET /api/me` (which the client calls on load) once
  half the 30 days are used, so it costs at most about two writes a month
  per player.

### WebSocket authentication

The browser sends the session cookie with the WebSocket upgrade request (same
host). The handler resolves it before accepting the connection and attaches
the user to the client. Cross-site pages can't ride on a player's session:
`SameSite=Lax` cookies aren't sent on cross-site WebSocket requests, and the
existing origin check rejects other sites anyway.

Signed-in players play under their username; the name in the Join message
is ignored for them. Guests keep choosing a name, shown with a "guest" tag so
they can't impersonate a username.

The `server` package takes this as two plain functions, so it depends on
neither `accounts` nor `results`:

- `Identify(r) (userID, username)`: `accounts.Identify`, called once per
  connection.
- `Rating(ctx, userID, mode) (display, provisional)`: `Recorder.Rating`,
  called on each join with a 1-second limit. It is cached for 10 minutes and
  updated as soon as this node commits a rated game, so players see their
  new rating in the next lobby; 0 (no rating shown) when the database can't
  answer.

Each lobby entry carries flags (alive, signed in, provisional) and the
rating: `[u8 id][str8 name][u8 flags][u16 rating]`.

### Usernames

- 3 to 16 characters: letters, digits, `_` and `-`. Unique, ignoring case.
- Chosen at first sign-in; changeable at most once every 30 days.
- The Google account name is never shown or stored: it is usually a real
  name, and players should choose what's public.

### Privacy (GDPR: the game is hosted in the EU)

- **Stored per user:** Google `sub`, username, timestamps, ratings and game
  history. **Not stored:** email, real name, profile picture. Requesting only
  the `openid` scope means Google doesn't even send them.
- **Delete account** (`DELETE /api/me`, from the player's profile) removes
  the user, their sessions and ratings in one transaction. Past games keep
  the placement, disqualification and rating numbers (other players'
  results depend on them) and lose the name: the seat is marked
  `account_deleted` and shown as "deleted player".
  - `accounts` doesn't touch the games tables: it takes an `Eraser`
    (`results.Recorder`), whose `EraseUser` runs inside the transaction and
    `UserErased` after it commits, to drop cached answers.
  - The transaction locks the users row first. A game being saved with the
    player at that moment waits, fails its foreign key check, and is
    retried; a save that finds the account gone stores the seat as deleted.
    So no name survives, whatever the timing.
  - API answers aren't cached by browsers (`no-store`); the server's own
    cache is cleared on deletion, so profiles and games update at once.
  - Other game nodes may trust a cached session for up to 5 minutes; games
    played then are saved as deleted seats.
- **Expired sessions** are deleted the next time the player signs in (nothing
  runs on a timer, so Neon can sleep), or with the account.
- The session cookie is strictly necessary, so no cookie banner is needed.
- **Privacy notice** at `/privacy` (`web/src/lib/Privacy.svelte`). It makes
  promises the deployment must keep: no IP addresses in logs (Caddy access
  logs stay off), and the database and server in the EU. Update its date in
  `web/src/lib/site.ts` whenever it changes.

## 4. Data model

Plain Postgres (no Neon-specific features), migrations as numbered SQL files
embedded in the binary and applied at startup (`server/internal/db`):

- All pending migrations apply in **one transaction** under an advisory lock,
  so a failed migration leaves nothing behind and game nodes starting at
  the same time don't race. (So: no `CREATE INDEX CONCURRENTLY`.)
- An older build starts against a database migrated by a newer one, so a
  rollback is just deploying the previous release. Migrations must stay
  backward compatible for that: add columns and tables; drop them a release
  later.
- Until launch, `0001` can still be edited in place; after that, every change
  is a new numbered file.
- Tests get a fresh, migrated database each from `dbtest.New`.

```sql
CREATE TABLE users (
    id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    google_sub          text NOT NULL UNIQUE,
    username            text NOT NULL,
    username_changed_at timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now(),
    last_seen_at        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_username_lower ON users (lower(username));

CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,               -- SHA-256 of the cookie value
    user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);

-- One row per player per mode. `state` belongs to the mode's model; the
-- other columns are what every model provides, for sorting and display.
CREATE TABLE ratings (
    user_id     bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    mode        text   NOT NULL,
    state       jsonb  NOT NULL,
    score       double precision NOT NULL,      -- Model.Score, leaderboard order
    display     integer NOT NULL,               -- Model.Display
    provisional boolean NOT NULL,
    games       integer NOT NULL DEFAULT 0,
    wins        integer NOT NULL DEFAULT 0,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, mode)
);
CREATE INDEX ratings_leaderboard ON ratings (mode, score DESC) WHERE NOT provisional;

CREATE TABLE games (
    id       uuid PRIMARY KEY,                  -- UUIDv7, made by the game node
    mode     text NOT NULL,
    rated    boolean NOT NULL,
    rounds   smallint NOT NULL,
    ended_at timestamptz NOT NULL
);

CREATE TABLE game_players (
    game_id      uuid NOT NULL REFERENCES games ON DELETE CASCADE,
    placement    smallint NOT NULL,             -- 1 = winner
    user_id      bigint REFERENCES users ON DELETE SET NULL,   -- NULL: guest or deleted
    name         text NOT NULL,                 -- name shown in that game
    disqualified boolean NOT NULL DEFAULT false,
    flags        jsonb,                         -- anti-cheat flags, if any
    state_before jsonb,                         -- rated, signed-in players only
    state_after  jsonb,
    display_before integer,
    display_after  integer,
    PRIMARY KEY (game_id, placement)
);
CREATE INDEX game_players_user ON game_players (user_id, game_id);
```

**Storage estimate:** about 3 KB per 16-player game including indexes, so
1 GB holds roughly 300,000 games. If that ever gets tight, stop storing rows
for guests in unrated games.

## 5. Results pipeline (inside `results`)

```
room ──OnResult = Recorder.Record──▶ bounded queue ──worker──one transaction──▶ Postgres
                 (never blocks)                    (goroutine)
```

Everything below is internal to the `results` module; callers only see
`Record`.

1. When a game ends, the room creates its **game ID** (UUIDv7) and includes it
   in the `GameOver` message, so clients can look the result up later
   without waiting for the database.
2. `OnResult` puts the result on a bounded in-memory queue and returns. If
   the queue is full, the result is dropped and counted on `/metrics`;
   games never wait on the database.
3. The worker writes each game in **one transaction**:
   - insert into `games`;
   - if rated: lock the players' `ratings` rows for this mode
     (`SELECT ... FOR UPDATE`, ordered by `user_id` so two games can't
     deadlock), creating missing rows from `Model.Initial()`;
   - run `Model.Update` with everyone in finishing order (guests at
     `Initial()`);
   - update `ratings` and insert `game_players` with before and after state.
4. On a database error, retry with backoff (Neon may be waking up). After the
   retries, drop the result and count it.

Results still in the queue are lost if the process restarts. That's
acceptable for now; with several game nodes the queue moves to Redis, which
also fixes this.

### Neon's compute budget

The free tier includes 100 compute-hours a month. At the smallest size (0.25
compute units) that is about 400 hours awake, around 13 hours a day. Neon
sleeps after 5 minutes without queries, so:

- Cap the Neon compute at its smallest size.
- **Nothing queries the database on a timer.** Health checks don't touch it,
  and leaderboards and profiles are cached in memory for 60 seconds.
- When players are on all day, the budget runs out. That is the signal to move
  to a paid plan. Hitting the limit suspends the database until the next
  month, so the "database unavailable" behaviour above must work: sign-in is
  turned off and games are unrated, but play continues.

## 6. HTTP API

| Method and path | Purpose |
|---|---|
| `GET /auth/google/login` | Start sign-in |
| `GET /auth/google/callback` | Finish sign-in |
| `POST /auth/logout` | End the session |
| `GET /api/me` | `{"username"}` when signed in, `{"pendingSignup": true}` before choosing a username, or 401. Ratings come from `/api/users/{username}`, so `accounts` never reads the ratings table. |
| `POST /api/me/username` | Choose or change the username |
| `DELETE /api/me` | Delete the account |
| `GET /api/modes` | Registered modes (ID and name) |
| `GET /api/leaderboard/{mode}` | Top 100 by score, non-provisional only, cached 60 s |
| `GET /api/users/{username}` | Public profile: ratings per mode, recent games |
| `GET /api/games/{id}` | One game's placements and rating changes |

Requests that change state (`POST`, `DELETE`) must carry a matching `Origin`
header, in addition to `SameSite=Lax`, to block cross-site request forgery.

## 7. Game protocol changes

- `Lobby` entries gain `[u8 flags][u16 rating]`: flag bit 0 = signed in, bit 1
  = provisional; rating 0 = none. Ratings shown are for the room's mode.
- `GameOver` gains the game ID (16 bytes) and the room's mode ID.
- The results screen fetches `GET /api/games/{id}` and shows "+14" next to the
  player's rating once the worker has written it (retrying for a few
  seconds).

## 8. Testing

- **OpenSkill model:** expected values from the reference Python `openskill`
  package for 2, 4 and 16 players, ties, and one player far stronger than the
  rest.
- **Open for extension:** a test registers a fake mode with a trivial model,
  runs a game through the worker against a real Postgres, and checks its
  ratings are stored, while `royale` ratings are untouched.
- **`results`:** rated vs unrated games, guests, disqualified players,
  two games finishing at once for overlapping players, database down then
  back. Tested through its public interface (`Record`, then the read
  endpoints), not its internals.
- **Sign-in:** callback with a bad `state`, a bad nonce, an expired token, a
  token for another client ID; a fake OIDC provider in tests, never Google.
- **Sessions:** cookie attributes, expiry, logout, account deletion.
- **Database tests** run against Postgres in a container locally and in CI.

## 9. Build order

Each step is shippable on its own.

1. **Done.** `rating` package: `Model`, `Mode`, registry, OpenSkill model and
   its tests; `royale` registered in `rating/modes`.
2. **Done.** `db` package: connection pool (`pgx`) and embedded migrations;
   Postgres for tests through `dbtest`.
3. **Done.** `results`: unrated history first, then ratings, then the read
   endpoints. Game IDs in `GameOver`. The game node saves games when
   `DATABASE_URL` is set and reachable at startup; otherwise it runs
   without saving, and `/api/` answers 503. It doesn't reconnect later:
   a database that was down at startup needs a restart (or a background
   reconnect, still to do).
4. **Done.** `accounts`: Google sign-in, sessions, usernames, and the
   database-down fallback. The game node turns sign-in on when the database
   and `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `SESSION_KEY` and
   `PUBLIC_URL` are set. Account deletion is step 7.
5. **Done.** Signed-in players in rooms: WebSocket auth, one game at a time
   (newest join wins), ratings in the lobby.
6. **Done.** Client: sign-in button, username page, rating on the results
   screen, leaderboard, profile (with renaming) and game pages. The game
   node serves the client's `index.html` at any page path
   (`/leaderboard`, `/u/{username}`, `/games/{id}`), so pages can be linked
   and reloaded.
7. **Done.** Account deletion (with saved games anonymised) and the privacy
   notice at `/privacy`.

## Open questions

- [ ] **Display scale:** 1500 ± 60 per OpenSkill point, provisional until 10
      games. Fine as a start; revisit with real data.
- [ ] **Rating decay** for inactive players: none for now.
- [ ] **Username rules:** is a profanity filter needed before launch?
- [ ] **Leaderboard minimum:** non-provisional only; also require activity in
      the last 30 days?
- [ ] **Google sign-in setup:** create the OAuth client for
      `https://lastkeygame.com/auth/google/callback`; steps in the hosting
      handoff.
