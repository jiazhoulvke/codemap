package typescript

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// tsconfig is a deliberately small view of tsconfig.json. Unknown fields are
// ignored; comments and trailing commas are stripped before decoding.
type tsconfig struct {
	Path            string
	Dir             string
	Include         []string
	Exclude         []string
	Files           []string
	References      []struct{ Path string }
	CompilerOptions struct {
		Paths   map[string][]string
		BaseUrl string
	}
}

var trailingComma = regexp.MustCompile(`,\s*([}\]])`)

// stripJSONComments removes // and /* */ comments outside string literals.
// tsconfig commonly contains comments, but path values like "@/*" must be
// preserved literally.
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
		if c == '/' && i+1 < len(s) && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			if i < len(s) {
				b.WriteByte('\n')
			}
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			i += 2
			for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func readTSConfig(path string) (*tsconfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := trailingComma.ReplaceAllString(stripJSONComments(string(data)), "$1")
	var cfg tsconfig
	if err := json.Unmarshal([]byte(s), &cfg); err != nil {
		return nil, err
	}
	cfg.Path = filepath.ToSlash(path)
	cfg.Dir = filepath.Dir(path)
	return &cfg, nil
}

// discoverProjects returns all tsconfig.json files under root, sorted by path.
func discoverProjects(root string) ([]*tsconfig, error) {
	var out []*tsconfig
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if base == "node_modules" || base == "dist" || base == "build" ||
				base == ".next" || base == "out" || base == "coverage" ||
				base == ".git" || base == ".codemap" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "tsconfig.json" || strings.HasSuffix(d.Name(), ".tsconfig.json") {
			cfg, err := readTSConfig(path)
			if err != nil {
				// A malformed config would otherwise silently turn the whole
				// project into the syntax-only fallback. Surface the reason.
				warnf("typescript: skipping %s: %v", filepath.ToSlash(path), err)
				return nil
			}
			out = append(out, cfg)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}

// configForFile returns the nearest tsconfig for a source file.
func configForFile(file string, configs []*tsconfig) *tsconfig {
	var best *tsconfig
	bestLen := -1
	for _, cfg := range configs {
		dir := filepath.ToSlash(cfg.Dir)
		if !strings.HasPrefix(file, dir+"/") && file != dir {
			continue
		}
		if len(dir) > bestLen {
			bestLen, best = len(dir), cfg
		}
	}
	return best
}
