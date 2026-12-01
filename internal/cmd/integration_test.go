package cmd_test

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/cmd"
	_ "github.com/jiazhoulvke/codemap/internal/languages/golang"
)

func fixtureRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "testdata", "fixture"))
}

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := cmd.NewRootCmd()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(args)
	err := root.Execute()
	return buf.String(), err
}

func TestQueryCommandsAgainstFixture(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	if out, err := runCLI(t, "index", fixtureRoot(t), "--index-path", dbPath); err != nil {
		t.Fatalf("index failed: %v\n%s", err, out)
	}

	// search --json
	out, err := runCLI(t, "search", "helper", "--index-path", dbPath, "--json")
	if err != nil {
		t.Fatalf("search failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "go:example.com/fixture/p00#helper") {
		t.Fatalf("search output missing helper: %s", out)
	}
	var symbols []map[string]any
	if err := json.Unmarshal([]byte(out), &symbols); err != nil {
		t.Fatalf("search JSON invalid: %v\n%s", err, out)
	}

	// refs --json
	out, err = runCLI(t, "refs", "go:example.com/fixture/p00#New", "--index-path", dbPath, "--json")
	if err != nil {
		t.Fatalf("refs failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "go:example.com/fixture/p01#Call") {
		t.Fatalf("refs output missing caller: %s", out)
	}

	// callers --json
	out, err = runCLI(t, "callers", "go:example.com/fixture/p00#New", "--index-path", dbPath, "--json")
	if err != nil {
		t.Fatalf("callers failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "go:example.com/fixture/p01#Call") {
		t.Fatalf("callers output missing caller: %s", out)
	}

	// impls --json
	out, err = runCLI(t, "impls", "go:example.com/fixture/p00#Greeter", "--index-path", dbPath, "--json")
	if err != nil {
		t.Fatalf("impls failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "go:example.com/fixture/p00#Impl") {
		t.Fatalf("impls output missing Impl: %s", out)
	}
}

func TestSearchModes(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	if _, err := runCLI(t, "index", fixtureRoot(t), "--index-path", dbPath); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"--fuzzy", "--regex"} {
		out, err := runCLI(t, "search", "helper", mode, "--index-path", dbPath, "--json")
		if err != nil {
			t.Fatalf("search %s failed: %v\n%s", mode, err, out)
		}
		if !strings.Contains(out, "go:example.com/fixture/p00#helper") {
			t.Fatalf("search %s output missing helper: %s", mode, out)
		}
	}
}
