package core

import "sort"

// Detector is an optional interface a LanguagePlugin can implement to let
// codemap infer the language of a workspace from characteristic files.
type Detector interface {
	LooksLike(root string) bool
}

// DetectLanguage returns the name of a registered plugin whose characteristic
// files are present in root, or "" when none match.
//
// Every registered plugin implementing Detector is considered, so a new
// language is auto-detected simply by implementing the interface. Plugins are
// visited in deterministic name order, except "go" is preferred first: in a
// full-stack repo with both go.mod and JS/TS manifests the Go backend is the
// primary indexing target.
func DetectLanguage(root string) string {
	type candidate struct {
		name     string
		detector Detector
	}
	candidates := make([]candidate, 0)
	for _, p := range All() {
		if d, ok := p.(Detector); ok {
			candidates = append(candidates, candidate{name: p.Name(), detector: d})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		gi, gj := candidates[i].name == "go", candidates[j].name == "go"
		if gi != gj {
			return gi
		}
		return candidates[i].name < candidates[j].name
	})
	for _, c := range candidates {
		if c.detector.LooksLike(root) {
			return c.name
		}
	}
	return ""
}
