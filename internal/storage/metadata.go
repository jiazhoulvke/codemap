package storage

import (
	"database/sql"
	"fmt"
)

// GetMeta returns one metadata value. Missing keys return an empty string.
func GetMeta(db *sql.DB, key string) (string, error) {
	var value string
	err := db.QueryRow(`SELECT value FROM metadata WHERE key=?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("storage: get metadata %q: %w", key, err)
	}
	return value, nil
}

// SetMeta writes one metadata value, inserting or replacing as needed.
func SetMeta(db *sql.DB, key, value string) error {
	_, err := db.Exec(
		`INSERT INTO metadata(key,value) VALUES(?,?) `+
			`ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		key, value,
	)
	if err != nil {
		return fmt.Errorf("storage: set metadata %q: %w", key, err)
	}
	return nil
}

// AllMeta returns the full metadata map.
func AllMeta(db *sql.DB) (map[string]string, error) {
	rows, err := db.Query(`SELECT key,value FROM metadata ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("storage: list metadata: %w", err)
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}
