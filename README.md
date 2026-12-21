# LastKey

A typing game against other people: everyone types the same text. In battle
royale the slowest are eliminated after each round, until one typist is left;
in 1v1 the first to win two rounds wins.

Built for performance first: an in-memory Go game node with a binary
WebSocket protocol, and a small Svelte client.

## Layout

```
server/                       Go game node
  cmd/gamenode/               the server binary (WebSocket, /metrics, pprof, static files)
  cmd/loadbot/                load generator: thousands of simulated typists
  internal/protocol/          binary wire format (mirrored in web/src/lib/protocol.ts)
  internal/game/              rooms, hub, scoring, elimination
  internal/rating/            rating models per game mode (OpenSkill); modes register in rating/modes
  internal/db/                Postgres connection pool and embedded schema migrations
  internal/results/           saves finished games, updates ratings, serves /api/
  internal/accounts/          Google sign-in, sessions, usernames (/auth/, /api/me)
  internal/server/            WebSocket connection handling
web/                          Svelte 5 + Vite client
```

## Run it

Server (needs Go 1.26+):

```bash
cd server && go run ./cmd/gamenode -fill-wait 3s
```

Client, in dev mode (proxies `/ws` to the server on :8080):

```bash
cd web && npm install && npm run dev
```

To save games, set `DATABASE_URL` to a Postgres database (the schema is
created on startup). Without it the game runs as before and `/api/` answers
503:

```bash
cd server && DATABASE_URL=postgres://postgres@localhost:55432/postgres go run ./cmd/gamenode -fill-wait 3s
```

Sign-in with Google turns on when the database is set and these are too
(create an OAuth client in Google Cloud Console with the redirect URI
`http://localhost:8080/auth/google/callback`):

```bash
export PUBLIC_URL=http://localhost:8080 GOOGLE_CLIENT_ID=... GOOGLE_CLIENT_SECRET=... SESSION_KEY=$(openssl rand -base64 48)
```

Saved data is served as JSON: `/api/modes`, `/api/leaderboard/{mode}`,
`/api/users/{username}`, `/api/games/{id}` (the ID is in the `GameOver`
message).

