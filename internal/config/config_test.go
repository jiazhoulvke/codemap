package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/pflag"
)

func TestLoadPriority(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".codemap.yaml"), []byte("root: from-yaml\nlimit: 42\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	t.Setenv("CODEMAP_ROOT", "from-env")

	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.String("root", "", "")
	flags.Int("limit", 0, "")
	if err := flags.Parse([]string{"--root", "from-flag"}); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(flags)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Root != "from-flag" {
		t.Fatalf("flag must win over env and yaml, got %q", cfg.Root)
	}
	if cfg.Limit != 42 {
		t.Fatalf("yaml value should apply when flag unchanged, got %d", cfg.Limit)
	}
}

func TestLoadDefaultsWithoutConfig(t *testing.T) {
	dir := t.TempDir()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	cfg, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Root != "." || cfg.Limit != 100 || cfg.IndexPath != ".codemap/index.db" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadIndexDepsFlags(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".codemap.yaml"), []byte("index_deps: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	tests := []struct {
		name    string
		args    []string
		want    bool
		wantErr bool
	}{
		{"yaml default", nil, false, false},
		{"no-index-deps=false re-enables", []string{"--no-index-deps=false"}, true, false},
		{"no-index-deps=true disables", []string{"--no-index-deps=true"}, false, false},
		{"contradictory flags", []string{"--index-deps=true", "--no-index-deps=true"}, false, true},
		{"explicit index-deps", []string{"--index-deps=true"}, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
			flags.Bool("index-deps", true, "")
			flags.Bool("no-index-deps", false, "")
			if err := flags.Parse(tc.args); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(flags)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Load error = %v, wantErr %t", err, tc.wantErr)
			}
			if err != nil {
				return
			}
			if cfg.IndexDeps != tc.want {
				t.Fatalf("IndexDeps = %t, want %t", cfg.IndexDeps, tc.want)
			}
		})
	}
}

func TestLoadDepDepth(t *testing.T) {
	dir := t.TempDir()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	t.Setenv("CODEMAP_DEP_DEPTH", "")
	cfg, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DepDepth != 10 {
		t.Fatalf("default dep_depth = %d, want 10", cfg.DepDepth)
	}

	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.Int("dep-depth", 10, "")
	if err := flags.Parse([]string{"--dep-depth=3"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(flags)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DepDepth != 3 {
		t.Fatalf("--dep-depth=3 gave %d", cfg.DepDepth)
	}
}

func TestLoadDepDepthBoundaries(t *testing.T) {
	dir := t.TempDir()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)
	t.Setenv("CODEMAP_DEP_DEPTH", "")

	for _, tc := range []struct {
		args string
		want int
	}{
		{"--dep-depth=0", 0},   // workspace only
		{"--dep-depth=-1", -1}, // unset at parse time; DepDepthOf normalizes to default
		{"--dep-depth=abc", 0}, // pflag parse error keeps flag default 10? handled below
	} {
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
		flags.Int("dep-depth", 10, "")
		if err := flags.Parse([]string{tc.args}); err != nil {
			if tc.args == "--dep-depth=abc" {
				continue // pflag rejects non-integer, expected
			}
			t.Fatal(err)
		}
		cfg, err := Load(flags)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.DepDepth != tc.want {
			t.Errorf("%s gave %d, want %d", tc.args, cfg.DepDepth, tc.want)
		}
	}

	// Environment override.
	t.Setenv("CODEMAP_DEP_DEPTH", "7")
	cfg, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DepDepth != 7 {
		t.Fatalf("env CODEMAP_DEP_DEPTH=7 gave %d", cfg.DepDepth)
	}
}

func TestDepDepthOf(t *testing.T) {
	if got := DepDepthOf(&Config{}); got != 0 {
		t.Fatalf("zero Config gave %d, want 0 (workspace only)", got)
	}
	if got := DepDepthOf(&Config{DepDepth: -1}); got != DefaultDepDepth {
		t.Fatalf("negative gave %d, want %d", got, DefaultDepDepth)
	}
	if got := DepDepthOf(&Config{DepDepth: 5}); got != 5 {
		t.Fatalf("explicit 5 gave %d", got)
	}
}

func TestLoadLanguageBackwardCompat(t *testing.T) {
	dir := t.TempDir()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	t.Setenv("CODEMAP_LANGUAGE", "")
	t.Setenv("CODEMAP_PLUGIN", "")

	// Old YAML key.
	if err := os.WriteFile(filepath.Join(dir, ".codemap.yaml"), []byte("plugin: typescript\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language != "typescript" {
		t.Fatalf("yaml plugin fallback gave %q", cfg.Language)
	}

	// Old env var (no config file).
	if err := os.Remove(filepath.Join(dir, ".codemap.yaml")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEMAP_PLUGIN", "typescript")
	cfg, err = Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language != "typescript" {
		t.Fatalf("env CODEMAP_PLUGIN fallback gave %q", cfg.Language)
	}

	// New key takes precedence over old.
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.String("language", "go", "")
	flags.String("plugin", "go", "")
	if err := flags.Parse([]string{"--language=go"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(flags)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language != "go" {
		t.Fatalf("--language should win over CODEMAP_PLUGIN, got %q", cfg.Language)
	}
}

func TestLanguageOf(t *testing.T) {
	if got := LanguageOf(&Config{}); got != "go" {
		t.Fatalf("zero Config gave %q, want go", got)
	}
	if got := LanguageOf(&Config{Language: "typescript"}); got != "typescript" {
		t.Fatalf("explicit language gave %q", got)
	}
}

func TestLanguageExplicitFlag(t *testing.T) {
	dir := t.TempDir()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)
	t.Setenv("CODEMAP_LANGUAGE", "")
	t.Setenv("CODEMAP_PLUGIN", "")

	cfg, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LanguageExplicit {
		t.Fatal("unset language should not be explicit")
	}

	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.String("language", "go", "")
	if err := flags.Parse([]string{"--language=typescript"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(flags)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.LanguageExplicit || cfg.Language != "typescript" {
		t.Fatalf("explicit language not detected: %+v", cfg)
	}
}
