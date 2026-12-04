package incremental

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

// RecordManifests stores the hashes of go.mod/go.work in metadata so the
// detector can notice module changes that trigger a full rebuild.
func RecordManifests(db *sql.DB, root string) error {
	for _, name := range []string{"go.mod", "go.work", "composer.json", "composer.lock", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "pyproject.toml", "setup.py", "setup.cfg", "requirements.txt"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue
		}
		h := sha256.Sum256(data)
		value := hex.EncodeToString(h[:])
		_, err = db.Exec(
			`INSERT INTO metadata(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
			"manifest_"+name, value,
		)
		if err != nil {
			return err
		}
	}
	// Local replace targets are indexed as dependencies but live outside the
	// workspace; record their source hash and fingerprint so edits trigger a
	// full rebuild. The fingerprint lets later scans skip re-reading files.
	getMeta := func(key string) (string, error) {
		var v string
		if err := db.QueryRow(`SELECT value FROM metadata WHERE key=?`, key).Scan(&v); err != nil {
			if err == sql.ErrNoRows {
				return "", nil
			}
			return "", err
		}
		return v, nil
	}
	localHash, localFP, err := localReplaceHashCached(root, getMeta)
	if err != nil {
		return err
	}
	if localHash != "" {
		for key, value := range map[string]string{
			"manifest_local_replaces":    localHash,
			"manifest_local_replaces_fp": localFP,
		} {
			if _, err := db.Exec(
				`INSERT INTO metadata(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
				key, value,
			); err != nil {
				return err
			}
		}
	}
	return nil
}

// inferPackage derives an import path from go.mod and the file's directory.
// It is used when packages.Load cannot resolve a brand-new file (e.g. when
// the file does not yet compile).
func inferPackage(root, rel string) string {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "module ") {
			continue
		}
		module := strings.TrimSpace(strings.TrimPrefix(line, "module "))
		dirPart := filepath.ToSlash(filepath.Dir(rel))
		if dirPart == "." || dirPart == "/" {
			return module
		}
		return module + "/" + dirPart
	}
	return ""
}

// AffectedPackages maps changed files to the packages that must be reindexed.
// packages.Load works at package granularity, so a single changed file marks
// its whole package dirty.
func AffectedPackages(root string, db *sql.DB, changes []Change) ([]string, error) {
	set := make(map[string]bool)
	for _, c := range changes {
		var pkg string
		err := db.QueryRow(`SELECT pkg_path FROM files WHERE path=?`, c.Path).Scan(&pkg)
		if err == nil && pkg != "" {
			set[pkg] = true
			continue
		}
		if c.Kind == "deleted" {
			continue
		}
		if isJSOrTS(c.Path) {
			if pkg := tsconfigPackage(root, c.Path); pkg != "" {
				set[pkg] = true
			}
			continue
		}
		if isPHP(c.Path) {
			if pkg := composerPackage(root, c.Path); pkg != "" {
				set[pkg] = true
			}
			continue
		}
		if isPython(c.Path) {
			if pkg := pyprojectPackage(root, c.Path); pkg != "" {
				set[pkg] = true
			}
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(c.Path))
		cfg := &packages.Config{Mode: packages.NeedName, Dir: root}
		pkgs, err := packages.Load(cfg, "file="+abs)
		if err == nil && len(pkgs) > 0 && pkgs[0].PkgPath != "" {
			set[pkgs[0].PkgPath] = true
		} else if inferred := inferPackage(root, c.Path); inferred != "" {
			set[inferred] = true
		}
	}
	out := make([]string, 0, len(set))
	for pkg := range set {
		out = append(out, pkg)
	}
	sort.Strings(out)
	return out, nil
}

// FindImporters returns packages that directly import the target package,
// using the deps JSON stored in the packages table and an in-memory scan.
func FindImporters(db *sql.DB, target string) ([]string, error) {
	rows, err := db.Query(`SELECT pkg_path,deps FROM packages`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var pkg, raw string
		if err := rows.Scan(&pkg, &raw); err != nil {
			return nil, err
		}
		var deps []string
		if err := json.Unmarshal([]byte(raw), &deps); err != nil {
			continue
		}
		for _, dep := range deps {
			if dep == target {
				out = append(out, pkg)
				break
			}
		}
	}
	sort.Strings(out)
	return out, rows.Err()
}

// ConfigChanged compares the current build configuration with the metadata
// stored at index time. Any mismatch invalidates the whole cache.
func ConfigChanged(db *sql.DB, current map[string]string) (bool, error) {
	for key, value := range current {
		var stored string
		err := db.QueryRow(`SELECT value FROM metadata WHERE key=?`, key).Scan(&stored)
		if err == sql.ErrNoRows || stored != value {
			return true, nil
		}
		if err != nil {
			return false, err
		}
	}
	return false, nil
}

// IsManifestChange reports whether a build manifest changed.
func IsManifestChange(changes []Change) bool {
	for _, c := range changes {
		switch c.Path {
		case "go.mod", "go.work", "composer.json", "composer.lock", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "pyproject.toml", "setup.py", "setup.cfg", "requirements.txt":
			return true
		}
	}
	return false
}

// isJSOrTS reports whether a relative path is a JS/TS source file.
func isJSOrTS(rel string) bool {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs", ".vue":
		return true
	}
	return false
}

