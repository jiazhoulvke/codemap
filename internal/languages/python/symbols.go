package python

import (
	"sort"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// symbolRange holds a symbol's byte span in the source file, used for
// reference enclosure checks.
type symbolRange struct {
	start uint32
	end   uint32
}

// extractSymbols converts declaration and signature facts into core.Symbols.
// Python's grammar-owned rules already produce dotted Container paths, so no
// AST Parent() walk is needed (unlike PHP).
func extractSymbols(pkg, file string, src []byte, facts gotreesitter.FactSet, lang *gotreesitter.Language, starts []int, tree *gotreesitter.Tree) ([]core.Symbol, map[string]symbolRange) {
	byID := make(map[string]core.Symbol)
	ranges := make(map[string]symbolRange)

	add := func(name, container, kind, shape, sig string, start, end uint32) {
		if name == "" || name == "_" {
			return
		}
		id := symbolID(pkg, container, name)
		if r, ok := ranges[id]; !ok || end-start > r.end-r.start {
			ranges[id] = symbolRange{start: start, end: end}
		}
		line, col := positionFromBytes(starts, start)
		endLine, _ := positionFromBytes(starts, end)
		s := core.Symbol{
			ID:        id,
			Name:      name,
			Qualified: qualifiedName(pkg, container, name),
			Kind:      kindOf(kind, shape),
			Language:  pythonLanguage,
			File:      file,
			Line:      line,
			Col:       col,
			EndLine:   endLine,
			Signature: sig,
			// Python has no compile-time visibility; underscore prefix is the
			// conventional private marker.
			Exported: !strings.HasPrefix(name, "_"),
		}
		if container != "" {
			s.ParentID = symbolID(pkg, "", container)
		}
		if old, ok := byID[id]; ok {
			if old.Signature == "" && sig != "" {
				old.Signature = sig
			}
			if old.Kind == "type" && s.Kind != "type" {
				old.Kind = s.Kind
			}
			byID[id] = old
			return
		}
		byID[id] = s
	}

	for _, d := range facts.Declarations {
		add(d.Name, d.Container, d.Kind, d.Shape, "", d.StartByte, d.EndByte)
	}
	for _, s := range facts.Signatures {
		add(s.Name, s.Container, s.Kind, "", signatureText(s), s.StartByte, s.EndByte)
	}

	out := make([]core.Symbol, 0, len(byID))
	for _, s := range byID {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, ranges
}

// signatureText builds a stable, human-readable signature from a signature
// fact, used for both Symbol.Signature and the ExportHash parts.
func signatureText(s gotreesitter.SignatureFact) string {
	var b strings.Builder
	b.WriteString(s.Kind)
	b.WriteByte(' ')
	b.WriteString(s.Name)
	b.WriteByte('(')
	for i, p := range s.Parameters {
		if i > 0 {
			b.WriteString(", ")
		}
		if p.Name != "" {
			b.WriteString(p.Name)
		}
		if p.Type != "" {
			if p.Name != "" {
				b.WriteString(": ")
			}
			b.WriteString(p.Type)
		}
	}
	b.WriteByte(')')
	if len(s.Results) > 0 {
		parts := make([]string, 0, len(s.Results))
		for _, r := range s.Results {
			if r.Type != "" {
				parts = append(parts, r.Type)
			} else if r.Name != "" {
				parts = append(parts, r.Name)
			}
		}
		if len(parts) > 0 {
			b.WriteString(" -> ")
			b.WriteString(strings.Join(parts, ", "))
		}
	}
	return b.String()
}
