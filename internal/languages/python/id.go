package python

import (
	"fmt"
	"strings"
)

const pythonLanguage = "python"

// Symbol IDs are name-based so they survive edits (unlike positional IDs).
//
//	python:<pkg>#<Name>                 top-level symbol
//	python:<pkg>#<Container>.<Member>  member (Container is a dotted path)
//
// The package portion mirrors incremental.pyprojectPackage exactly; both must
// stay in lockstep or incremental reindexing will silently miss packages.
func symbolID(pkg, container, name string) string {
	if container != "" && container != name {
		return fmt.Sprintf("%s:%s#%s.%s", pythonLanguage, pkg, container, name)
	}
	return fmt.Sprintf("%s:%s#%s", pythonLanguage, pkg, name)
}

// packageID derives the logical package ID from a pyproject.toml path relative
// to the workspace root. This is the mirror of incremental.pyprojectPackage.
func packageID(rootRel string) string {
	rel := strings.TrimSuffix(rootRel, "/pyproject.toml")
	rel = strings.TrimPrefix(rel, "./")
	if rel == "" || rel == "." || rel == "pyproject.toml" {
		return "pyproject"
	}
	return "pyproject:" + rel
}

func kindOf(kind, shape string) string {
	switch strings.ToLower(kind) {
	case "type", "interface", "alias":
		return "interface"
	case "method", "function":
		return "function"
	case "field", "property":
		return "field"
	case "variable":
		return "variable"
	case "constant":
		return "constant"
	}
	if strings.EqualFold(shape, "class") {
		return "interface"
	}
	return kind
}

func qualifiedName(pkg, container, name string) string {
	if container != "" {
		return pkg + "." + container + "." + name
	}
	return pkg + "." + name
}
