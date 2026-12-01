package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer is safe for concurrent writes (subprocess output pump) and
// reads (test assertions).
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestLSPMonitorAutoUpdates verifies that codemap-lsp, when started with
// monitoring enabled (the default), watches the workspace and automatically
// refreshes the index after a code change — without any CLI invocation.
func TestLSPMonitorAutoUpdates(t *testing.T) {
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
	write("go.mod", "module example.com/lspmonitor\n\ngo 1.27\n")
	write("main.go", "package main\n\nfunc Keep() int { return 1 }\n")

	binDir := t.TempDir()
	bin := filepath.Join(binDir, "codemap-lsp")
	cli := filepath.Join(binDir, "codemap")
	if runtime.GOOS == "windows" {
		bin += ".exe"
		cli += ".exe"
	}
	for _, target := range []struct{ out, pkg string }{
		{bin, "./cmd/codemap-lsp"}, {cli, "./cmd/codemap"},
	} {
		cmd := exec.Command("go", "build", "-o", target.out, target.pkg)
		cmd.Dir = repoRoot(t)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", target.pkg, err, out)
		}
	}

	indexPath := filepath.Join(proj, ".codemap", "index.db")
	// Build a baseline index with the same config the LSP will use.
	idx := exec.Command(cli, "index", proj, "--index-path", indexPath, "--no-index-deps")
	if out, err := idx.CombinedOutput(); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}

	cmd := exec.Command(bin, "--index-path", indexPath, "--root", proj,
		"--auto-update=false", "--monitor=true", "--debounce=200ms")
	cmd.Env = append(os.Environ(), "CODEMAP_INDEX_DEPS=false")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()

	reader := bufio.NewReader(stdout)
	send := func(method string, id int, params any) {
		t.Helper()
		m := map[string]any{"jsonrpc": "2.0", "method": method}
		if id > 0 {
			m["id"] = id
		}
		if params != nil {
			m["params"] = params
		}
		b, _ := json.Marshal(m)
		fmt.Fprintf(stdin, "Content-Length: %d\r\n\r\n%s", len(b), b)
	}
	send("initialize", 1, map[string]any{
		"processId": nil,
		"rootUri":   "file://" + filepath.ToSlash(proj),
		"capabilities": map[string]any{
			"general": map[string]any{"positionEncodings": []string{"utf-8"}},
		},
	})
	waitResponse(t, reader, 1)
	send("initialized", 0, map[string]any{})

	// Wait for the monitor to register its watcher.
	waitLog(t, &logs, "workspace monitor starting", 10*time.Second)

	// Add a source file with a unique symbol.
	write("added.go", "package main\n\nfunc LSPMonitorAddedSymbol() int { return 7 }\n")

	// The monitor should reindex; poll the index DB via the CLI until the new
	// symbol appears.
	deadline := time.Now().Add(20 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		out, err := exec.Command(cli, "search", "LSPMonitorAddedSymbol", "--index-path", indexPath, "--json").Output()
		if err == nil && strings.Contains(string(out), "LSPMonitorAddedSymbol") {
			found = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !found {
		t.Fatalf("monitor did not update the index; logs:\n%s", logs.String())
	}

	send("shutdown", 2, nil)
	waitResponse(t, reader, 2)
	send("exit", 0, nil)
}

func waitResponse(t *testing.T, r *bufio.Reader, id int) {
	t.Helper()
	for {
		// Read headers until the blank line, then the body.
		length := -1
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatalf("read header: %v", err)
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				fmt.Sscanf(strings.TrimSpace(line[len("content-length:"):]), "%d", &length)
			}
		}
		if length < 0 {
			t.Fatal("no Content-Length header")
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			t.Fatalf("read body: %v", err)
		}
		var resp map[string]any
		_ = json.Unmarshal(body, &resp)
		if resp["id"] == float64(id) {
			return
		}
		// Server-initiated notification (e.g. window/logMessage): skip.
	}
}

func waitLog(t *testing.T, b *syncBuffer, needle string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(b.String(), needle) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for log %q; logs:\n%s", needle, b.String())
}
