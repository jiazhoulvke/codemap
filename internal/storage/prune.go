package storage

import (
	"database/sql"
	"fmt"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// PrunePackages removes all index data for packages not present in keep.
// A full rebuild uses it to eliminate ghost entries left by files that were
// deleted from disk while the index was stale.
func PrunePackages(db *sql.DB, keep []string) error {
	keepSet := make(map[string]bool, len(keep))
	for _, p := range keep {
		keepSet[p] = true
	}

	// Collect every package path referenced anywhere in the index.
	paths := make(map[string]bool)
	for _, query := range []string{
		`SELECT pkg_path FROM packages`,
		`SELECT DISTINCT pkg_path FROM files`,
		`SELECT DISTINCT pkg_path FROM symbols`,
	} {
		rows, err := db.Query(query)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return err
			}
			paths[p] = true
		}
		rows.Close()
	}

	// External dependency packages persist only method sets (no packages,
	// files or symbols rows). Parse their IDs so a full rebuild with
	// --index-deps disabled can prune those stale external method sets too.
	msRows, err := db.Query(`SELECT type_symbol_id FROM method_sets`)
	if err != nil {
		return err
	}
	for msRows.Next() {
		var id string
		if err := msRows.Scan(&id); err != nil {
			msRows.Close()
			return err
		}
		if _, pkg, _, ok := core.ParseID(id); ok && pkg != "" {
			paths[pkg] = true
		}
	}
	msRows.Close()

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for path := range paths {
		if keepSet[path] {
			continue
		}
		if err := prunePackageTx(tx, path); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func prunePackageTx(tx *sql.Tx, pkgPath string) error {
	// Remove references emitted from any file of the ghost package.
	files, err := tx.Query(`SELECT path FROM files WHERE pkg_path=?`, pkgPath)
	if err != nil {
		return err
	}
	ghostFiles := make([]string, 0)
	for files.Next() {
		var f string
		if err := files.Scan(&f); err != nil {
			files.Close()
			return err
		}
		ghostFiles = append(ghostFiles, f)
	}
	files.Close()
	for _, f := range ghostFiles {
		if _, err := tx.Exec(`DELETE FROM refs WHERE file=?`, f); err != nil {
			return err
		}
	}

	// Method sets whose symbol ID belongs to the ghost package.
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
			return fmt.Errorf("storage: prune package %q: %w", pkgPath, err)
		}
	}
	return nil
}
