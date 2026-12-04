package python

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// maxPythonDepDepth bounds dependency traversal for Python. A venv can have
// thousands of transitively reachable packages; depth 2 keeps indexing sane.
const maxPythonDepDepth = 2

// depPackage is a dependency package anchored at a dist-info/egg-info
// directory or a top-level .py module in site-packages.
type depPackage struct {
	ID      string   // dep:<normalized-name>
	Name    string   // normalized name
	Dir     string   // absolute directory (slash form)
	Modules []string // candidate top-level module names
}

var nameNorm = regexp.MustCompile(`[-_.]+`)

func normalizeName(s string) string {
	return nameNorm.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
}

// readMetadataName reads the Name field from a METADATA/PKG-INFO file.
func readMetadataName(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "Name:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "Name:"))
		}
	}
	return ""
}

// discoverDeps finds dependency anchors under venv/site-packages trees.
func discoverDeps(root string) ([]*depPackage, error) {
	out := make([]*depPackage, 0)
	seen := make(map[string]bool)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".codemap", "__pycache__", "node_modules", "vendor", "build", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		var metadataPath string
		switch {
		case name == "METADATA" && strings.HasSuffix(filepath.ToSlash(path), ".dist-info/METADATA"):
			metadataPath = path
		case name == "PKG-INFO" && strings.HasSuffix(filepath.ToSlash(path), ".egg-info/PKG-INFO"):
			metadataPath = path
		}
		if metadataPath != "" {
			raw := readMetadataName(metadataPath)
			if raw == "" {
				return nil
			}
			n := normalizeName(raw)
			if seen[n] {
				return nil
			}
			// METADATA lives at site-packages/<dist>.dist-info/METADATA. Its
			// parent's parent is site-packages; the importable package lives
			// in a sibling directory whose name may differ from the dist name
			// (PyYAML -> yaml). Prefer a sibling dir matching a normalized
			// name, else fall back to the normalized dist name itself.
			siteDir := filepath.ToSlash(filepath.Dir(filepath.Dir(metadataPath)))
			dir := findPackageDir(siteDir, n, raw)
			seen[n] = true
			out = append(out, &depPackage{ID: "dep:" + n, Name: n, Dir: dir, Modules: topLevelModules(dir)})
			return nil
		}
		// Top-level single-file module directly under a site-packages root
		// with no dist-info (e.g. site-packages/yaml.py).
		if isInSitePackages(path) && strings.HasSuffix(name, ".py") && !strings.HasSuffix(name, ".pyi") {
			parent := filepath.ToSlash(filepath.Dir(path))
			base := filepath.Base(parent)
			if (base == "site-packages" || base == "dist-packages") && name != "__init__.py" {
				mod := strings.TrimSuffix(name, ".py")
				n := normalizeName(mod)
				if !seen[n] {
					seen[n] = true
					out = append(out, &depPackage{ID: "dep:" + n, Name: n, Dir: parent, Modules: []string{mod}})
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// findPackageDir locates the importable package directory next to a
// dist-info directory. Uses the first sibling directory whose normalized name
// matches the distribution name or the raw name; falls back to siteDir/<name>.
func findPackageDir(siteDir, name, raw string) string {
	entries, err := os.ReadDir(siteDir)
	if err == nil {
		want := map[string]bool{name: true, normalizeName(raw): true}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			if want[normalizeName(e.Name())] {
				return filepath.ToSlash(filepath.Join(siteDir, e.Name()))
			}
		}
	}
	return filepath.ToSlash(filepath.Join(siteDir, name))
}

// topLevelModules returns candidate module names from a package directory:
// its basename plus top-level .py/.pyi files (excluding __init__).
func topLevelModules(dir string) []string {
	out := make([]string, 0)
	base := filepath.Base(dir)
	if base != "" && base != "." {
		out = append(out, normalizeName(base))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !isCodeFile(filepath.Join(dir, e.Name())) {
			continue
		}
		name := e.Name()
		if name == "__init__.py" || strings.HasSuffix(name, ".pyi") {
			continue
		}
		out = append(out, normalizeName(strings.TrimSuffix(name, ".py")))
	}
	return out
}

// depByName indexes dep packages by module name.
func depByName(deps []*depPackage) map[string]*depPackage {
	out := make(map[string]*depPackage, len(deps))
	for _, d := range deps {
		for _, m := range d.Modules {
			out[m] = d
		}
		out[d.Name] = d
	}
	return out
}

// resolveModule maps an ImportRef to a dep package ID. Relative imports and
// unmatched modules return "" (they are workspace-local or not indexed).
func resolveModule(ref gotreesitter.ImportRef, byModule map[string]*depPackage) string {
	if ref.Relative > 0 {
		return ""
	}
	spec := ref.From
	if spec == "" {
		spec = ref.Path
	}
	if spec == "" {
		return ""
	}
	first := strings.Split(spec, ".")[0]
	if d, ok := byModule[normalizeName(first)]; ok {
		return d.ID
	}
	return ""
}

// selectDeps performs a depth-limited BFS from workspace files through imports.
func selectDeps(root string, files []string, deps []*depPackage, limit int) ([]*depPackage, map[string]bool) {
	byModule := depByName(deps)
	byID := make(map[string]*depPackage, len(deps))
	for _, d := range deps {
		byID[d.ID] = d
	}
	if limit > maxPythonDepDepth {
		limit = maxPythonDepDepth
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
	readImports := func(path string, depth int) {
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		tree, err := gotreesitter.NewParser(lang).Parse(data)
		if err != nil || tree == nil {
			return
		}
		defer tree.Release()
		for _, ref := range gotreesitter.ExtractImports(tree) {
			id := resolveModule(ref, byModule)
			if id != "" {
				enqueue(id, depth)
				reachable[id] = true
			}
		}
	}
	for _, f := range files {
		if isInSitePackages(f) {
			continue
		}
		readImports(f, 1)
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
			readImports(f, it.depth+1)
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

// depSourceFiles returns .py/.pyi files directly inside a dep package dir.
func depSourceFiles(d *depPackage) []string {
	out := make([]string, 0)
	entries, err := os.ReadDir(d.Dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !isCodeFile(filepath.Join(d.Dir, e.Name())) {
			continue
		}
		out = append(out, filepath.ToSlash(filepath.Join(d.Dir, e.Name())))
	}
	return out
}

// wantsIndexDeps / depDepthLimit / skipDeps mirror the Go/TS/PHP plugins.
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
