package typescript

import (
	"sort"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// extractSymbols converts gotreesitter declaration and signature facts into
// language-neutral symbols. Two facts may describe the same symbol (a method
// produces both a declaration and a signature); they are merged by ID.
// fullStarts/offset map fact byte positions onto whole-file coordinates; for
// plain sources pass lineStarts(source) and 0. Ranges stay relative to the
// parsed source so reference resolution against the same tree keeps working.
func extractSymbols(pkg string, file string, facts gotreesitter.FactSet, fullStarts []int, offset uint32) ([]core.Symbol, map[string][2]uint32) {
	starts := fullStarts
	byID := make(map[string]core.Symbol)
	ranges := make(map[string][2]uint32)

	add := func(name, container, kind, shape string, start, end uint32, sig string) {
		if name == "" || name == "_" {
			return
		}
		id := symbolID(pkg, container, name)
		if r, ok := ranges[id]; !ok || end-start > r[1]-r[0] {
			ranges[id] = [2]uint32{start, end}
		}
		line, col := positionFromBytes(starts, offset+start)
		endLine, _ := positionFromBytes(starts, offset+end)
		s := core.Symbol{
			ID:        id,
			Name:      name,
			Qualified: qualifiedName(pkg, container, name),
			Kind:      coreKind(kind, shape),
			Language:  tsLanguage,
			File:      file,
			Line:      line,
			Col:       col,
			EndLine:   endLine,
			Signature: sig,
			Exported:  exportedByTS(container),
		}
		if container != "" {
			s.ParentID = symbolID(pkg, "", container)
		}
		// Prefer the richer record (the one with a signature or a more
		// specific kind) when the ID was already emitted.
		if old, ok := byID[id]; ok {
			if old.Signature == "" && sig != "" {
				old.Signature = sig
			}
			if old.Kind == "" || old.Kind == "type" {
				old.Kind = s.Kind
			}
			byID[id] = old
			return
		}
		byID[id] = s
	}

	for _, d := range facts.Declarations {
		add(d.Name, d.Container, d.Kind, d.Shape, d.StartByte, d.EndByte, "")
	}
	for _, s := range facts.Signatures {
		sig := signatureText(s)
		add(s.Name, s.Container, "function", "", s.StartByte, s.EndByte, sig)
	}

	out := make([]core.Symbol, 0, len(byID))
	for _, s := range byID {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, ranges
}

func qualifiedName(pkg, container, name string) string {
	q := name
	if container != "" {
		q = container + "." + name
	}
	if pkg != "" {
		return pkg + "." + q
	}
	return q
}

// signatureText builds a stable, human-readable signature from a signature
// fact. Parameter/result type text is joined without grammar punctuation.
func signatureText(s gotreesitter.SignatureFact) string {
	var b strings.Builder
	b.WriteString("function ")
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
			b.WriteString(": ")
			b.WriteString(strings.Join(parts, ", "))
		}
	}
	return b.String()
}
