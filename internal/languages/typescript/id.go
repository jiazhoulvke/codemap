package typescript

import (
	"fmt"
	"path/filepath"
	"strings"
)

const tsLanguage = "ts"

// Symbol IDs are name-based so they survive edits (unlike positional IDs).
//
//	ts:<pkg>#<Name>                 top-level symbol
//	ts:<pkg>#<Container>.<Member>  member of a class/interface/enum
//
// The package portion is the tsconfig-relative path with forward slashes.
func symbolID(pkg, container, name string) string {
	if container != "" && container != name {
		return fmt.Sprintf("%s:%s#%s.%s", tsLanguage, pkg, container, name)
	}
	return fmt.Sprintf("%s:%s#%s", tsLanguage, pkg, name)
}

// kindOf maps gotreesitter declaration kinds to core.Symbol.Kind values.
func kindOf(kind, shape string) string {
	switch strings.ToLower(kind) {
	case "type", "interface", "alias", "enum":
		return "interface" // refined by shape below
	case "method", "function":
		return "function"
	case "field", "property":
		return "field"
	case "constant":
		return "constant"
	case "variable":
		return "variable"
	case "parameter":
		return "variable"
	}
	if shape == "class" || shape == "interface" || shape == "enum" || shape == "alias" {
		return "interface"
	}
	return kind
}

// coreKind returns the final core kind, resolving type-like declarations via
// their shape (gotreesitter reports class/interface as kind=type).
func coreKind(kind, shape string) string {
	k := strings.ToLower(kind)
	if k == "type" || k == "interface" || k == "alias" || k == "enum" {
		switch strings.ToLower(shape) {
		case "class":
			return "type"
		case "interface":
			return "interface"
		case "enum":
			return "constant"
		case "alias":
			return "type"
		}
		return "type"
	}
	return kindOf(kind, shape)
}

// packageID derives a stable package path from a tsconfig path relative to root.
// The root config maps to the module name; others use their directory path.
func packageID(rootRel string) string {
	if rootRel == "" || rootRel == "." {
		return "tsconfig"
	}
	rel := filepath.ToSlash(rootRel)
	rel = strings.TrimSuffix(rel, "/tsconfig.json")
	rel = strings.TrimSuffix(rel, "tsconfig.json") // root config
	rel = strings.TrimPrefix(rel, "./")
	if rel == "" || rel == "." {
		return "tsconfig"
	}
	return "tsconfig:" + rel
}

// exportedByTS reports whether a declaration is exported. gotreesitter does
// not expose an export flag on DeclarationFact; the caller inspects the source
// token preceding the declaration or defaults to top-level = exported.
func exportedByTS(container string) bool { return container == "" }

// positionFromBytes converts a byte offset to (line, col, endLine) using
// precomputed line starts. Lines and columns are 1-based to match core.Symbol.
func positionFromBytes(starts []int, off uint32) (int, int) {
	lo, hi := 0, len(starts)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if starts[mid] <= int(off) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo + 1, int(off) - starts[lo] + 1
}

func lineStarts(src []byte) []int {
	starts := []int{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}
