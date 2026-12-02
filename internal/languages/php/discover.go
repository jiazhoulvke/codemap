package php

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// composerProject is a logical package anchored at a composer.json.
type composerProject struct {
	Path string // absolute path of composer.json
	Dir  string // absolute directory
}

// readComposer decodes a composer.json. Unknown fields are ignored.
func readComposer(path string) (*composerProject, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return &composerProject{Path: filepath.ToSlash(abs), Dir: filepath.ToSlash(filepath.Dir(abs))}, nil
}

// stripJSONComments removes // and /* */ comments outside string literals and
// trailing commas, tolerating the comment style some composer files inherit
// from JS tooling. String literals (including paths like "@/*") are preserved.
func stripJSONComments(s string) string {
	var b strings.Builder
	inString, escaped := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inString {
			b.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			b.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(s) {
			if s[i+1] == '/' {
				for i < len(s) && s[i] != '\n' {
					i++
				}
				continue
			}
			if s[i+1] == '*' {
				i += 2
				for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
					i++
				}
				i++
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// validComposer reports whether path contains a decodable JSON object.
// A malformed composer.json is skipped with a warning so the user knows why
// the project fell back to no packages.
func validComposer(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	clean := stripJSONComments(string(data))
	var obj map[string]any
	if err := json.Unmarshal([]byte(clean), &obj); err != nil {
		warnf("php: skipping %s: %v", filepath.ToSlash(path), err)
		return false
	}
	return true
}

// discoverProjects finds all composer.json files under root.
func discoverProjects(root string) ([]*composerProject, error) {
	out := make([]*composerProject, 0)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "vendor", "node_modules", ".git", ".codemap", "dist", "build":
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "composer.json" {
			if !validComposer(path) {
				return nil
			}
			cfg, err := readComposer(path)
			if err == nil {
				out = append(out, cfg)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// relativeTo returns path relative to root in forward-slash form.
func relativeTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// configForFile returns the nearest composer.json owning file, or nil.
func configForFile(file string, configs []*composerProject) *composerProject {
	var best *composerProject
	for _, cfg := range configs {
		dir := cfg.Dir
		if strings.HasPrefix(file, dir+"/") && (best == nil || len(dir) > len(best.Dir)) {
			best = cfg
		}
	}
	return best
}
