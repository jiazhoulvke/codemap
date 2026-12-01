package storage

import (
	"database/sql"
	"fmt"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// DeletePackage removes all index data belonging to one package. It is used
// when a package disappears from disk.
func DeletePackage(db *sql.DB, pkgPath string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.Query(`SELECT path FROM files WHERE pkg_path=?`, pkgPath)
	if err != nil {
		return err
	}
	files := make([]string, 0)
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			rows.Close()
			return err
		}
		files = append(files, f)
	}
	rows.Close()
	for _, f := range files {
		if _, err := tx.Exec(`DELETE FROM refs WHERE file=?`, f); err != nil {
			return err
		}
	}

	msRows, err := tx.Query(`SELECT type_symbol_id FROM method_sets`)
	if err != nil {
		return err
	}
	msIDs := make([]string, 0)
	for msRows.Next() {
		var id string
		if err := msRows.Scan(&id); err != nil {
			msRows.Close()
			return err
		}
		msIDs = append(msIDs, id)
	}
	msRows.Close()
	for _, id := range msIDs {
		_, pkg, _, ok := core.ParseID(id)
		if ok && pkg == pkgPath {
			if _, err := tx.Exec(`DELETE FROM method_sets WHERE type_symbol_id=?`, id); err != nil {
				return err
			}
		}
	}

	for _, stmt := range []string{
		`DELETE FROM symbols WHERE pkg_path=?`,
		`DELETE FROM files WHERE pkg_path=?`,
		`DELETE FROM packages WHERE pkg_path=?`,
	} {
		if _, err := tx.Exec(stmt, pkgPath); err != nil {
			return fmt.Errorf("storage: delete package %q: %w", pkgPath, err)
		}
	}
	return tx.Commit()
}
