package lsp

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jiazhoulvke/codemap/internal/analyze"
	baseconfig "github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/storage"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// configKeys are the metadata keys that must match before an automatic
// update is allowed. A mismatch could trigger a full rebuild and overwrite
// the user's index configuration (§6.6).
var configKeys = []string{"tool_version", "go_version", "build_tags", "index_deps", "dep_depth", "language", "indexed_root"}

// startAutoUpdate launches one background incremental index refresh. All
// decisions are logged; failures never affect query handling.
func (s *Server) startAutoUpdate() {
	if !s.cfg.AutoUpdate {
		s.logger.Info("auto-update disabled")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cancel = cancel
	s.autoDone = make(chan struct{})
	done := s.autoDone
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		defer close(done)
		s.runAutoUpdate(ctx)
	}()
}

// autoUpdateConfig derives the index config from the server's resolved config.
// It must use s.cfg (including the auto-detected language) rather than loading
// a fresh CLI config, which would default to "go" and fail verifyConfig for a
// workspace whose language was inferred from characteristic files.
func (s *Server) autoUpdateConfig() *baseconfig.Config {
	return &baseconfig.Config{
		Root:             s.cfg.Root,
		IndexPath:        s.cfg.IndexPath,
		BuildTags:        s.cfg.BuildTags,
		Jobs:             s.cfg.Jobs,
		IndexDeps:        s.cfg.IndexDeps,
		DepDepth:         s.cfg.DepDepth,
		Language:         s.cfg.Language,
		LanguageExplicit: s.cfg.LanguageExplicit,
	}
}

func (s *Server) runAutoUpdate(ctx context.Context) {
	cfg := s.autoUpdateConfig()
	s.logger.Info("auto-update starting: root=%s index=%s build_tags=%q index_deps=%t",
		cfg.Root, cfg.IndexPath, cfg.BuildTags, cfg.IndexDeps)

	if err := s.verifyConfig(cfg); err != nil {
		s.logger.Warn("auto-update skipped: %v", err)
		return
	}
	lock, err := acquireWriteLock(cfg.IndexPath)
	if err != nil {
		s.logger.Warn("auto-update skipped: cannot acquire lock: %v", err)
		return
	}
	defer lock.release()

	if err := analyze.RunIndex(ctx, cfg); err != nil {
		if ctx.Err() != nil {
			s.logger.Info("auto-update cancelled by shutdown")
			return
		}
		s.logger.Warn("auto-update failed: %v", err)
		return
	}
	s.hoverCache.Clear()
	s.logger.Info("auto-update complete")
}

// verifyConfig compares the stored index configuration with the effective LSP
// configuration. Old indexes without indexed_root are treated as unknown and
// skipped rather than risking a wrong-root rebuild.
func (s *Server) verifyConfig(cfg *baseconfig.Config) error {
	db, err := storage.Open(cfg.IndexPath, true)
	if err != nil {
		return err
	}
	defer db.Close()

	values := map[string]string{
		"tool_version": "0.1.0",
		"go_version":   runtime.Version(),
		"build_tags":   cfg.BuildTags,
		"index_deps":   strconv.FormatBool(cfg.IndexDeps),
		"dep_depth":    strconv.Itoa(baseconfig.DepDepthOf(cfg)),
		"language":     baseconfig.LanguageOf(cfg),
		"indexed_root": filepath.ToSlash(cfg.Root),
	}
	for _, key := range configKeys {
		var stored string
		if err := db.QueryRow(`SELECT value FROM metadata WHERE key=?`, key).Scan(&stored); err != nil {
			if err == sql.ErrNoRows {
				if key == "indexed_root" {
					return fmt.Errorf("index has no indexed_root metadata; refusing to update")
				}
				continue // old index missing optional key: tolerate
			}
			return err
		}
		if stored != values[key] {
			return fmt.Errorf("index %s=%q, effective %q; refusing to update", key, stored, values[key])
		}
	}
	return nil
}

// writeLock is a simple advisory lock using an alongside .lock file created
// with O_EXCL. It prevents two processes from writing the same index.
type writeLock struct {
	path string
}

func acquireWriteLock(indexPath string) (*writeLock, error) {
	dir := filepath.Dir(indexPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := indexPath + ".lock"
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(f, "%d\n", os.Getpid())
	_ = f.Close()
	return &writeLock{path: path}, nil
}

func (l *writeLock) release() {
	_ = os.Remove(l.path)
}

// cancelAutoUpdate cancels the background update goroutine and waits for it
// up to a short timeout (packages.Load does not observe ctx).
func (s *Server) cancelAutoUpdate() {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		s.logger.Warn("auto-update did not stop within 3s; proceeding with shutdown")
	}
}

// notifyUpdate is kept as a thin wrapper so callers can send specific update
// notifications without importing glsp directly.
func (s *Server) notifyUpdate(ctx *glsp.Context, message string) {
	if ctx != nil && ctx.Notify != nil {
		ctx.Notify("window/logMessage", protocol.LogMessageParams{
			Type:    protocol.MessageTypeInfo,
			Message: strings.TrimSpace(message),
		})
	}
}
