package php

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// depPackage is a dependency package anchored at composer.json inside vendor.
// Its logical ID is "vendor:<vendor>/<package>".
type depPackage struct {
	ID         string   // vendor:<vendor>/<package>
	Dir        string   // absolute dir (slash form)
	PkgJSON    string   // absolute composer.json path
	Sources    []string // absolute source dirs/files from autoload (no autoload-dev)
	Namespaces []string // namespace prefixes declared in autoload psr-4/psr-0
	Imports    []string // IDs of other dep packages this one imports
}

// composerManifest is the subset of composer.json needed for dependency
// indexing: autoload declarations (autoload-dev is deliberately excluded).
type composerManifest struct {
	Autoload struct {
		PSR4     map[string]any `json:"psr-4"`
		PSR0     map[string]any `json:"psr-0"`
		Classmap []string       `json:"classmap"`
		Files    []string       `json:"files"`
	} `json:"autoload"`
}

// useQueries extracts class imports from PHP source. Verified node names:
// namespace_use_declaration for `use Foo\Bar;`, and require/include family
// as separate node types (require_expression, require_once_expression,
// include_expression, include_once_expression).
var useQueries = []string{
	`(namespace_use_declaration (namespace_use_clause (qualified_name) @q))`,
	`(namespace_use_declaration (namespace_use_clause (name) @n))`,
}

// importedNames returns class names referenced by use statements plus string
// literals from require/include expressions (used as a coarse package hint).
func importedNames(src []byte, tree *gotreesitter.Tree, lang *gotreesitter.Language) []string {
	out := make([]string, 0)
	add := func(qs string) {
		q, err := gotreesitter.NewQuery(qs, lang)
		if err != nil {
			return
		}
		cursor := q.Exec(tree.RootNode(), lang, src)
		for {
			match, ok := cursor.NextMatch()
			if !ok {
				return
			}
			for _, cap := range match.Captures {
				text := strings.TrimSpace(string(cap.Node.Text(src)))
				text = strings.Trim(text, `'`)
				if text != "" {
					out = append(out, text)
				}
			}
		}
	}
	for _, qs := range useQueries {
		add(qs)
	}
	// Cover all require/include variants with a single generic capture: the
	// grammar names them *_expression, so query each explicitly.
	for _, qs := range []string{
		`(require_expression (string (string_content) @s))`,
		`(require_once_expression (string (string_content) @s))`,
		`(include_expression (string (string_content) @s))`,
		`(include_once_expression (string (string_content) @s))`,
	} {
		add(qs)
	}
	return out
}

