package search

import (
	"database/sql"
	"encoding/json"

	"github.com/jiazhoulvke/codemap/internal/core"
)

func decodeMethods(raw string) []core.Method {
	var methods []core.Method
	if err := json.Unmarshal([]byte(raw), &methods); err != nil {
		return nil
	}
	return methods
}

func methodSubset(want, have []core.Method) bool {
	byName := make(map[string]core.Method, len(have))
	for _, m := range have {
		byName[m.Name] = m
	}
	for _, w := range want {
		h, ok := byName[w.Name]
		if !ok || h.Sum != w.Sum || h.Fingerprint != w.Fingerprint {
			return false
		}
	}
	return true
}

// FindImplementations returns type symbol IDs whose method sets satisfy the
// given interface. method_count is used as a coarse SQL filter; the exact
// per-method name/fingerprint/sum comparison happens in Go.
func FindImplementations(db *sql.DB, ifaceID string) ([]string, error) {
	var raw string
	err := db.QueryRow(`SELECT methods FROM method_sets WHERE type_symbol_id=?`, ifaceID).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	want := decodeMethods(raw)

	rows, err := db.Query(
		`SELECT type_symbol_id,methods FROM method_sets WHERE is_interface=0 AND method_count>=? ORDER BY type_symbol_id`,
		len(want),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var id, methodsRaw string
		if err := rows.Scan(&id, &methodsRaw); err != nil {
			return nil, err
		}
		if methodSubset(want, decodeMethods(methodsRaw)) {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}
