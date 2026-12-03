// Package dbtest gives tests their own Postgres database.
//
// Tests that need a database call New. Each call creates a fresh, migrated
// database on the server named by LASTKEY_TEST_DATABASE_URL and drops it
// when the test ends, so tests can run in parallel and never see each
// other's rows. Without the variable, the test is skipped.
//
// Start a server for tests with:
//
//	docker run -d --rm --name lastkey-pg -p 55432:5432 \
//	    -e POSTGRES_HOST_AUTH_METHOD=trust postgres:16-alpine
//	export LASTKEY_TEST_DATABASE_URL=postgres://postgres@localhost:55432/postgres
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// EnvVar names the server tests create their databases on. Its URL must be
// a postgres:// URL for a role that may create databases.
const EnvVar = "LASTKEY_TEST_DATABASE_URL"

// New returns a pool on a fresh database with every migration applied.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, err := db.Open(context.Background(), NewEmpty(t))
	if err != nil {
		t.Fatalf("dbtest: %v", err)
	}
	t.Cleanup(pool.Close) // runs before NewEmpty's drop: cleanups run last first
	return pool
}

// NewEmpty creates a fresh, empty database and returns its URL, for tests of
// migrations themselves.
func NewEmpty(t testing.TB) string {
	t.Helper()
	server := os.Getenv(EnvVar)
	if server == "" {
		t.Skipf("set %s to run tests against Postgres (see package dbtest)", EnvVar)
	}
	u, err := url.Parse(server)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("dbtest: %s must be a postgres:// URL", EnvVar)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, server)
	if err != nil {
		t.Fatalf("dbtest: connect to %s: %v", EnvVar, err)
	}
	defer admin.Close(ctx)

	suffix := make([]byte, 6)
	rand.Read(suffix)
	name := "lastkey_test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("dbtest: create database: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		conn, err := pgx.Connect(ctx, server)
		if err != nil {
			t.Errorf("dbtest: drop %s: %v", name, err)
			return
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("dbtest: drop %s: %v", name, err)
		}
	})

	u.Path = "/" + name
	return u.String()
}