// discoverDeps finds every composer.json under vendor/ and filters its source
// files using autoload (never autoload-dev).
func discoverDeps(root string) ([]*depPackage, error) {
	out := make([]*depPackage, 0)
	seen := make(map[string]bool)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".codemap", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "composer.json" {
			return nil
		}
		parts := strings.Split(filepath.ToSlash(path), "/")
		vi := -1
		for i, part := range parts {
			if part == "vendor" {
				vi = i
				break // first vendor after root; next two parts are vendor/pkg
			}
		}
		if vi < 0 || vi+3 >= len(parts) {
			return nil
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(abs))
		name := parts[vi+1] + "/" + parts[vi+2]
		if seen[name] {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var manifest composerManifest
		if json.Unmarshal(data, &manifest) != nil {
			return nil
		}
		sources := autoloadSources(dir, &manifest)
		if len(sources) == 0 {
			// Unknown autoload shape: fall back to all .php files in the package.
			sources = []string{dir}
		}
		seen[name] = true
		out = append(out, &depPackage{
			ID:         "vendor:" + name,
			Dir:        dir,
			PkgJSON:    filepath.ToSlash(abs),
			Sources:    sources,
			Namespaces: autoloadNamespaces(&manifest),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// autoloadSources converts composer autoload declarations to source paths.
func autoloadSources(dir string, m *composerManifest) []string {
	out := make([]string, 0)
	add := func(v any) {
		switch x := v.(type) {
		case string:
			out = append(out, filepath.ToSlash(filepath.Join(dir, x)))
		case []any:
			for _, e := range x {
				if s, ok := e.(string); ok {
					out = append(out, filepath.ToSlash(filepath.Join(dir, s)))
				}
			}
		}
	}
	for _, v := range m.Autoload.PSR4 {
		add(v)
	}
	for _, v := range m.Autoload.PSR0 {
		add(v)
	}
	for _, f := range m.Autoload.Classmap {
		out = append(out, filepath.ToSlash(filepath.Join(dir, f)))
	}
	for _, f := range m.Autoload.Files {
		out = append(out, filepath.ToSlash(filepath.Join(dir, f)))
	}
	return out
}

// depSourceFiles returns all indexable PHP files of a dep package, honoring
// autoload source paths (files or directories).
func depSourceFiles(d *depPackage) []string {
	out := make([]string, 0)
	seen := make(map[string]bool)
	for _, src := range d.Sources {
		st, err := os.Stat(src)
		if err != nil {
			continue
		}
		if !st.IsDir() {
			if isCodeFile(src) && !seen[src] {
				seen[src] = true
				out = append(out, src)
			}
			continue
		}
		_ = filepath.WalkDir(src, func(path string, de fs.DirEntry, err error) error {
			if err != nil || de.IsDir() {
				return nil
			}
			if isCodeFile(path) && !seen[path] {
				seen[path] = true
				out = append(out, filepath.ToSlash(path))
			}
			return nil
		})
	}
	sort.Strings(out)
	return out
}

// depByPrefix indexes dep packages by the namespace prefixes declared in
// their composer.json autoload (PSR-4/PSR-0 keys), e.g. "Vendor\\A\\" maps
// to the package that declares it. The package name is also registered as a
// fallback for packages without autoload declarations.
func depByPrefix(deps []*depPackage) map[string]*depPackage {
	out := make(map[string]*depPackage, len(deps))
	for _, d := range deps {
		for _, prefix := range d.Namespaces {
			out[strings.Trim(prefix, `\`)] = d
		}
		out[strings.TrimPrefix(d.ID, "vendor:")] = d
	}
	return out
}

// resolveClass maps a `use Foo\Bar\Baz` name to a dep package by longest
// namespace prefix match.
func resolveClass(name string, byPrefix map[string]*depPackage) string {
	name = strings.Trim(strings.TrimSpace(name), `\`)
	best, bestLen := "", 0
	for prefix := range byPrefix {
		p := strings.Trim(prefix, `\`)
		if strings.HasPrefix(name, p+`\`) || name == p {
			if len(p) > bestLen {
				best, bestLen = p, len(p)
			}
		}
	}
	if best == "" {
		return ""
	}
	return byPrefix[best].ID
}

// selectDeps performs a depth-limited BFS from workspace files through use
// statements, returning selected dep packages and reachable dep IDs.
func selectDeps(root string, files []string, deps []*depPackage, limit int) ([]*depPackage, map[string]bool) {
	byPrefix := depByPrefix(deps)
	byID := make(map[string]*depPackage, len(deps))
	for _, d := range deps {
		byID[d.ID] = d
	}
	reachable := make(map[string]bool)

	type queueItem struct {
		id    string
		depth int
	}
	queue := make([]queueItem, 0)
	seen := make(map[string]bool)
	enqueue := func(id string, depth int) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		queue = append(queue, queueItem{id: id, depth: depth})
	}
	lang := language()
	readImports := func(path string) {
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		tree, err := gotreesitter.NewParser(lang).Parse(data)
		if err != nil || tree == nil {
			return
		}
		defer tree.Release()
		for _, name := range importedNames(data, tree, lang) {
			if id := resolveClass(name, byPrefix); id != "" {
				enqueue(id, 1)
				reachable[id] = true
			}
		}
	}
	for _, f := range files {
		if isInVendor(f) {
			continue
		}
		readImports(f)
	}

	selected := make(map[string]bool)
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		if it.depth > limit {
			continue
		}
		d := byID[it.id]
		if d == nil {
			continue
		}
		selected[it.id] = true
		if it.depth >= limit {
			continue
		}
		for _, f := range depSourceFiles(d) {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			tree, err := gotreesitter.NewParser(lang).Parse(data)
			if err != nil || tree == nil {
				continue
			}
			for _, name := range importedNames(data, tree, lang) {
				if next := resolveClass(name, byPrefix); next != "" {
					enqueue(next, it.depth+1)
					reachable[next] = true
				}
			}
			tree.Release()
		}
	}

	out := make([]*depPackage, 0, len(selected))
	for _, d := range deps {
		if selected[d.ID] {
			out = append(out, d)
		}
	}
	return out, reachable
}

// isInVendor reports whether path is inside a vendor directory.
func isInVendor(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part == "vendor" {
			return true
		}
	}
	return false
}

// wantsIndexDeps / depDepthLimit mirror the Go and TS plugins.
func wantsIndexDeps(req core.IndexRequest) bool {
	if skipDeps(req) {
		return false
	}
	raw, ok := req.Config["index_deps"]
	if !ok || raw == "" {
		return true
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return true
	}
	return v
}

func skipDeps(req core.IndexRequest) bool {
	v, err := strconv.ParseBool(req.Config["skip_deps"])
	return err == nil && v
}

func depDepthLimit(req core.IndexRequest) int {
	raw, ok := req.Config["dep_depth"]
	if !ok || raw == "" {
		return config.DefaultDepDepth
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return config.DefaultDepDepth
	}
	return n
}

// autoloadNamespaces returns the PSR-4/PSR-0 prefix keys used to map class
// names to this package.
func autoloadNamespaces(m *composerManifest) []string {
	out := make([]string, 0, len(m.Autoload.PSR4)+len(m.Autoload.PSR0))
	for k := range m.Autoload.PSR4 {
		out = append(out, k)
	}
	for k := range m.Autoload.PSR0 {
		out = append(out, k)
	}
	return out
}
