package typescript

import (
	"encoding/json"
	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/core"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	gotreesitter "github.com/odvcencio/gotreesitter"
)

// depPackage is a dependency package anchored at a package.json inside
// node_modules. Its logical ID is "dep:<name>" (e.g. dep:react,
// dep:@types/node), independent of the workspace tsconfig packages.
type depPackage struct {
	ID      string   // dep:<name>
	Name    string   // npm package name
	Dir     string   // absolute directory (slash form)
	PkgJSON string   // absolute package.json path (slash form)
	Imports []string // IDs of other dep packages this package imports
}

// importQueries extracts module specifiers from TS/JS source. The source
// field node type is `string` (verified by probing); require() uses a
// call_expression with a string argument.
var importQueries = []string{
	`(import_statement source: (string) @src)`,
	`(export_statement source: (string) @src)`,
}

const requireQuery = `(call_expression function: (identifier) @fn arguments: (arguments (string) @src))`

// moduleSpecifiers returns the raw module strings imported by a parsed tree.
func moduleSpecifiers(src []byte, tree *gotreesitter.Tree, lang *gotreesitter.Language) []string {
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
			isRequire := qs == requireQuery
			if isRequire {
				fnOK := false
				for _, cap := range match.Captures {
					if cap.Name == "fn" && string(cap.Node.Text(src)) == "require" {
						fnOK = true
					}
				}
				if !fnOK {
					continue
				}
			}
			for _, cap := range match.Captures {
				if cap.Name != "src" {
					continue
				}
				text := string(cap.Node.Text(src))
				if len(text) >= 2 {
					// JS/TS accepts both quote styles; strconv.Unquote only
					// handles Go-style double quotes and rune literals.
					if (text[0] == '"' && text[len(text)-1] == '"') || (text[0] == '\'' && text[len(text)-1] == '\'') {
						out = append(out, text[1:len(text)-1])
					}
				}
			}
		}
	}
	for _, qs := range importQueries {
		add(qs)
	}
	add(requireQuery)
	return out
}

// discoverDeps finds every package.json under any node_modules directory in
// root. The result is sorted by directory for deterministic output.
func discoverDeps(root string) ([]*depPackage, error) {
	out := make([]*depPackage, 0)
	seen := make(map[string]bool)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".codemap", "dist", "build", "out", "coverage":
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "package.json" {
			return nil
		}
		// Only files inside a node_modules directory count as dependency anchors.
		rel := filepath.ToSlash(path)
		parts := strings.Split(rel, "/")
		nmIndex := -1
		for i, part := range parts {
			if part == "node_modules" {
				nmIndex = i
			}
		}
		if nmIndex < 0 || nmIndex+1 >= len(parts) {
			return nil
		}
		name := strings.Join(parts[nmIndex+1:len(parts)-1], "/")
		if name == "" || seen[name] {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var obj struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(data, &obj) != nil {
			return nil
		}
		if obj.Name != "" {
			name = obj.Name
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil
		}
		seen[name] = true
		out = append(out, &depPackage{
			ID:      "dep:" + name,
			Name:    name,
			Dir:     filepath.ToSlash(filepath.Dir(abs)),
			PkgJSON: filepath.ToSlash(abs),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// depByName indexes dep packages by their npm package name.
func depByName(deps []*depPackage) map[string]*depPackage {
	out := make(map[string]*depPackage, len(deps))
	for _, d := range deps {
		out[d.Name] = d
	}
	return out
}

// resolveModule maps a module specifier to a dep package ID. Relative paths
// and absolute paths are ignored (they are workspace files, not deps).
// Bare specifiers map to the package name, stripping any subpath.
func resolveModule(spec string, byName map[string]*depPackage) string {
	if spec == "" || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") {
		return ""
	}
	name := spec
	if strings.HasPrefix(name, "@") {
		// @scope/pkg/sub -> @scope/pkg
		parts := strings.Split(name, "/")
		if len(parts) >= 2 {
			name = parts[0] + "/" + parts[1]
		}
	} else if idx := strings.Index(name, "/"); idx >= 0 {
		name = name[:idx]
	}
	if d, ok := byName[name]; ok {
		return d.ID
	}
	return ""
}

// selectDeps performs the BFS from workspace source files through their
// imports, returning the dep packages within depth <= limit and the set of
// dep IDs reachable (for Summary.Imports).
//
// Workspace packages are depth 0. A direct import of a dep is depth 1, an
// import from that dep to another is depth 2, and so on. Packages deeper than
// limit are neither indexed nor traversed.
func selectDeps(root string, files []string, deps []*depPackage, limit int) ([]*depPackage, map[string]bool) {
	byName := depByName(deps)
	byID := make(map[string]*depPackage, len(deps))
	for _, d := range deps {
		byID[d.ID] = d
	}
	reachable := make(map[string]bool)

	// Collect imports from workspace source files (all files given).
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
	lang := languageOf(grammarTS)
	for _, file := range files {
		// Only workspace files seed the BFS; node_modules files are traversed
		// later through selected dep packages, at increasing depth.
		if isInNodeModules(file) {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		tree, err := gotreesitter.NewParser(lang).Parse(data)
		if err != nil || tree == nil {
			continue
		}
		for _, spec := range moduleSpecifiers(data, tree, lang) {
			id := resolveModule(spec, byName)
			if id != "" {
				enqueue(id, 1)
				reachable[id] = true
			}
		}
		tree.Release()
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
		// Walk the dep package's own source files to discover transitive imports.
		for _, f := range depSourceFiles(d.Dir) {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			tree, err := gotreesitter.NewParser(lang).Parse(data)
			if err != nil || tree == nil {
				continue
			}
			for _, spec := range moduleSpecifiers(data, tree, lang) {
				next := resolveModule(spec, byName)
				if next != "" {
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

// depSourceFiles returns source files directly under a dep package directory,
// restricted to the package root (not nested node_modules).
func depSourceFiles(dir string) []string {
	out := make([]string, 0)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".json":
		default:
			continue
		}
		// .d.ts files are important for resolving types in dependencies.
		out = append(out, filepath.ToSlash(filepath.Join(dir, name)))
	}
	return out
}

// wantsIndexDeps reports whether dependency packages should be indexed. The
// CLI passes index_deps/dep_depth/skip_deps in every IndexRequest.Config.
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

// depDepthLimit returns the maximum import-graph distance to index. Missing
// or invalid values use the CLI default (10).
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

// relativeTo returns path relative to root in forward-slash form.
func relativeTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}
