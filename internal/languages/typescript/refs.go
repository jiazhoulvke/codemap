package typescript

import (
	"sort"
	"strconv"

	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// extractReferences builds syntax-level candidate edges. Every identifier
// occurrence becomes a use reference to the symbol with the same name in the
// same package; a later semantic pass (tsserver) corrects false positives.
// ranges maps symbol ID to its [start,end] byte span within src. fullStarts
// is the line-start table of the whole file and offset is src's start byte in
// that file; for plain source files offset=0 and fullStarts=lineStarts(src).
// They let a .vue script block report positions relative to the whole SFC.
func extractReferences(pkg, file string, src []byte, tree *gotreesitter.Tree, lang *gotreesitter.Language, symbols []core.Symbol, ranges map[string][2]uint32, fullStarts []int, offset uint32) []core.Reference {
	starts := fullStarts
	q, err := gotreesitter.NewQuery(`(identifier) @id`, lang)
	if err != nil {
		return nil
	}
	cursor := q.Exec(tree.RootNode(), lang, src)
	nameToID := make(map[string]string, len(symbols))
	for _, s := range symbols {
		if _, ok := nameToID[s.Name]; !ok {
			nameToID[s.Name] = s.ID
		}
	}

	out := make([]core.Reference, 0)
	seen := make(map[string]bool)
	for {
		match, ok := cursor.NextMatch()
		if !ok {
			break
		}
		for _, cap := range match.Captures {
			n := cap.Node
			name := string(n.Text(src))
			toID, found := nameToID[name]
			if !found {
				continue
			}
			off := n.StartByte()
			from := enclosingSymbol(symbols, ranges, off)
			if from == toID && ranges[toID][0] <= off && off < ranges[toID][1] {
				continue // the declaration's own name
			}
			line, col := positionFromBytes(starts, offset+off)
			key := from + "|" + toID + "|" + file + "|" + strconv.Itoa(line) + ":" + strconv.Itoa(col)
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
				Kind:         "use",
				Role:         "read",
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Col < out[j].Col
	})
	return out
}

// enclosingSymbol returns the smallest declaration range containing off.
func enclosingSymbol(symbols []core.Symbol, ranges map[string][2]uint32, off uint32) string {
	best := ""
	var bestLen uint32 = ^uint32(0)
	for _, s := range symbols {
		r, ok := ranges[s.ID]
		if !ok || off < r[0] || off >= r[1] {
			continue
		}
		if l := r[1] - r[0]; l < bestLen {
			bestLen, best = l, s.ID
		}
	}
	return best
}
