// Package analyze orchestrates indexing without depending on any concrete
// language plugin type.
package analyze

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/core"
	"github.com/jiazhoulvke/codemap/internal/incremental"
	"github.com/jiazhoulvke/codemap/internal/incremental/usn"
	"github.com/jiazhoulvke/codemap/internal/storage"
)

const toolVersion = "0.1.0"

func currentConfig(cfg *config.Config) map[string]string {
	return map[string]string{
		"tool_version": toolVersion,
		"go_version":   runtime.Version(),
		"build_tags":   cfg.BuildTags,
		"language":     config.LanguageOf(cfg),
		"precise":      strconv.FormatBool(cfg.Precise),
		"index_deps":   strconv.FormatBool(cfg.IndexDeps),
		"dep_depth":    strconv.Itoa(config.DepDepthOf(cfg)),
		// indexed_root lets consumers (e.g. codemap-lsp) verify that their
		// workspace root matches the one used at index time (§6.6).
		"indexed_root": filepath.ToSlash(cfg.Root),
	}
}

func writeConfigMeta(db *sql.DB, values map[string]string) error {
	for k, v := range values {
		if err := storage.SetMeta(db, k, v); err != nil {
			return err
		}
	}
	return nil
}

// RunIndex performs a full or incremental index depending on the stored state.
func RunIndex(ctx context.Context, cfg *config.Config) error {
	// Work on a copy so auto-detection never mutates the caller's config:
	// a long-lived caller may reuse the same pointer across runs, and
	// re-detection on later runs must not silently change the language that
	// writeConfigMeta records for this run.
	runCfg := *cfg
	cfg = &runCfg
	// Infer the language from the workspace when the user did not choose one.
	if !cfg.LanguageExplicit {
		if detected := core.DetectLanguage(cfg.Root); detected != "" {
			cfg.Language = detected
		}
	}
	db, err := storage.Open(cfg.IndexPath, false)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := storage.Migrate(db); err != nil {
		return err
	}

	var packageCount int
	if err := db.QueryRow(`SELECT count(*) FROM packages`).Scan(&packageCount); err != nil {
		return err
	}
	if packageCount == 0 || cfg.Full {
		return fullIndex(ctx, cfg, db)
	}

	var detector *incremental.Detector
	if cfg.USN {
		detector = incremental.NewWithSource(cfg.Root, db, usn.New(cfg.Root, db))
	} else {
		detector = incremental.New(cfg.Root, db)
	}
	changes, err := detector.Scan()
	if err != nil {
		return err
	}
	configChanged, err := incremental.ConfigChanged(db, currentConfig(cfg))
	if err != nil {
		return err
	}
	if configChanged || incremental.IsManifestChange(changes) {
		// go.mod/go.work or tool configuration changed: full rebuild with
		// a complete path reconciliation that removes ghost entries.
		return fullIndex(ctx, cfg, db)
	}
	return incrementalIndex(ctx, cfg, db, changes)
}

func fullIndex(ctx context.Context, cfg *config.Config, db *sql.DB) error {
	plugin, err := selectPlugin(config.LanguageOf(cfg))
	if err != nil {
		return err
	}
	req := core.IndexRequest{
		Root: cfg.Root,
		Pkgs: nil, // full index uses ./...
		Config: map[string]string{
			"build_tags": cfg.BuildTags,
			"index_deps": strconv.FormatBool(cfg.IndexDeps),
			"dep_depth":  strconv.Itoa(config.DepDepthOf(cfg)),
			"precise":    strconv.FormatBool(cfg.Precise),
			"jobs":       strconv.Itoa(cfg.Jobs),
		},
	}
	started := time.Now().UnixNano()
	if streamer, ok := plugin.(core.StreamIndexer); ok {
		// Stream packages to storage one at a time so a large dependency tree
		// does not hold every package's symbols/refs in memory at once.
		// First pass collects package paths for pruning; the plugin's stream
		// is then consumed and each package written immediately.
		paths, err := streamer.StreamIndexPaths(ctx, req)
		if err != nil {
			return fmt.Errorf("analyze: plugin %s: %w", plugin.Name(), err)
		}
		if err := storage.PrunePackages(db, paths); err != nil {
			return err
		}
		if err := streamer.StreamIndex(ctx, req, func(pkg core.PackageIndex) error {
			return storage.WritePackages(db, []core.PackageIndex{pkg}, cfg.Root, started)
		}); err != nil {
			return fmt.Errorf("analyze: plugin %s: %w", plugin.Name(), err)
		}
	} else {
		result, err := plugin.Index(ctx, req)
		if err != nil {
			return fmt.Errorf("analyze: plugin %s: %w", plugin.Name(), err)
		}
		keep := make([]string, 0, len(result.Packages))
		for _, pkg := range result.Packages {
			keep = append(keep, pkg.PkgPath)
		}
		if err := storage.PrunePackages(db, keep); err != nil {
			return err
		}
		if err := storage.WritePackages(db, result.Packages, cfg.Root, started); err != nil {
			return err
		}
	}
	if err := incremental.RecordManifests(db, cfg.Root); err != nil {
		return err
	}
	// Seed the USN cursor at the full-index high-water mark so the next
	// --usn run only sees changes made after this baseline.
	usn.SeedAfterFullIndex(cfg.Root, db)
	return writeConfigMeta(db, currentConfig(cfg))
}

