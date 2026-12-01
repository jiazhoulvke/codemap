package monitor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestMonitorEndToEnd starts the real CLI monitor against a small Go project,
// edits a source file, and verifies the index is updated automatically.
func TestMonitorEndToEnd(t *testing.T) {
	proj := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(proj, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/monitore2e\n\ngo 1.27\n")
	write("main.go", "package main\n\nfunc Keep() int { return 1 }\n")

	// Build the CLI once.
	bin := filepath.Join(t.TempDir(), "codemap")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "./cmd/codemap")
	build.Dir = projectRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	// Start monitor with a short debounce and an explicit index path.
	indexPath := filepath.Join(t.TempDir(), "index.db")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "monitor", proj,
		"--index-path", indexPath, "--debounce", "200ms", "--no-index-deps")
	var out syncBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()

	// Wait for the initial watch to be established by checking the log line.
	waitFor(t, 10*time.Second, func() bool {
		return strings.Contains(out.String(), "monitoring")
	})

	// Give the watcher a moment to register directories.
	time.Sleep(300 * time.Millisecond)

	// Add a new source file with a unique symbol.
	write("added.go", "package main\n\nfunc MonitorAddedSymbol() int { return 42 }\n")

	// Wait for the automatic reindex, then query for the new symbol.
	waitFor(t, 20*time.Second, func() bool {
		return strings.Contains(out.String(), "index updated")
	})
	search := exec.Command(bin, "search", "MonitorAddedSymbol", "--index-path", indexPath, "--json")
	searchOut, err := search.Output()
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if !strings.Contains(string(searchOut), "MonitorAddedSymbol") {
		t.Fatalf("new symbol not found in index after monitor update:\n%s\nmonitor log:\n%s", searchOut, out.String())
	}
}

func projectRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// Tests run from internal/monitor; the module root is two levels up.
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}
