-- A player who deleted their account keeps their place in past games, with
-- nothing left that identifies them: their seats lose the user ID (ON
-- DELETE SET NULL) and the name, and are marked so they show as "deleted
-- player" rather than as a guest.
ALTER TABLE game_players ADD COLUMN account_deleted boolean NOT NULL DEFAULT false;