func incrementalIndex(ctx context.Context, cfg *config.Config, db *sql.DB, changes []incremental.Change) error {
	plugin, err := selectPlugin(config.LanguageOf(cfg))
	if err != nil {
		return err
	}

	// Files deleted from disk remove their whole package.
	deleted := make(map[string]bool)
	for _, c := range changes {
		if c.Kind != "deleted" {
			continue
		}
		var pkg string
		if err := db.QueryRow(`SELECT pkg_path FROM files WHERE path=?`, c.Path).Scan(&pkg); err == nil && pkg != "" {
			deleted[pkg] = true
		}
	}
	for pkg := range deleted {
		if err := storage.DeletePackage(db, pkg); err != nil {
			return err
		}
	}

	affected, err := incremental.AffectedPackages(cfg.Root, db, changes)
	if err != nil {
		return err
	}
	queue := make([]string, 0, len(affected))
	for _, pkg := range affected {
		if !deleted[pkg] {
			queue = append(queue, pkg)
		}
	}

	started := time.Now().UnixNano()
	visited := make(map[string]bool)
	for len(queue) > 0 {
		pkg := queue[0]
		queue = queue[1:]
		if visited[pkg] {
			continue
		}
		visited[pkg] = true

		req := core.IndexRequest{
			Root: cfg.Root,
			Pkgs: []string{pkg}, // targeted load; never ./...
			Config: map[string]string{
				"build_tags": cfg.BuildTags,
				"index_deps": strconv.FormatBool(cfg.IndexDeps),
				"dep_depth":  strconv.Itoa(config.DepDepthOf(cfg)),
				"precise":    strconv.FormatBool(cfg.Precise),
				"skip_deps":  "true", // dependency data is already in the DB
				"jobs":       strconv.Itoa(cfg.Jobs),
			},
		}
		result, err := plugin.Index(ctx, req)
		if err != nil {
			continue // tolerate broken packages; keep the previous index
		}
		var indexed *core.PackageIndex
		for i := range result.Packages {
			if result.Packages[i].PkgPath == pkg {
				indexed = &result.Packages[i]
				break
			}
		}
		if indexed == nil {
			continue
		}

		var oldHash string
		_ = db.QueryRow(`SELECT export_hash FROM packages WHERE pkg_path=?`, pkg).Scan(&oldHash)
		if err := storage.WritePackages(db, []core.PackageIndex{*indexed}, cfg.Root, started); err != nil {
			return err
		}
		if oldHash != indexed.Summary.ExportHash {
			importers, err := incremental.FindImporters(db, pkg)
			if err != nil {
				return err
			}
			for _, imp := range importers {
				if !visited[imp] {
					queue = append(queue, imp)
				}
			}
		}
	}

	// Even when no package was reindexed, commit the new watermark.
	if err := storage.WritePackages(db, nil, cfg.Root, started); err != nil {
		return err
	}
	return writeConfigMeta(db, currentConfig(cfg))
}

func selectPlugin(name string) (core.LanguagePlugin, error) {
	if name == "" {
		plugins := core.All()
		if len(plugins) == 0 {
			return nil, fmt.Errorf("analyze: no language plugin registered")
		}
		return plugins[0], nil
	}
	p, ok := core.Get(name)
	if !ok {
		return nil, fmt.Errorf("analyze: unknown plugin %q", name)
	}
	return p, nil
}

// IndexStartedAt returns the stored high-water mark for diagnostics.
func IndexStartedAt(db *sql.DB) int64 {
	value, err := storage.GetMeta(db, "index_started_at")
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(value, 10, 64)
	return n
}
