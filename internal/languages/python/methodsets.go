package python

import (
	"sort"

	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// extractMethodSets builds method sets for classes from explicit declarations
// only. Inheritance is not modeled (same as TS/PHP), IsInterface is true.
func extractMethodSets(pkg string, facts gotreesitter.FactSet, symbols []core.Symbol) []core.MethodSet {
	types := make(map[string]bool)
	for _, d := range facts.Declarations {
		if d.Kind == "type" && d.Container == "" {
			types[d.Name] = true
		}
	}
	byID := make(map[string]core.MethodSet, len(types))
	for name := range types {
		id := symbolID(pkg, "", name)
		byID[id] = core.MethodSet{TypeSymbolID: id, IsInterface: true}
	}
	for _, s := range symbols {
		if s.Kind != "function" || s.ParentID == "" {
			continue
		}
		ms, ok := byID[s.ParentID]
		if !ok {
			continue
		}
		ms.Methods = append(ms.Methods, core.Method{Name: s.Name})
		byID[s.ParentID] = ms
	}

	out := make([]core.MethodSet, 0, len(byID))
	for _, ms := range byID {
		sort.Slice(ms.Methods, func(i, j int) bool { return ms.Methods[i].Name < ms.Methods[j].Name })
		out = append(out, ms)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TypeSymbolID < out[j].TypeSymbolID })
	return out
}
