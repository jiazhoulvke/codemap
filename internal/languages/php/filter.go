package php

import (
	"path/filepath"
	"strings"
)

// codeExtensions are the source extensions this plugin indexes.
var codeExtensions = []string{".php", ".phtml"}

// isCodeFile reports whether path is an indexable PHP source file.
// PHPUnit test files are deliberately included (P0 decision, see
// docs/PHP_PLAN.md §2.3.4); vendor/ and build output are excluded.
func isCodeFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".php", ".phtml":
	default:
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		switch part {
		case "vendor", "node_modules", "dist", "build", "out", ".git", ".codemap":
			return false
		}
	}
	return true
}
