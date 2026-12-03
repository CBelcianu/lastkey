package db

import "io/fs"

// Exported for the external tests in db_test.
var (
	Migrate        = migrate
	LoadMigrations = loadMigrations
)

// MigrationFiles returns the migrations embedded in the binary.
func MigrationFiles() fs.FS { return migrationFiles }
