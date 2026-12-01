package engine

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"
)

// TSServer drives tsserver over its newline-delimited JSON protocol.
// It is safe for sequential use from one goroutine.
type TSServer struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	mu     sync.Mutex
	seq    int
	closed bool
}

// Start launches tsserver.js with the given working directory.
func Start(tsserverPath, cwd string) (*TSServer, error) {
	cmd := exec.Command("node", tsserverPath)
	cmd.Dir = cwd
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	cmd.Stderr = nil // tsserver logs to stderr; ignore to avoid blocking
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return nil, err
	}
	return &TSServer{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdout)}, nil
}

// Configure sets server options once after startup.
func (t *TSServer) Configure(memoryMB int) error {
	return t.request("configure", map[string]any{
		"hostInfo": "codemap", "maxTsServerMemory": memoryMB,
	}, nil)
}

// Open registers a file with its full content (avoids disk races).
func (t *TSServer) Open(file, content string) error {
	args := map[string]any{"file": file, "fileContent": content}
	return t.request("open", args, nil)
}

// Definition resolves the symbol at a 1-based position.
func (t *TSServer) Definition(loc Location) ([]Definition, error) {
	args := map[string]any{"file": loc.File, "line": loc.Line, "offset": loc.Offset}
	var body []struct {
		File  string `json:"file"`
		Start struct {
			Line   int `json:"line"`
			Offset int `json:"offset"`
		} `json:"start"`
	}
	if err := t.request("definition", args, &body); err != nil {
		return nil, err
	}
	out := make([]Definition, 0, len(body))
	for _, d := range body {
		out = append(out, Definition{File: d.File, Line: d.Start.Line, Offset: d.Start.Offset})
	}
	return out, nil
}

// References returns all references at a 1-based position.
func (t *TSServer) References(loc Location) ([]Definition, error) {
	args := map[string]any{"file": loc.File, "line": loc.Line, "offset": loc.Offset}
	var body struct {
		Refs []struct {
			File  string `json:"file"`
			Start struct {
				Line   int `json:"line"`
				Offset int `json:"offset"`
			} `json:"start"`
		} `json:"refs"`
	}
	if err := t.request("references", args, &body); err != nil {
		return nil, err
	}
	out := make([]Definition, 0, len(body.Refs))
	for _, d := range body.Refs {
		out = append(out, Definition{File: d.File, Line: d.Start.Line, Offset: d.Start.Offset})
	}
	return out, nil
}

// request sends a request and waits for the matching response. tsserver uses
// a monotonically increasing seq and echoes it as request_seq.
func (t *TSServer) request(command string, args any, body any) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return fmt.Errorf("tsserver: closed")
	}
	t.seq++
	msg := map[string]any{
		"seq": t.seq, "type": "request", "command": command, "arguments": args,
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if _, err := t.stdin.Write(append(data, '\n')); err != nil {
		return err
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		line, err := t.stdout.ReadString('\n')
		if err != nil {
			return fmt.Errorf("tsserver: read: %w", err)
		}
		var resp struct {
			Type       string          `json:"type"`
			RequestSeq int             `json:"request_seq"`
			Success    bool            `json:"success"`
			Message    string          `json:"message"`
			Body       json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			continue // ignore events/malformed lines
		}
		if resp.Type != "response" || resp.RequestSeq != t.seq {
			continue
		}
		if !resp.Success {
			return fmt.Errorf("tsserver: %s failed: %s", command, resp.Message)
		}
		if body != nil && len(resp.Body) > 0 {
			return json.Unmarshal(resp.Body, body)
		}
		return nil
	}
	return fmt.Errorf("tsserver: timeout waiting for %s", command)
}

// Close terminates the child process.
func (t *TSServer) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	_ = t.stdin.Close()
	_ = t.cmd.Process.Kill()
	_ = t.cmd.Wait()
	return nil
}
