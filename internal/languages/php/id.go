package php

import (
	"fmt"
	"strings"
)

const phpLanguage = "php"

// Symbol IDs are name-based so they survive edits (unlike positional IDs).
//
//	php:<pkg>#<Name>                 top-level symbol
//	php:<pkg>#<Container>.<Member>  member of a class/interface/trait
//
// The package portion mirrors incremental.composerPackage exactly; both must
// stay in lockstep or incremental reindexing will silently miss packages.
func symbolID(pkg, container, name string) string {
	if container != "" && container != name {
		return fmt.Sprintf("%s:%s#%s.%s", phpLanguage, pkg, container, name)
	}
	return fmt.Sprintf("%s:%s#%s", phpLanguage, pkg, name)
}

// packageID derives the logical package ID from a composer.json path relative
// to the workspace root. This is the mirror of incremental.composerPackage.
// Root composer.json -> "composer"; nested -> "composer:<rel-dir>".
func packageID(rootRel string) string {
	rel := strings.TrimSuffix(rootRel, "/composer.json")
	rel = strings.TrimPrefix(rel, "./")
	if rel == "" || rel == "." || rel == "composer.json" {
		return "composer"
	}
	return "composer:" + rel
}

// kindOf maps declaration facts to core.Symbol.Kind values.
func kindOf(kind, shape string) string {
	switch strings.ToLower(kind) {
	case "type", "interface", "alias", "enum":
		return "interface"
	case "method", "function":
		return "function"
	case "field", "property":
		return "field"
	case "constant":
		return "constant"
	case "variable":
		return "variable"
	}
	if shape == "class" {
		return "interface"
	}
	return "type"
}
