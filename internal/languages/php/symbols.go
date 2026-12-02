package php

import (
	"sort"

	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// symbolRange holds a symbol's byte span in the source file, used for
// reference enclosure checks.
type symbolRange struct {
	start uint32
	end   uint32
}

// extractSymbols converts declaration facts into core.Symbols. Method facts
// have no container (the rule gate drops container fields), so containers are
// recovered by walking Parent() to the owning class/interface/trait. Constants
// and namespace names are recovered with separate queries because the fact
// rules cannot see them.
func extractSymbols(pkg, file string, src []byte, facts gotreesitter.FactSet, lang *gotreesitter.Language, starts []int, tree *gotreesitter.Tree) ([]core.Symbol, map[string]symbolRange) {
	byID := make(map[string]core.Symbol)
	ranges := make(map[string]symbolRange)

	add := func(name, container, kind, shape string, start, end uint32, sig string) {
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
			Language:  phpLanguage,
			File:      file,
			Line:      line,
			Col:       col,
			EndLine:   endLine,
			Signature: sig,
			Exported:  true, // PHP has no package-private visibility at file level
		}
		if container != "" {
			s.ParentID = symbolID(pkg, "", container)
		}
		if old, ok := byID[id]; ok {
			if old.Signature == "" && sig != "" {
				old.Signature = sig
			}
			byID[id] = old
			return
		}
		byID[id] = s
	}

	for _, d := range facts.Declarations {
		// Method facts carry no container (the rule gate drops container
		// fields). Skip them here; they are re-emitted with a qualified ID
		// in the AST pass below.
		if d.Kind == "method" {
			continue
		}
		add(d.Name, d.Container, d.Kind, d.Shape, d.StartByte, d.EndByte, "")
	}

	// Recover method containers from the AST. The direct Parent() of a
	// method_declaration is declaration_list; the class/interface/trait is
	// one level above that.
	{
		q, qerr := gotreesitter.NewQuery("(method_declaration) @m", lang)
		if qerr == nil {
			cursor := q.Exec(tree.RootNode(), lang, src)
			for {
				match, ok := cursor.NextMatch()
				if !ok {
					break
				}
				node := match.Captures[0].Node
				nameNode := node.ChildByFieldName("name", lang)
				if nameNode == nil {
					continue
				}
				methodName := string(nameNode.Text(src))
				owner := ownerOf(node, lang, src)
				if owner == "" {
					continue
				}
				// Emit the method with a container-qualified ID.
				add(methodName, owner, "method", "", node.StartByte(), node.EndByte(), "")
			}
		}

		// Constants: const_element's name is an unbound named child, so the
		// fact rule cannot see it; recover it with a query.
		if q, qerr := gotreesitter.NewQuery("(const_element (name) @n)", lang); qerr == nil {
			cursor := q.Exec(tree.RootNode(), lang, src)
			for {
				match, ok := cursor.NextMatch()
				if !ok {
					break
				}
				n := match.Captures[0].Node
				// Class constants must be container-qualified just like methods;
				// otherwise two classes defining const A collide on one ID. The
				// initializer text is kept as a signature so a value change alters
				// ExportHash and propagates to importers.
				shape := ""
				if parent := n.Parent(); parent != nil && parent.NamedChildCount() > 1 {
					if value := parent.NamedChild(1); value != nil {
						shape = string(value.Text(src))
					}
				}
				add(string(n.Text(src)), ownerOf(n, lang, src), "constant", "", n.StartByte(), n.EndByte(), shape)
			}
		}
	}

	out := make([]core.Symbol, 0, len(byID))
	for _, s := range byID {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, ranges
}

func qualifiedName(pkg, container, name string) string {
	if container != "" {
		return pkg + "." + container + "." + name
	}
	return pkg + "." + name
}

// ownerOf walks up from a declaration node to the nearest enclosing
// class/interface/trait and returns its name. The direct parent of a
// method_declaration (or const_element) is declaration_list, so the owner is
// one or more levels up. Global declarations have no owner.
func ownerOf(node *gotreesitter.Node, lang *gotreesitter.Language, src []byte) string {
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		switch parent.Type(lang) {
		case "class_declaration", "interface_declaration", "trait_declaration":
			if n := parent.ChildByFieldName("name", lang); n != nil {
				return string(n.Text(src))
			}
		}
	}
	return ""
}
