package db_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/CBelcianu/lastkey/server/internal/db"
	"github.com/CBelcianu/lastkey/server/internal/db/dbtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

func sqlFiles(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, sql := range files {
		fsys["migrations/"+name] = &fstest.MapFile{Data: []byte(sql)}
	}
	return fsys
}

func TestLoadMigrationsRejectsBadNumbering(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"gap":       {"0001_a.sql": "", "0003_c.sql": ""},
		"duplicate": {"0001_a.sql": "", "0001_b.sql": ""},
		"no number": {"init.sql": ""},
		"zero":      {"0000_a.sql": ""},
		"none":      {},
	} {
		if _, err := db.LoadMigrations(sqlFiles(files)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	ms, err := db.LoadMigrations(sqlFiles(map[string]string{"0002_b.sql": "", "0001_a.sql": ""}))
	if err != nil || len(ms) != 2 {
		t.Fatalf("two good migrations: %v", err)
	}
}

func tableExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var ok bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", name).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestOpenAppliesTheSchemaOnce(t *testing.T) {
	url := dbtest.NewEmpty(t)
	for range 2 { // the second Open finds nothing to do
		pool, err := db.Open(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"users", "sessions", "ratings", "games", "game_players"} {
			if !tableExists(t, pool, table) {
				t.Fatalf("table %s missing", table)
			}
		}
		var n int
		pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations").Scan(&n)
		if want, _ := db.LoadMigrations(db.MigrationFiles()); n != len(want) {
			t.Fatalf("%d migrations recorded, want %d", n, len(want))
		}
		pool.Close()
	}
}

// Neon's connection strings ask for channel binding, which older drivers
// passed to the server as an unknown setting, failing every connection.
func TestOpenAcceptsNeonConnectionStrings(t *testing.T) {
	url := dbtest.NewEmpty(t)
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	// "prefer", not Neon's "require": the test database may not use TLS.
	pool, err := db.Open(ctx, url+sep+"channel_binding=prefer")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
}

func TestNodesStartingTogetherMigrateOneAtATime(t *testing.T) {
	url := dbtest.NewEmpty(t)
	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pool, err := db.Open(ctx, url)
			if err == nil {
				pool.Close()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func emptyPool(t *testing.T) *pgxpool.Pool {
	pool, err := pgxpool.New(ctx, dbtest.NewEmpty(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestAFailingMigrationAppliesNothing(t *testing.T) {
	pool := emptyPool(t)
	err := db.Migrate(ctx, pool, sqlFiles(map[string]string{
		"0001_ok.sql":     "CREATE TABLE first (id int);",
		"0002_broken.sql": "CREATE TABLE second (id int); SELECT no_such_column FROM first;",
	}))
	if err == nil || !strings.Contains(err.Error(), "0002_broken.sql") {
		t.Fatalf("err = %v, want it to name the broken file", err)
	}
	if tableExists(t, pool, "first") || tableExists(t, pool, "schema_migrations") {
		t.Fatal("a failed run left part of its work behind")
	}
}

func TestMigrationHistoryMustMatchTheBuild(t *testing.T) {
	pool := emptyPool(t)
	v1 := sqlFiles(map[string]string{"0001_a.sql": "CREATE TABLE a (id int);"})
	if err := db.Migrate(ctx, pool, v1); err != nil {
		t.Fatal(err)
	}
	// A newer release added 0002; this older build still starts.
	if _, err := pool.Exec(ctx, "INSERT INTO schema_migrations (version, name) VALUES (2, '0002_new.sql')"); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, v1); err != nil {
		t.Fatalf("rolled-back build refused to start: %v", err)
	}
	// But a build whose 0001 is a different file is a mistake.
	renamed := sqlFiles(map[string]string{"0001_other.sql": "SELECT 1;"})
	if err := db.Migrate(ctx, pool, renamed); err == nil {
		t.Fatal("accepted a migration that was renamed after it was applied")
	}
}

// The schema enforces what accounts and results rely on.
func TestSchemaRules(t *testing.T) {
	pool := dbtest.New(t)
	exec := func(sql string, args ...any) error {
		_, err := pool.Exec(ctx, sql, args...)
		return err
	}
	var ada int64
	if err := pool.QueryRow(ctx, "INSERT INTO users (google_sub, username) VALUES ('g1', 'Ada') RETURNING id").Scan(&ada); err != nil {
		t.Fatal(err)
	}
	if exec("INSERT INTO users (google_sub, username) VALUES ('g2', 'ADA')") == nil {
		t.Error("usernames that differ only in case were both accepted")
	}

	must := func(sql string, args ...any) {
		t.Helper()
		if err := exec(sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	must("INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ('\\x01', $1, now() + interval '30 days')", ada)
	must(`INSERT INTO ratings (user_id, mode, state, score, display, provisional) VALUES ($1, 'royale', '{"mu":25,"sigma":8.3}', 0, 1500, true)`, ada)
	must("INSERT INTO games (id, mode, rated, rounds, ended_at) VALUES ('0193a0c0-0000-7000-8000-000000000001', 'royale', true, 3, now())")
	must("INSERT INTO game_players (game_id, placement, user_id, name) VALUES ('0193a0c0-0000-7000-8000-000000000001', 1, $1, 'Ada')", ada)

	// Deleting an account removes its sessions and ratings, and leaves its
	// past games with an anonymous player.
	must("DELETE FROM users WHERE id = $1", ada)
	var sessions, ratings, anonymous int
	pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM sessions), (SELECT count(*) FROM ratings), (SELECT count(*) FROM game_players WHERE user_id IS NULL)").
		Scan(&sessions, &ratings, &anonymous)
	if sessions != 0 || ratings != 0 || anonymous != 1 {
		t.Fatalf("after deleting the user: %d sessions, %d ratings, %d anonymous placements; want 0, 0, 1", sessions, ratings, anonymous)
	}
}
