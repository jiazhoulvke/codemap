package python

import (
	"sort"
	"strconv"

	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// callQueries target only call sites. A generic `(identifier) @id` would
// match parameters, imports, attribute names and locals as well.
var callQueries = []string{
	`(call function: (identifier) @id)`,
	`(call function: (attribute attribute: (identifier) @id))`,
}

// extractReferences builds syntax-level candidate call edges.
func extractReferences(pkg, file string, src []byte, tree *gotreesitter.Tree, lang *gotreesitter.Language, symbols []core.Symbol, ranges map[string]symbolRange, starts []int) []core.Reference {
	nameToID := make(map[string]string, len(symbols))
	for _, s := range symbols {
		if _, ok := nameToID[s.Name]; !ok {
			nameToID[s.Name] = s.ID
		}
	}

	out := make([]core.Reference, 0)
	seen := make(map[string]bool)
	for _, pattern := range callQueries {
		q, err := gotreesitter.NewQuery(pattern, lang)
		if err != nil {
			continue
		}
		cursor := q.Exec(tree.RootNode(), lang, src)
		for {
			match, ok := cursor.NextMatch()
			if !ok {
				break
			}
			for _, cap := range match.Captures {
				if cap.Name != "id" {
					continue
				}
				name := string(cap.Node.Text(src))
				toID, found := nameToID[name]
				if !found {
					continue
				}
				off := cap.Node.StartByte()
				from := enclosingSymbol(symbols, ranges, off)
				line, col := positionFromBytes(starts, off)
				key := from + "|" + toID + "|" + strconv.Itoa(line) + ":" + strconv.Itoa(col)
				if seen[key] {
					continue
				}
				seen[key] = true
				out = append(out, core.Reference{
					FromSymbolID: from,
					ToSymbolID:   toID,
					File:         file,
					Line:         line,
					Col:          col,
					Kind:         "call",
					Role:         "read",
				})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Col < out[j].Col
	})
	return out
}

func enclosingSymbol(symbols []core.Symbol, ranges map[string]symbolRange, off uint32) string {
	best := ""
	var bestLen uint32 = ^uint32(0)
	for _, s := range symbols {
		r, ok := ranges[s.ID]
		if !ok || off < r.start || off >= r.end {
			continue
		}
		if l := r.end - r.start; l < bestLen {
			bestLen, best = l, s.ID
		}
	}
	return best
}