// tsconfigPackage maps a source file to its logical TS package, matching
// internal/languages/typescript.packageID. Files without a tsconfig map to
// the "syntactic" fallback package.
func tsconfigPackage(root, rel string) string {
	// node_modules files belong to dep:<name>, mirroring typescript.deps.go.
	if idx := strings.LastIndex(filepath.ToSlash(rel), "node_modules/"); idx >= 0 {
		tail := filepath.ToSlash(rel)[idx+len("node_modules/"):]
		parts := strings.Split(tail, "/")
		name := parts[0]
		if strings.HasPrefix(name, "@") && len(parts) >= 2 {
			name += "/" + parts[1]
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash("node_modules/"+name+"/package.json")))
		if err == nil {
			var obj struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(data, &obj) == nil && obj.Name != "" {
				name = obj.Name
			}
		}
		return "dep:" + name
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	dir := filepath.Dir(abs)
	for {
		candidate := filepath.Join(dir, "tsconfig.json")
		if _, err := os.Stat(candidate); err == nil {
			configRel, err := filepath.Rel(root, candidate)
			if err != nil {
				return "syntactic"
			}
			configRel = filepath.ToSlash(configRel)
			configRel = strings.TrimSuffix(configRel, "/tsconfig.json")
			configRel = strings.TrimSuffix(configRel, "tsconfig.json")
			configRel = strings.TrimPrefix(configRel, "./")
			if configRel == "" || configRel == "." {
				return "tsconfig"
			}
			return "tsconfig:" + configRel
		}
		if dir == root || filepath.Dir(dir) == dir {
			break
		}
		dir = filepath.Dir(dir)
	}
	return "syntactic"
}

// isPHP reports whether a relative path is a PHP source file.
func isPHP(rel string) bool {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".php", ".phtml":
		return true
	}
	return false
}

// composerPackage maps a PHP source file to its logical package, matching
// internal/languages/php.packageID exactly. Files without a composer.json map
// to the "syntactic" fallback package. This is a mirror of php.packageID:
// root composer.json -> "composer", nested -> "composer:<rel-dir>".
func composerPackage(root, rel string) string {
	// vendor files belong to vendor:<vendor>/<package>, mirroring php.deps.go.
	if idx := strings.Index(filepath.ToSlash(rel), "vendor/"); idx >= 0 {
		parts := strings.Split(filepath.ToSlash(rel)[idx+len("vendor/"):], "/")
		if len(parts) >= 2 {
			return "vendor:" + parts[0] + "/" + parts[1]
		}
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	dir := filepath.Dir(abs)
	for {
		candidate := filepath.Join(dir, "composer.json")
		if _, err := os.Stat(candidate); err == nil {
			configRel, err := filepath.Rel(root, candidate)
			if err != nil {
				return "syntactic"
			}
			configRel = filepath.ToSlash(configRel)
			configRel = strings.TrimSuffix(configRel, "composer.json")
			configRel = strings.TrimPrefix(configRel, "./")
			configRel = strings.TrimSuffix(configRel, "/")
			if configRel == "" || configRel == "." {
				return "composer"
			}
			return "composer:" + configRel
		}
		if dir == root || filepath.Dir(dir) == dir {
			break
		}
		dir = filepath.Dir(dir)
	}
	return "syntactic"
}

// isPython reports whether a relative path is a Python source file.
func isPython(rel string) bool {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".py", ".pyi":
		return true
	}
	return false
}

// pyprojectPackage maps a Python source file to its logical package, mirroring
// internal/languages/python.packageID and deps.go exactly.
func pyprojectPackage(root, rel string) string {
	if idx := strings.Index(filepath.ToSlash(rel), "site-packages/"); idx >= 0 {
		return "dep:" + pythonDepName(filepath.ToSlash(rel)[idx+len("site-packages/"):])
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	dir := filepath.Dir(abs)
	for {
		for _, anchor := range []string{"pyproject.toml", "setup.py", "setup.cfg"} {
			candidate := filepath.Join(dir, anchor)
			if _, err := os.Stat(candidate); err == nil {
				configRel, err := filepath.Rel(root, candidate)
				if err != nil {
					return "syntactic"
				}
				configRel = filepath.ToSlash(configRel)
				configRel = strings.TrimSuffix(configRel, anchor)
				configRel = strings.TrimPrefix(configRel, "./")
				configRel = strings.TrimSuffix(configRel, "/")
				if configRel == "" || configRel == "." {
					return "pyproject"
				}
				return "pyproject:" + configRel
			}
		}
		if dir == root || filepath.Dir(dir) == dir {
			break
		}
		dir = filepath.Dir(dir)
	}
	return "syntactic"
}

func pythonDepName(tail string) string {
	parts := strings.Split(tail, "/")
	if len(parts) == 0 {
		return ""
	}
	name := parts[0]
	// dist-info / egg-info directories: vendor-name-version.dist-info -> vendor
	if strings.HasSuffix(name, ".dist-info") || strings.HasSuffix(name, ".egg-info") {
		name = strings.TrimSuffix(strings.TrimSuffix(name, ".dist-info"), ".egg-info")
		if i := strings.LastIndex(name, "-"); i > 0 {
			name = name[:i]
		}
	}
	// PEP 503 normalization: lowercase and collapse [-_.]+ to a single '-'.
	re := regexp.MustCompile(`[-_.]+`)
	return re.ReplaceAllString(strings.ToLower(name), "-")
}
