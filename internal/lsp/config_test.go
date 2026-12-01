package lsp

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/pflag"

	// Language plugins register themselves so DetectLanguage can find them.
	_ "github.com/jiazhoulvke/codemap/internal/languages/golang"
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
