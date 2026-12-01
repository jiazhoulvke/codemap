package typescript

import (
	"sort"

	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// extractMethodSets builds method sets for class/interface declarations from
// syntax facts. Only explicitly declared methods are included; structural
// TypeScript assignability is not modeled (see docs/LIMITATIONS.md).
func extractMethodSets(pkg string, facts gotreesitter.FactSet, symbols []core.Symbol) []core.MethodSet {
	types := make(map[string]bool)
	for _, d := range facts.Declarations {
		if d.Kind == "method" || d.Kind == "field" || d.Kind == "property" {
			if d.Container != "" {
				types[d.Container] = true
			}
		}
	}
	// Include containers even when they have no members (empty interfaces).
	for _, d := range facts.Declarations {
		if d.Kind == "type" && d.Container == "" {
			types[d.Name] = true
		}
	}

	methodsByType := make(map[string][]core.Method)
	for _, d := range facts.Declarations {
		if d.Kind != "method" && d.Kind != "field" && d.Kind != "property" {
			continue
		}
		if d.Container == "" {
			continue
		}
		methodsByType[d.Container] = append(methodsByType[d.Container], core.Method{
			Name:        d.Name,
			Fingerprint: "",
		})
	}

	byID := make(map[string]core.MethodSet, len(types))
	for name := range types {
		id := symbolID(pkg, "", name)
		if _, ok := byID[id]; ok {
			continue
		}
		byID[id] = core.MethodSet{
			TypeSymbolID: id,
			IsInterface:  true,
			Methods:      methodsByType[name],
		}
	}
	out := make([]core.MethodSet, 0, len(byID))
	for _, ms := range byID {
		out = append(out, ms)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TypeSymbolID < out[j].TypeSymbolID })
	return out
}
