// Package db connects to Postgres and brings its schema up to date. It knows
// nothing about the tables themselves: the modules that own them (accounts,
// results) write their own SQL against the pool Open returns.
//
// The schema is the numbered SQL files in migrations/, embedded in the
// binary. Open applies the ones the database hasn't seen, so a deploy
// migrates itself.
package db

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Pool limits. The free Neon tier is small and sleeps when idle; a few
// connections are plenty for one game node, and idle ones close after a
// minute, so a quiet node holds no connections.
const (
	maxConns        = 4
	maxConnIdleTime = time.Minute
	maxConnLifetime = 30 * time.Minute
)

// Open connects to the database at url (a postgres:// URL or a key=value
// connection string) and applies any pending migrations. Use a direct
// connection string rather than a transaction pooler's: the pool is small
// already, and pgx caches prepared statements per connection, which works
// through a transaction pooler only if it tracks them.
//
// Open fails if the database can't be reached before ctx is done; callers
// decide whether to run without it.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("db: parse connection string: %w", err)
	}
	cfg.MaxConns = maxConns
	cfg.MinConns = 0
	cfg.MaxConnIdleTime = maxConnIdleTime
	cfg.MaxConnLifetime = maxConnLifetime
	if cfg.ConnConfig.RuntimeParams["application_name"] == "" {
		cfg.ConnConfig.RuntimeParams["application_name"] = "lastkey"
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("db: %w", err)
	}
	if err := migrate(ctx, pool, migrationFiles); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// migrationLockKey identifies LastKey's migration lock among Postgres
// advisory locks, so game nodes starting together migrate one at a time.
const migrationLockKey int64 = 0x4c6173744b6579 // "LastKey"

type migration struct {
	version int
	name    string // file name, e.g. 0001_accounts_and_ratings.sql
	sql     string
}

// migrate applies the migrations in fsys that the database hasn't recorded,
// in version order, all in one transaction: either every pending migration
// applies or none does. Versions the database has but fsys lacks (from a
// newer release, before a rollback) are left alone.
func migrate(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) error {
	migrations, err := loadMigrations(fsys)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// Held until the transaction ends.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrationLockKey); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
			version    integer PRIMARY KEY,
			name       text NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
			return err
		}
		applied := map[int]string{}
		rows, err := tx.Query(ctx, "SELECT version, name FROM schema_migrations")
		if err != nil {
			return err
		}
		var v int
		var name string
		if _, err := pgx.ForEachRow(rows, []any{&v, &name}, func() error {
			applied[v] = name
			return nil
		}); err != nil {
			return err
		}

		for _, m := range migrations {
			if was, ok := applied[m.version]; ok {
				if was != m.name {
					return fmt.Errorf("migration %d was applied as %s, but this build calls it %s", m.version, was, m.name)
				}
				continue
			}
			// No arguments, so pgx uses the simple protocol, which runs a
			// file of several statements.
			if _, err := tx.Exec(ctx, m.sql); err != nil {
				return fmt.Errorf("%s: %w", m.name, err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version, name) VALUES ($1, $2)", m.version, m.name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("db: migrate: %w", err)
	}
	return nil
}

// loadMigrations reads the NNNN_name.sql files in fsys's migrations
// directory. Versions must run 1, 2, 3... with no gaps or duplicates, so a
// merge mistake fails at startup and in tests rather than half-applying.
func loadMigrations(fsys fs.FS) ([]migration, error) {
	names, err := fs.Glob(fsys, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, p := range names {
		file := path.Base(p)
		num, _, ok := strings.Cut(file, "_")
		v, err := strconv.Atoi(num)
		if !ok || err != nil || v <= 0 {
			return nil, fmt.Errorf("db: migration %s: name must be NNNN_description.sql", file)
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: file, sql: string(b)})
	}
	slices.SortFunc(out, func(a, b migration) int { return a.version - b.version })
	for i, m := range out {
		if m.version != i+1 {
			return nil, fmt.Errorf("db: migration %s: expected version %d (versions must run 1, 2, 3... without gaps or duplicates)", m.name, i+1)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("db: no migrations found")
	}
	return out, nil
}
