package search

import (
	"database/sql"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// SearchByRegexp performs a full scan with SQLite's REGEXP function, which is
// backed by Go's RE2 engine. The pattern is always bound as a parameter.
func SearchByRegexp(db *sql.DB, pattern string, caseSensitive bool, kind string, limit int) ([]core.Symbol, error) {
	if pattern == "" || limit <= 0 {
		return nil, nil
	}
	if !caseSensitive {
		pattern = "(?i)" + pattern
	}
	query := `SELECT symbol_id,name,qualified,kind,language,file,line,col,end_line,signature,parent_id,exported FROM symbols WHERE name REGEXP ?`
	args := []any{pattern}
	if kind != "" {
		query += ` AND kind=?`
		args = append(args, kind)
	}
	query += ` ORDER BY name LIMIT ?`
	args = append(args, limit)

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]core.Symbol, 0)
	for rows.Next() {
		s, err := scanSymbol(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