Or build the client and let the game node serve it on http://localhost:8080
(any path that isn't a file gets the client, so its pages can be reloaded):

```bash
cd web && npm run build && cd ../server && go run ./cmd/gamenode -static ../web/dist
```

Tests:

```bash
cd server && go test -race ./...
```

Database tests are skipped unless `LASTKEY_TEST_DATABASE_URL` points at a
Postgres server; each test creates and drops its own database there:

```bash
docker run -d --rm --name lastkey-pg -p 55432:5432 -e POSTGRES_HOST_AUTH_METHOD=trust postgres:18-alpine
```

```bash
cd server && LASTKEY_TEST_DATABASE_URL=postgres://postgres@localhost:55432/postgres go test -race ./...
```

## Load testing

```bash
cd server && go run ./cmd/loadbot -n 2000 -ramp 5s -d 60s
```

It reports connections, messages per second, and the round-trip time of a
ping that goes through the room goroutine (so it measures room-loop latency,
not just the socket). Server counters are on `/metrics`; CPU and memory
profiles are on `http://localhost:6060/debug/pprof/`.

Honest bots type with irregular, human-like gaps between keys. Add cheaters
to check the anti-cheat, and read the `dq:` column: cheaters caught, and
honest bots wrongly disqualified (should stay 0):

```bash
cd server && go run ./cmd/loadbot -n 400 -d 50s -cheaters 0.1 -cheat clock      # or -cheat metronome
```

## How a game works

1. Quick play puts you in a lobby of up to 16. It starts when full, or
   `-fill-wait` after it has at least 2 players. Private rooms start when the
   host presses Start.
2. Each round: 3 s countdown, 20 s of typing (`-round`), then results.
3. Score is the length of your correctly typed prefix: a typo blocks progress
   until you backspace it. Ties go to who finished first, then fewer errors.
4. While more than 4 players are left, the bottom quarter (rounded up) is cut;
   after that, one per round. 16 players take 7 rounds.
5. After a game, a private room goes back to its lobby with the same code and
   everyone still connected, so the host can start a rematch.

**Accounts and ratings.** Players can play as guests, or sign in with
Google and choose a username. Quick-play games with at least two signed-in
players are rated, per game mode; guests and private rooms are never rated.
The lobby shows each player's rating, the results screen shows how it moved,
and `/leaderboard`, `/u/{username}` and `/games/{id}` show the rest. A
signed-in player is in one game at a time: joining in another tab takes them
out of the first.

**Practice** is a solo 15/30/60-second speed test, scored the same way as a
match. The server runs it for signed-in players, and adds it to the speeds on
their profile. For guests it runs entirely in the browser.

## Performance design

- **One goroutine per room owns all its state.** Connections send events into
  the room's inbox; no locks on the hot path.
- **Keystrokes are batched.** Clients send keys every 50 ms; the room sends
  one combined progress frame per tick (10 Hz), only when something changed.
  Each frame is encoded once and the same bytes go to every player.
- **Binary protocol, no compression.** A 16-player progress frame is ~85 bytes.
- **Slow clients can't stall a room.** Each client has a bounded outbox; if it
  fills, that client is disconnected.
- **Parsing happens on connection goroutines,** spread across cores, not in
  the room loop.
- **The server is authoritative.** It owns the text, the clock and the score,
  and rate-limits keys (25/s sustained, ~300 WPM).
- **Nothing touches a database during a match.** A finished game is handed
  to a bounded queue that never blocks; a background worker saves it and
  updates ratings, retrying while the database wakes up.

## Limits per IP address

Many players can share one address (a school, an office, a mobile network),
so these only stop floods (`server/internal/server/limits.go`):

| Per address | Limit | Over it |
|---|---|---|
| Open game connections | 50 | refused, with the reason shown |
| Requests to `/ws`, `/api/` and `/auth/` | 20/s, bursts of 200 | HTTP 429 |
| Joins (rooms, lobbies, practice runs) | 5/s, bursts of 60 | an error message |

An IPv6 /64 counts as one address. Programs on the server itself, such as the
load generator, aren't limited; run it there, not across the network.
Refusals are counted on `/metrics` (`lastkey_limited_total`). Addresses are
kept in memory only and never logged.

## Anti-cheat

Each keystroke carries the gap since the previous one, measured by the
client. Anything a client reports can be forged, so the server only trusts
it as far as it can check it (`server/internal/anticheat`):

| Check | Catches | Action |
|---|---|---|
| **Clock**: claimed key times may not run ahead of the times batches actually arrive (beyond 1.5 s + 5%) | bots that report human-looking gaps while sending keys faster | disqualified mid-round |
| **Cadence**: variation of the gaps between keys (CV below 0.10, over at least 40 gaps) | macros and scripts with even timing | disqualified at round end |
| Cadence CV below 0.20 | unusually even typing | flagged for review |
| Sustained speed over 250 WPM, or 20+ keys over the rate limit | superhuman speed | flagged for review |

A disqualified player is eliminated, told why, and placed last. They count
toward that round's cut, so honest players don't lose a place to a cheater.
Review flags don't affect play; they're attached to the game's `Result` so a
rating worker can skip or audit flagged games. Counts are on `/metrics`
(`lastkey_anticheat_*`).

Measured: across 500 simulated honest typists (45 to 200 WPM) in unit tests
and 1,000 honest bots under load, nothing was flagged; every clock and
metronome cheater was caught.

**What this does not catch:** a bot that types at a human pace with
human-like jitter looks human by timing alone. That needs signals across
games, such as sudden jumps against a player's rating history, plus review.

## Hosting

One DigitalOcean server in Amsterdam, managed with Pulumi (Go) in
[infra/](infra/README.md), with Caddy for HTTPS. GitHub Actions tests every
push and deploys `main`. Accounts and ratings are in Neon's free Postgres
tier; sign-in is with Google. Decisions and reasons:
[docs/hosting-handoff.md](docs/hosting-handoff.md); how to run it:
[infra/README.md](infra/README.md).

## Not built yet

- Matchmaking by rating across several game nodes (Redis), and a router that
  sends players to the node that owns their match.
- Cross-game anti-cheat signals (speed jumps against rating history) and a
  review queue for flagged games.
- Mobile keyboard input.
