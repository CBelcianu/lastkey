-- Typing speeds for profiles (docs/profile-stats.md). Accuracy is in
-- hundredths of a percent: correct keystrokes per 10,000 typed.

-- Every round that counts toward a signed-in player's stats, from quick-play
-- games of a rated mode. The totals in player_stats can be rebuilt from it.
CREATE TABLE round_results (
    game_id   uuid     NOT NULL,
    placement smallint NOT NULL,                -- the seat in game_players
    round     smallint NOT NULL,
    wpm       smallint NOT NULL,
    accuracy  smallint NOT NULL,                -- 0..10000
    touch     boolean  NOT NULL,                -- typed on a touch screen
    flagged   boolean  NOT NULL,                -- the anti-cheat flagged it for review
    PRIMARY KEY (game_id, placement, round),
    FOREIGN KEY (game_id, placement) REFERENCES game_players ON DELETE CASCADE
);

-- Running totals: one row per player, game type and device. kind is a mode
-- ID or practice-<seconds>. The average is wpm_sum / results.
CREATE TABLE player_stats (
    user_id       bigint   NOT NULL REFERENCES users ON DELETE CASCADE,
    kind          text     NOT NULL,
    touch         boolean  NOT NULL,
    results       integer  NOT NULL,
    wpm_sum       bigint   NOT NULL,
    accuracy_sum  bigint   NOT NULL,
    best_wpm      smallint,                     -- NULL until an unflagged result
    best_accuracy smallint,
    best_at       timestamptz,
    best_game     uuid,                         -- the game of a best match round
    last_run      uuid,                         -- the last practice run added
    PRIMARY KEY (user_id, kind, touch)
);
