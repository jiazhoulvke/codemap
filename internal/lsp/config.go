// Package lsp implements a lightweight, read-only LSP server backed by a
// pre-built codemap SQLite index.
package lsp

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/core"
	"github.com/jiazhoulvke/codemap/internal/monitor"
	"github.com/spf13/pflag"
)

// Config is the resolved runtime configuration of codemap-lsp.
type Config struct {
	IndexPath        string
	Root             string
	AutoUpdate       bool
	Monitor          bool
	Debounce         time.Duration
	BuildTags        string
	Jobs             int
	IndexDeps        bool
	DepDepth         int
	Language         string
	LanguageExplicit bool
}

// RegisterFlags registers the codemap-lsp command line flags.
func RegisterFlags(fs *pflag.FlagSet) {
	fs.String("index-path", "", "path to the codemap SQLite index (default <root>/.codemap/index.db)")
	fs.String("root", "", "workspace root (default: current directory)")
	fs.Bool("auto-update", true, "run one background incremental index update at startup")
	fs.Bool("monitor", true, "watch the workspace and update the index automatically after code changes")
	fs.Duration("debounce", monitor.DefaultDebounce, "quiet period before reindexing after the last file change")
	fs.String("language", "go", "language to index when auto-update/monitor writes the index (go, typescript)")
}

// LoadConfig resolves flags, environment and .codemap.yaml using the same
// precedence as the codemap CLI (flag > env > yaml > default).
func LoadConfig(fs *pflag.FlagSet) (*Config, error) {
	base, err := config.Load(fs)
	if err != nil {
		return nil, err
	}

	indexPath := ""
	root := base.Root
	autoUpdate := true
	watch := true
	debounce := monitor.DefaultDebounce
	language := base.Language
	languageExplicit := base.LanguageExplicit
	if fs != nil {
		if f := fs.Lookup("index-path"); f != nil && f.Changed {
			indexPath = f.Value.String()
		}
		if f := fs.Lookup("root"); f != nil && f.Changed {
			root = f.Value.String()
		}
		if f := fs.Lookup("auto-update"); f != nil && f.Changed {
			autoUpdate, err = fs.GetBool("auto-update")
			if err != nil {
				return nil, err
			}
		}
		if f := fs.Lookup("monitor"); f != nil && f.Changed {
			watch, err = fs.GetBool("monitor")
			if err != nil {
				return nil, err
			}
		}
		if f := fs.Lookup("debounce"); f != nil && f.Changed {
			debounce, err = fs.GetDuration("debounce")
			if err != nil {
				return nil, err
			}
		}
		if f := fs.Lookup("language"); f != nil && f.Changed {
			language, err = fs.GetString("language")
			if err != nil {
				return nil, err
			}
			languageExplicit = true
		}
	}
	if os.Getenv("CODEMAP_AUTO_UPDATE") == "false" {
		autoUpdate = false
	}
	if os.Getenv("CODEMAP_MONITOR") == "false" {
		watch = false
	}
	if raw := os.Getenv("CODEMAP_DEBOUNCE"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			debounce = d
		}
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			debounce = time.Duration(n) * time.Second
		}
	}

	if root == "" {
		root = "."
	}
	if indexPath == "" {
		indexPath = filepath.Join(root, ".codemap", "index.db")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("lsp: resolve root: %w", err)
	}
	absIndex, err := filepath.Abs(indexPath)
	if err != nil {
		return nil, fmt.Errorf("lsp: resolve index path: %w", err)
	}

	if !languageExplicit {
		if detected := core.DetectLanguage(absRoot); detected != "" {
			language = detected
		}
	}

	return &Config{
		IndexPath:        filepath.ToSlash(absIndex),
		Root:             filepath.ToSlash(absRoot),
		AutoUpdate:       autoUpdate,
		Monitor:          watch,
		Debounce:         debounce,
		BuildTags:        base.BuildTags,
		Jobs:             base.Jobs,
		IndexDeps:        base.IndexDeps,
		DepDepth:         base.DepDepth,
		Language:         language,
		LanguageExplicit: languageExplicit,
	}, nil
}

// ApplyInitialize updates the config from the LSP initialize parameters when
// no explicit --root/--index-path was supplied.
func (c *Config) ApplyInitialize(rootURI string, workspaceFolders []string, explicitRoot, explicitIndex bool) {
	if explicitRoot && explicitIndex {
		return
	}
	candidate := rootURI
	if candidate == "" && len(workspaceFolders) > 0 {
		candidate = workspaceFolders[0]
	}
	if candidate == "" {
		return
	}
	path := uriToPath(candidate)
	if path == "" {
		return
	}
	if !explicitRoot {
		c.Root = filepath.ToSlash(filepath.Clean(path))
	}
	if !explicitIndex {
		c.IndexPath = filepath.ToSlash(filepath.Join(path, ".codemap", "index.db"))
	}
	// The editor's rootUri is the authoritative workspace; infer the language
	// from it unless the user explicitly chose one.
	if !c.LanguageExplicit {
		if detected := core.DetectLanguage(c.Root); detected != "" {
			c.Language = detected
		}
	}
}

// uriToPath converts a file:// URI to a local path.
func uriToPath(uri string) string {
	if uri == "" {
		return ""
	}
	if !strings.HasPrefix(uri, "file://") {
		// Bare paths are accepted as a convenience for tests.
		if filepath.IsAbs(uri) {
			return uri
		}
		return ""
	}
	u, err := url.Parse(uri)
	if err != nil {
		return ""
	}
	p, err := url.PathUnescape(u.Path)
	if err != nil {
		return ""
	}
	if runtime.GOOS == "windows" && strings.HasPrefix(p, "/") && len(p) > 2 && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

// NormalizeRelative converts a file URI to a root-relative slash path matching
// the format stored in the symbols.files column.
func (c *Config) NormalizeRelative(uri string) string {
	abs := uriToPath(uri)
	if abs == "" {
		return ""
	}
	return core.NormalizePath(c.Root, abs)
}
