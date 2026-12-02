# LastKey

A battle-royale typing game: everyone types the same text, the slowest are
eliminated after each round, and the last typist standing wins.

Built for performance first: an in-memory Go game node with a binary
WebSocket protocol, and a small Svelte client.

## Layout

```
server/                       Go game node
  cmd/gamenode/               the server binary (WebSocket, /metrics, pprof, static files)
  cmd/loadbot/                load generator: thousands of simulated typists
  internal/protocol/          binary wire format (mirrored in web/src/lib/protocol.ts)
  internal/game/              rooms, hub, scoring, elimination
  internal/server/            WebSocket connection handling
web/                          Svelte 5 + Vite client
```

## Run it

Server (needs Go 1.24+):

```bash
cd server && go run ./cmd/gamenode -fill-wait 3s
```

Client, in dev mode (proxies `/ws` to the server on :8080):

```bash
cd web && npm install && npm run dev
```

Or build the client and let the game node serve it on http://localhost:8080:

```bash
cd web && npm run build && cd ../server && go run ./cmd/gamenode -static ../web/dist
```

Tests:

```bash
cd server && go test -race ./...
```

## Load testing

```bash
cd server && go run ./cmd/loadbot -n 2000 -ramp 5s -d 60s
```

It reports connections, messages per second, and the round-trip time of a
ping that goes through the room goroutine (so it measures room-loop latency,
not just the socket). Server counters are on `/metrics`; CPU and memory
profiles are on `http://localhost:6060/debug/pprof/`.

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

**Practice** is a solo 15/30/60-second speed test that runs entirely in the
browser, with no server connection. It scores the same way as a match and keeps
a personal best per test length in the browser.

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
  and rate-limits keys (25/s sustained, ~300 WPM). Clients also send the gap
  between keys, for timing-based anti-cheat later.
- **Nothing touches a database during a match.** `Hub.OnResult` is the hook
  for publishing finished games to a rating worker.

## Not built yet

- Matchmaking by rating across several game nodes (Redis), and a router that
  sends players to the node that owns their match.
- Accounts, OpenSkill ratings, match history (Postgres), fed from `OnResult`.
- Timing-based anti-cheat on the recorded key gaps.
- Mobile keyboard input.
