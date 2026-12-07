package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/pflag"

	// Language plugins register themselves so DetectLanguage can find them.
	_ "github.com/jiazhoulvke/codemap/internal/languages/golang"
	_ "github.com/jiazhoulvke/codemap/internal/languages/php"
	_ "github.com/jiazhoulvke/codemap/internal/languages/python"
	_ "github.com/jiazhoulvke/codemap/internal/languages/typescript"
)

func newFlagSet(t *testing.T, args ...string) *pflag.FlagSet {
	t.Helper()
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	RegisterFlags(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return fs
}

func TestLoadConfigMonitorDefaults(t *testing.T) {
	t.Setenv("CODEMAP_MONITOR", "")
	t.Setenv("CODEMAP_DEBOUNCE", "")
	cfg, err := LoadConfig(newFlagSet(t))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Monitor {
		t.Fatal("monitor should be enabled by default")
	}
	if cfg.Debounce != 3*time.Second {
		t.Fatalf("debounce = %s, want 3s", cfg.Debounce)
	}
}

func TestLoadConfigMonitorFlags(t *testing.T) {
	t.Setenv("CODEMAP_MONITOR", "")
	t.Setenv("CODEMAP_DEBOUNCE", "")
	cfg, err := LoadConfig(newFlagSet(t, "--monitor=false", "--debounce=7s", "--root=/tmp/proj"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Monitor {
		t.Fatal("--monitor=false should disable the watcher")
	}
	if cfg.Debounce != 7*time.Second {
		t.Fatalf("debounce = %s, want 7s", cfg.Debounce)
	}
}

func TestLoadConfigMonitorEnv(t *testing.T) {
	t.Setenv("CODEMAP_MONITOR", "false")
	t.Setenv("CODEMAP_DEBOUNCE", "1500ms")
	cfg, err := LoadConfig(newFlagSet(t))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Monitor {
		t.Fatal("CODEMAP_MONITOR=false should disable the watcher")
	}
	if cfg.Debounce != 1500*time.Millisecond {
		t.Fatalf("debounce = %s, want 1.5s", cfg.Debounce)
	}
}

func TestLoadConfigLanguageFlag(t *testing.T) {
	t.Setenv("CODEMAP_MONITOR", "")
	t.Setenv("CODEMAP_LANGUAGE", "")
	cfg, err := LoadConfig(newFlagSet(t, "--language=typescript"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language != "typescript" {
		t.Fatalf("language = %q, want typescript", cfg.Language)
	}
}

func TestLoadConfigAutoDetectLanguage(t *testing.T) {
	t.Setenv("CODEMAP_LANGUAGE", "")
	t.Setenv("CODEMAP_PLUGIN", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tsconfig.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(newFlagSet(t, "--root="+dir))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language != "typescript" {
		t.Fatalf("auto-detected language = %q, want typescript", cfg.Language)
	}
}

func TestApplyInitializeRedetectsLanguage(t *testing.T) {
	orig := configLogf
	defer func() { configLogf = orig }()
	var logs []string
	configLogf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}

	t.Setenv("CODEMAP_LANGUAGE", "")
	t.Setenv("CODEMAP_PLUGIN", "")
	goRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(goRoot, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old, _ := os.Getwd()
	if err := os.Chdir(goRoot); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)
	cfg, err := LoadConfig(newFlagSet(t))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language != "go" {
		t.Fatalf("initial language = %q, want go", cfg.Language)
	}

	// No explicit --root: the editor's rootUri is authoritative and wins.
	tsRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(tsRoot, "package.json"), []byte(`{"name":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.ApplyInitialize("file://"+filepath.ToSlash(tsRoot), nil, false, false)
	if cfg.Language != "typescript" {
		t.Fatalf("language after initialize = %q, want typescript", cfg.Language)
	}
	found := false
	for _, l := range logs {
		if strings.Contains(l, "typescript") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected detection log, got %v", logs)
	}
}

func TestAutoUpdateConfigUsesResolvedLanguage(t *testing.T) {
	s := &Server{cfg: &Config{
		Root:             "/repo",
		IndexPath:        "/repo/.codemap/index.db",
		Language:         "typescript",
		LanguageExplicit: false, // inferred from the workspace
		BuildTags:        "integration",
		Jobs:             7,
		IndexDeps:        true,
		DepDepth:         4,
	}}
	got := s.autoUpdateConfig()
	if got.Language != "typescript" {
		t.Fatalf("auto-update language = %q, want typescript", got.Language)
	}
	if got.LanguageExplicit {
		t.Fatal("LanguageExplicit should be carried through, not set")
	}
	if got.Root != "/repo" || got.IndexPath != "/repo/.codemap/index.db" || got.BuildTags != "integration" || got.Jobs != 7 || got.DepDepth != 4 {
		t.Fatalf("other config fields not carried: %+v", got)
	}
}

func TestLoadConfigMixedManifestsPrefersTypeScript(t *testing.T) {
	t.Setenv("CODEMAP_LANGUAGE", "")
	t.Setenv("CODEMAP_PLUGIN", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "composer.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(newFlagSet(t, "--root="+dir))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language != "typescript" {
		t.Fatalf("mixed manifests detected as %q, want typescript", cfg.Language)
	}
}

func TestLoadConfigHoverCacheFlagOverridesEnv(t *testing.T) {
	// Explicit flags must win over environment variables (README precedence).
	t.Setenv("CODEMAP_HOVER_CACHE_SIZE", "999")
	t.Setenv("CODEMAP_HOVER_CACHE_TTL", "99m")
	cfg, err := LoadConfig(newFlagSet(t, "--hover-cache-size=17", "--hover-cache-ttl=2m"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HoverCacheSize != 17 {
		t.Fatalf("HoverCacheSize = %d, want 17 (flag must override env)", cfg.HoverCacheSize)
	}
	if cfg.HoverCacheTTL != 2*time.Minute {
		t.Fatalf("HoverCacheTTL = %v, want 2m (flag must override env)", cfg.HoverCacheTTL)
	}
}

func TestLoadConfigHoverCacheEnvUsedWhenNoFlag(t *testing.T) {
	t.Setenv("CODEMAP_HOVER_CACHE_SIZE", "64")
	t.Setenv("CODEMAP_HOVER_CACHE_TTL", "10m")
	cfg, err := LoadConfig(newFlagSet(t))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HoverCacheSize != 64 || cfg.HoverCacheTTL != 10*time.Minute {
		t.Fatalf("env not applied: size=%d ttl=%v", cfg.HoverCacheSize, cfg.HoverCacheTTL)
	}
}

func TestLoadConfigHoverCacheNegativeFlagRejected(t *testing.T) {
	if _, err := LoadConfig(newFlagSet(t, "--hover-cache-size=-1")); err == nil {
		t.Fatal("negative --hover-cache-size should be rejected")
	}
}
