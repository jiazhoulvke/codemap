package php

import (
	"path/filepath"
	"strings"
)

// codeExtensions are the source extensions this plugin indexes.
var codeExtensions = []string{".php", ".phtml"}

// isCodeFile reports whether path is an indexable PHP source file.
// PHPUnit test files are deliberately included (P0 decision). vendor files
// are allowed here and selected by the depth-limited dependency BFS.
func isCodeFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".php", ".phtml":
	default:
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		switch part {
		case "dist", "build", "out", ".git", ".codemap":
			return false
		}
	}
	return true
}
