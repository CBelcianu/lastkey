# Profile stats: design

Status: **built.**

Profiles show each player's typing speed: the best and the average, per game
type and per device. Averages stay cheap however many results a player has,
because they come from running totals kept up to date as results are saved,
never from scanning past results.

## Goals

- For every **game type** and **device**, a profile shows best WPM, average
  WPM, average accuracy and the number of results.
- Showing a profile costs the same for a player with ten results as for one
  with 100,000 practice runs: one row per game type and device.
- Numbers on a profile are as trustworthy as ratings: the server measures
  them, and cheating can't set a best.
- New game types need no changes to shared code (see
  [accounts-and-ratings.md](accounts-and-ratings.md), "The extension point").
- Nothing on the game path waits on the database.

Not in scope: leaderboards by speed (they can come later from the same
totals), "recent form" averages, charts, importing a guest's browser bests.

## 1. What is measured

**Game types.**

| Type | Key | What counts |
|---|---|---|
| A rated mode, such as Battle royale | the mode ID (`royale`) | quick play only; private rooms are casual and easy to stage |
| Practice | `practice-15`, `practice-30`, `practice-60` | signed-in practice runs, by length |

A mode that registers for ratings gets stats with no other change. The
practice lengths are one list in the server (`game.PracticeLengths`); adding
a length is one entry, and the client reads the list from `/api/practice`,
which needs no database.

**Devices.** Two buckets, keyboard and touch screen, from the same join flag
that shows the phone icon (`JoinTouch`). A player who switches devices has
separate stats in each.

**A result** is one battle royale round, or one practice run.

- **WPM**: correct characters ÷ 5 per minute, timed by the server's clock.
  Matches already score this way.
- **Accuracy**: correct keystrokes ÷ typed keystrokes, with backspaces not
  counted. It is kept in hundredths of a percent (0 to 10,000) everywhere:
  on the wire, in results and in the database.

**What doesn't count.**

- Guests' results: guests have no profile.
- Every round of a game in which the player was **disqualified**, including
  rounds before the disqualification.
- Rounds in which the player typed **no correct characters** (away from the
  keyboard). Slow rounds count, even ones that eliminated the player.
- Practice runs that didn't reach the end of their time (restarted, left, or
  the connection dropped).
- A round or run **flagged for review** by the anti-cheat counts toward the
  average but can't set a best, so an unchecked 300 WPM never tops a profile.

Stats start when this ships: no speeds were stored before, so there is
nothing to backfill.

## 2. Practice on the server

Today practice runs entirely in the browser, so its numbers could be forged.
For signed-in players it moves to the server, scored like a match.

- The client joins with a new mode, `ModePractice`, and the length in
  seconds. The server answers with a `Practice` message holding the text it
  picked, and ends the run with `PracticeEnd`, the score. About 2,000
  characters covers 60 seconds at any human speed, so no more text is sent
  mid-run.
- The clock starts when the first key arrives and the run ends after the
  length in server time. Keys go through the same anti-cheat as a match.
- A dropped connection discards the run. One game at a time per account,
  as for matches (a second tab closes the first).
- The screen looks and works as it does now (Tab restarts, Esc for menu).

Guests keep the browser-only practice and its local bests. When a guest signs
in, those bests aren't imported, because they can't be checked; they stay
visible in that browser's practice screen.

## 3. Data model

```sql
-- Every round that counts, from quick-play games, for signed-in seats.
CREATE TABLE round_results (
    game_id   uuid     NOT NULL,
    placement smallint NOT NULL,  -- the seat in game_players
    round     smallint NOT NULL,
    wpm       smallint NOT NULL,
    accuracy  smallint NOT NULL,  -- hundredths of a percent, 0..10000
    touch     boolean  NOT NULL,
    flagged   boolean  NOT NULL,  -- anti-cheat flagged this round for review
    PRIMARY KEY (game_id, placement, round),
    FOREIGN KEY (game_id, placement) REFERENCES game_players ON DELETE CASCADE
);

-- Running totals: one row per player, game type and device.
CREATE TABLE player_stats (
    user_id       bigint   NOT NULL REFERENCES users ON DELETE CASCADE,
    kind          text     NOT NULL,  -- a mode ID or practice-<seconds>
    touch         boolean  NOT NULL,
    results       integer  NOT NULL,
    wpm_sum       bigint   NOT NULL,
    accuracy_sum  bigint   NOT NULL,
    best_wpm      smallint,           -- NULL until an unflagged result
    best_accuracy smallint,
    best_at       timestamptz,
    best_game     uuid,               -- the game of a best match round
    last_run      uuid,               -- the last practice run added
    PRIMARY KEY (user_id, kind, touch)
);
```

The average is `wpm_sum / results`, worked out when a profile is read. A new
result is one `INSERT ... ON CONFLICT DO UPDATE` that adds to the sums and
replaces the best if it is higher.

Only rounds that count are kept, so the totals can be rebuilt from them.
Practice keeps only the totals and the best run's details: at one row update
per run, a player's 100,000th practice costs the same as their first. Match
rounds are also kept as rows, since games are already saved, which allows
recomputing the totals and auditing a best.

**Deleting an account** deletes its `player_stats` rows (cascade). Its round
results stay in game history without the user, like its seats in
`game_players`.

## 4. Saving (inside `results`)

The existing pipeline does the work; nothing new waits on the database.

- `game.Result` gains each round's results per placement (WPM, accuracy,
  touch, whether the anti-cheat flagged that round). The room already has
  these when a round ends.
- A finished practice run reaches the same `Recorder` through
  `Hub.OnPractice` and `RecordPractice`, with a run ID (UUIDv7) made by the
  game node.
- The worker writes a game's `round_results` and its `player_stats` updates
  in the **same transaction** as `games` and `game_players`, so a game is
  saved with its stats or not at all.
- **No double counting.** A retry after a save that did commit fails on the
  game's primary key and changes nothing. A practice run has no row of its
  own, so its totals row remembers `last_run` and the update skips a run it
  has already added. One account plays one run at a time, so the last run is
  enough.
- `player_stats` rows are locked in `(user_id, kind, touch)` order, like
  `ratings`, so two games can't deadlock.

## 5. Showing it

`GET /api/users/{name}` gains a `stats` list: kind, its name, whether it is
practice, touch, results, average WPM and accuracy, and the best with its
date and game. Rated modes come first, then practice by length. It is
cached for 60 seconds like the rest of the profile.

The profile shows a "Speed" table under the rating cards: one row per game
type, with Best, Average and Accuracy, and the number of results under the
type's name. Keyboard / Touch screen tabs appear when the player has results
on both, opening on the one with more; a game type with no results has no
row. A best from a match links to its game.

Stats are public, like ratings. The privacy notice gains a line saying the
game stores practice results and per-round speeds for signed-in players.

## 6. Build order

Each step ships on its own.

1. **Mock** the profile section on the design canvas.
2. **Server practice** for signed-in players: `ModePractice`, server-picked
   text, scoring and anti-cheat. It looks the same as today.
3. **Storing**: per-round results from rooms, practice results, the two
   tables, the totals, and the privacy notice line.
4. **Profile section**, from the mock.
