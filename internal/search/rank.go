package search

import (
	"database/sql"
	"sort"
	"strings"
	"unicode"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// fuzzyScore is an fzf-V2 style scorer: boundary and camel-case matches earn
// bonuses, consecutive matches earn a bonus, and gaps are penalized.
func fuzzyScore(pattern, text string) (int, bool) {
	p, t := []rune(pattern), []rune(text)
	if len(p) == 0 {
		return 0, true
	}
	score := 0
	ti := 0
	last := -2
	for _, pc := range p {
		found := -1
		for ; ti < len(t); ti++ {
			if t[ti] == pc {
				found = ti
				ti++
				break
			}
		}
		if found < 0 {
			return 0, false
		}
		if found == 0 || !unicode.IsLetter(t[found-1]) {
			score += 10
		}
		if unicode.IsUpper(pc) && unicode.IsLower(t[found]) {
			score += 5
		}
		if found == last+1 {
			score += 5
		}
		last = found
	}
	score -= last - len(p) + 1
	return score, true
}

// SearchFuzzy scans the symbols table and ranks candidates with fuzzyScore.
func SearchFuzzy(db *sql.DB, query string, caseSensitive bool, kind string, limit int) ([]core.Symbol, error) {
	if query == "" || limit <= 0 {
		return nil, nil
	}
	rows, err := db.Query(
		`SELECT symbol_id,name,qualified,kind,language,file,line,col,end_line,signature,parent_id,exported FROM symbols`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type scored struct {
		symbol core.Symbol
		score  int
	}
	results := make([]scored, 0)
	pattern, text := query, ""
	for rows.Next() {
		s, err := scanSymbol(rows)
		if err != nil {
			return nil, err
		}
		if kind != "" && s.Kind != kind {
			continue
		}
		text = s.Name
		if !caseSensitive {
			pattern, text = strings.ToLower(query), strings.ToLower(text)
		} else {
			pattern = query
		}
		score, ok := fuzzyScore(pattern, text)
		if !ok {
			continue
		}
		results = append(results, scored{s, score})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].score == results[j].score {
			return results[i].symbol.ID < results[j].symbol.ID
		}
		return results[i].score > results[j].score
	})
	if len(results) > limit {
		results = results[:limit]
	}
	out := make([]core.Symbol, 0, len(results))
	for _, r := range results {
		out = append(out, r.symbol)
	}
	return out, nil
}
