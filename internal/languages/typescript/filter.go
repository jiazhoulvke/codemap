package typescript

import (
	"path/filepath"
	"strings"
)

// codeExtensions are the source extensions this plugin indexes.
var codeExtensions = []string{".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs", ".vue"}

// isCodeFile reports whether a path is a source file (not a declaration
// file or a generated/test artifact) that should be indexed.
func isCodeFile(path string) bool {
	base := filepath.Base(path)
	ext := strings.ToLower(filepath.Ext(base))
	found := false
	for _, e := range codeExtensions {
		if ext == e {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	// Declaration files carry types only; they are dependency artifacts and
	// are not indexed by default (mirrors the Go plugin's Tests:false rule).
	if strings.HasSuffix(base, ".d.ts") || strings.HasSuffix(base, ".d.mts") || strings.HasSuffix(base, ".d.cts") {
		return false
	}
	// Test specs are excluded, consistent with Go's _test.go exclusion.
	if strings.HasSuffix(base, ".test.ts") || strings.HasSuffix(base, ".test.tsx") ||
		strings.HasSuffix(base, ".spec.ts") || strings.HasSuffix(base, ".spec.tsx") ||
		strings.HasSuffix(base, ".test.js") || strings.HasSuffix(base, ".spec.js") ||
		strings.HasSuffix(base, ".test.vue") || strings.HasSuffix(base, ".spec.vue") {
		return false
	}
	// Generated/build output and dependency trees.
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		switch part {
		case "node_modules", "dist", "build", ".next", "out", "coverage", ".git", ".codemap":
			return false
		}
	}
	return true
}

// isVueFile reports whether path is a .vue single-file component.
func isVueFile(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".vue")
}

// languageFor picks the gotreesitter grammar for a source file.
func languageFor(path string) grammarKind {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".vue" {
		return grammarVue
	}
	if ext == ".tsx" {
		return grammarTSX
	}
	if ext == ".js" || ext == ".jsx" || ext == ".mjs" || ext == ".cjs" {
		return grammarJS
	}
	return grammarTS
}
