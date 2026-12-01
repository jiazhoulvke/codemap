package storage

import (
	"database/sql"
	"embed"
	"fmt"
	"strconv"
)

// CurrentSchemaVersion is the schema version this binary understands.
const CurrentSchemaVersion = 1

//go:embed schema.sql
var schemaFS embed.FS

// Migrate applies the schema to a database and records the version.
// It refuses to downgrade a database written by a newer tool.
func Migrate(db *sql.DB) error {
	schema, err := schemaFS.ReadFile("schema.sql")
	if err != nil {
		return fmt.Errorf("storage: read embedded schema: %w", err)
	}
	// The metadata table must exist before the version can be read. This is
	// safe to run on every open; IF NOT EXISTS keeps it idempotent.
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS metadata (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("storage: ensure metadata table: %w", err)
	}

	version := 0
	var raw string
	err = db.QueryRow(`SELECT value FROM metadata WHERE key='schema_version'`).Scan(&raw)
	switch {
	case err == nil:
		version, err = strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("storage: bad schema_version %q: %w", raw, err)
		}
	case err == sql.ErrNoRows:
		// fresh database
	default:
		return fmt.Errorf("storage: read schema_version: %w", err)
	}
	if version > CurrentSchemaVersion {
		return fmt.Errorf("storage: database schema version %d is newer than supported %d", version, CurrentSchemaVersion)
	}
	if version == 0 {
		if _, err := db.Exec(string(schema)); err != nil {
			return fmt.Errorf("storage: apply schema: %w", err)
		}
	}
	if _, err := db.Exec(
		`INSERT INTO metadata(key,value) VALUES('schema_version',?) `+
			`ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		strconv.Itoa(CurrentSchemaVersion),
	); err != nil {
		return fmt.Errorf("storage: record schema version: %w", err)
	}
	return nil
}
