package core

// Detector is an optional interface a LanguagePlugin can implement to let
// codemap infer the language of a workspace from characteristic files.
type Detector interface {
	LooksLike(root string) bool
}

// detectionOrder prefers Go when both go.mod and JS/TS manifests are present
// (common in full-stack repos where the Go backend is the primary target).
// Add new languages here when they implement Detector.
var detectionOrder = []string{"go", "typescript"}

// DetectLanguage returns the name of the registered plugin whose
// characteristic files are present in root, or "" when none match.
func DetectLanguage(root string) string {
	for _, name := range detectionOrder {
		p, ok := Get(name)
		if !ok {
			continue
		}
		d, ok := p.(Detector)
		if !ok {
			continue
		}
		if d.LooksLike(root) {
			return name
		}
	}
	return ""
}
