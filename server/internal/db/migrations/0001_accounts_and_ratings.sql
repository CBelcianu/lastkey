-- Accounts, ratings and game history: docs/accounts-and-ratings.md, section 4.
-- The accounts module owns users and sessions; the results module owns
-- ratings, games and game_players.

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

-- One row per player per mode. state belongs to the mode's rating model; the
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
    game_id        uuid NOT NULL REFERENCES games ON DELETE CASCADE,
    placement      smallint NOT NULL,           -- 1 = winner
    user_id        bigint REFERENCES users ON DELETE SET NULL, -- NULL: guest or deleted
    name           text NOT NULL,               -- name shown in that game
    disqualified   boolean NOT NULL DEFAULT false,
    flags          jsonb,                       -- anti-cheat flags, if any
    state_before   jsonb,                       -- rated, signed-in players only
    state_after    jsonb,
    display_before integer,
    display_after  integer,
    PRIMARY KEY (game_id, placement)
);
CREATE INDEX game_players_user ON game_players (user_id, game_id);
