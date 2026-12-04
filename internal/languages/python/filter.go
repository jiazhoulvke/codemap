package python

import (
	"path/filepath"
	"strings"
)

// codeExtensions are the source extensions this plugin indexes. .pyi files
// are Python type stubs (analogous to .d.ts); they are only indexed when no
// same-stem .py implementation exists (see dedupStubFiles).
var codeExtensions = []string{".py", ".pyi"}

// isCodeFile reports whether path is an indexable Python source file.
func isCodeFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".py", ".pyi":
	default:
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		switch part {
		case "__pycache__", ".git", ".codemap", "dist", "build", "out", ".mypy_cache", ".pytest_cache":
			return false
		}
	}
	return true
}

// isInSitePackages reports whether path is inside a venv/site-packages tree.
func isInSitePackages(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		switch part {
		case "site-packages", "dist-packages", "venv", ".venv", "env":
			return true
		}
	}
	return false
}

// dedupStubFiles removes .pyi files whose same-stem .py implementation exists
// in the same directory. Keeping both would create duplicate symbol IDs
// (python:pkg#foo) and WritePackages would make the result nondeterministic.
// A .pyi without a sibling .py is kept (stub-only package).
func dedupStubFiles(files []string) []string {
	pyImpl := make(map[string]bool, len(files))
	for _, f := range files {
		if strings.HasSuffix(f, ".py") && !strings.HasSuffix(f, ".pyi") {
			pyImpl[strings.TrimSuffix(f, ".py")] = true
		}
	}
	out := make([]string, 0, len(files))
	for _, f := range files {
		if strings.HasSuffix(f, ".pyi") && pyImpl[strings.TrimSuffix(f, ".pyi")] {
			continue
		}
		out = append(out, f)
	}
	return out
}

// filePathExt returns the lowercased extension, used by languageFor.
func filePathExt(path string) string { return strings.ToLower(filepath.Ext(path)) }
