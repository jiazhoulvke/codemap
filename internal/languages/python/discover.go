package python

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// pyproject is a logical package anchored at a pyproject.toml (or a legacy
// setup.py/setup.cfg fallback).
type pyproject struct {
	Path string // absolute anchor path (slash form)
	Dir  string // absolute directory (slash form)
}

func readPyproject(path string) (*pyproject, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return &pyproject{Path: filepath.ToSlash(abs), Dir: filepath.ToSlash(filepath.Dir(abs))}, nil
}

// discoverProjects finds pyproject.toml files (or legacy setup.py/setup.cfg)
// under root, skipping dependency trees.
func discoverProjects(root string) ([]*pyproject, error) {
	out := make([]*pyproject, 0)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".codemap", "venv", ".venv", "env", "site-packages", "dist-packages", "node_modules", "vendor", "__pycache__":
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if name != "pyproject.toml" && name != "setup.py" && name != "setup.cfg" {
			return nil
		}
		if name == "pyproject.toml" {
			// Validate it is decodable TOML-ish JSON is overkill; just require
			// the file to be non-empty and contain a [project] or [tool] table.
			data, err := os.ReadFile(path)
			if err != nil || len(data) == 0 || (!strings.Contains(string(data), "[project]") && !strings.Contains(string(data), "[tool")) {
				warnf("skipping %s: not a recognized pyproject", filepath.ToSlash(path))
				return nil
			}
		}
		cfg, err := readPyproject(path)
		if err == nil {
			out = append(out, cfg)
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

// configForFile returns the nearest project anchor owning file, or nil.
func configForFile(file string, configs []*pyproject) *pyproject {
	var best *pyproject
	for _, cfg := range configs {
		if strings.HasPrefix(file, cfg.Dir+"/") && (best == nil || len(cfg.Dir) > len(best.Dir)) {
			best = cfg
		}
	}
	return best
}
