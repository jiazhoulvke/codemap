package search

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// ErrNotFound indicates a query resolved to no symbol.
var ErrNotFound = errors.New("symbol not found")

// AmbiguityError carries candidate IDs so the CLI can print a disambiguation
// hint. Callers should use errors.As to detect it.
type AmbiguityError struct {
	Candidates []string
}

func (e *AmbiguityError) Error() string {
	return fmt.Sprintf("ambiguous symbol: %d candidates", len(e.Candidates))
}

// ResolveSymbol maps a user-supplied name to a canonical symbol ID.
// Accepted forms: full symbol_id, Name, pkg.Name, Type.Method.
// --id and --pkg can narrow the search explicitly.
func ResolveSymbol(db *sql.DB, input, id, pkg string) (string, error) {
	if id != "" {
		if !core.ValidateID(id) {
			return "", fmt.Errorf("invalid --id %q", id)
		}
		return id, nil
	}
	if core.ValidateID(input) {
		return input, nil
	}

	query := `SELECT symbol_id FROM symbols WHERE name=? OR qualified=? OR instr(symbol_id,?)>0`
	args := []any{input, input, input}
	if pkg != "" {
		query += ` AND pkg_path=?`
		args = append(args, pkg)
	}
	query += ` ORDER BY symbol_id LIMIT 50`
	rows, err := db.Query(query, args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	candidates := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		candidates = append(candidates, id)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch len(candidates) {
	case 0:
		return "", ErrNotFound
	case 1:
		return candidates[0], nil
	default:
		return "", &AmbiguityError{Candidates: candidates}
	}
}
