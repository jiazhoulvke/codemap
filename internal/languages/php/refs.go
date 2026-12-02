package php

import (
	"sort"
	"strconv"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// callQueries are deliberately context-specific. A generic `(name) @id`
// matches namespaces, class names, parameters and locals as well as call
// targets, producing far too many false edges (verified by probing).
var callQueries = []string{
	`(function_call_expression (name) @id)`,
	`(member_call_expression (name) @id)`,
	`(scoped_call_expression (name) @id)`,
	`(object_creation_expression (name) @id)`,
}

// extractReferences builds syntax-level candidate edges from call sites.
func extractReferences(pkg, file string, src []byte, tree *gotreesitter.Tree, lang *gotreesitter.Language, symbols []core.Symbol, ranges map[string]symbolRange, starts []int, interfaces map[string]bool) []core.Reference {
	// Prefer concrete class/trait members over interface members when two
	// symbols share a name: $obj->greet() should land on the implementation,
	// not on the interface signature.
	nameToID := make(map[string]string, len(symbols))
	for _, s := range symbols {
		old, exists := nameToID[s.Name]
		newIsInterface := interfaces[containerOf(s.ID)]
		oldIsInterface := exists && interfaces[containerOf(old)]
		if !exists || (oldIsInterface && !newIsInterface) {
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
				// In C::foo() the query captures both C and foo as separate
				// matches. Only the second name child of the
				// scoped_call_expression is the call target.
				if pattern == `(scoped_call_expression (name) @id)` {
					parent := cap.Node.Parent()
					if parent == nil || parent.NamedChildCount() < 2 {
						continue
					}
					target := parent.NamedChild(1)
					if target == nil || target.StartByte() != cap.Node.StartByte() {
						continue
					}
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

// enclosingSymbol returns the smallest declaration range containing off.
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

// interfaceNames returns the set of interface/trait declaration names in the
// file. Members of these types are deprioritized during name resolution.
func interfaceNames(tree *gotreesitter.Tree, lang *gotreesitter.Language, src []byte) map[string]bool {
	out := make(map[string]bool)
	for _, pattern := range []string{
		"(interface_declaration (name) @n)",
		"(trait_declaration (name) @n)",
	} {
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
			out[string(match.Captures[0].Node.Text(src))] = true
		}
	}
	return out
}

// containerOf extracts the type name from a symbol ID of the form
// php:<pkg>#<Container>.<Name>, or "" for a top-level symbol.
func containerOf(id string) string {
	hash := strings.LastIndex(id, "#")
	if hash < 0 {
		return ""
	}
	tail := id[hash+1:]
	dot := strings.LastIndex(tail, ".")
	if dot < 0 {
		return ""
	}
	return tail[:dot]
}
