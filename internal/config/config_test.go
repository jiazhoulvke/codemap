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
