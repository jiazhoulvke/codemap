package lsp

import (
	"context"
	"fmt"
	"time"

	"github.com/jiazhoulvke/codemap/internal/analyze"
	baseconfig "github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/monitor"
)

// startMonitor launches the workspace file watcher after the one-shot
// auto-update has finished, so the two never write the index concurrently.
// The monitor reuses the same config verification and advisory lock as the
// auto-update path.
func (s *Server) startMonitor() {
	if !s.cfg.Monitor {
		s.logger.Info("workspace monitor disabled")
		return
	}
	s.mu.Lock()
	autoDone := s.autoDone
	if autoDone == nil {
		// No auto-update was scheduled; proceed immediately.
		autoDone = make(chan struct{})
		close(autoDone)
	}
	s.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.monitorCancel = cancel
	s.mu.Unlock()

	s.monitorWg.Add(1)
	go func() {
		defer s.monitorWg.Done()
		defer cancel()
		// Wait for the one-shot auto-update to release the write lock.
		select {
		case <-autoDone:
		case <-ctx.Done():
			return
		}
		s.logger.Info("workspace monitor starting: root=%s debounce=%s", s.cfg.Root, s.cfg.Debounce)
		opts := monitor.Options{
			Debounce: s.cfg.Debounce,
			RunIndex: s.guardedRunIndex,
			OnUpdate: func(full bool, err error) {
				if err != nil {
					s.logger.Warn("monitor reindex failed: %v", err)
					return
				}
				s.hoverCache.Clear()
				if full {
					s.logger.Info("monitor: index updated (full rebuild)")
				} else {
					s.logger.Info("monitor: index updated (incremental)")
				}
			},
		}
		cfg := &baseconfig.Config{
			Root:      s.cfg.Root,
			IndexPath: s.cfg.IndexPath,
			BuildTags: s.cfg.BuildTags,
			Jobs:      s.cfg.Jobs,
			IndexDeps: s.cfg.IndexDeps,
			DepDepth:  s.cfg.DepDepth,
			Language:  s.cfg.Language,
		}
		if err := monitor.Run(ctx, cfg, opts); err != nil {
			s.logger.Warn("monitor stopped with error: %v", err)
		}
	}()
}

// guardedRunIndex is the reindex callback injected into monitor. It applies
// the same safety checks as the startup auto-update: refuse to write when the
// stored index configuration differs, and hold the advisory write lock for
// the duration of the update.
func (s *Server) guardedRunIndex(ctx context.Context, cfg *baseconfig.Config) error {
	if err := s.verifyConfig(cfg); err != nil {
		return fmt.Errorf("monitor skipped: %w", err)
	}
	lock, err := acquireWriteLock(cfg.IndexPath)
	if err != nil {
		return fmt.Errorf("monitor skipped: cannot acquire lock: %w", err)
	}
	defer lock.release()
	return analyze.RunIndex(ctx, cfg)
}

// cancelMonitor stops the workspace watcher and waits briefly for it to
// finish any in-flight reindex. The monitor's context cancellation also
// signals analyze.RunIndex where possible.
func (s *Server) cancelMonitor() {
	s.mu.Lock()
	cancel := s.monitorCancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		s.monitorWg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		s.logger.Warn("monitor did not stop within 3s; proceeding with shutdown")
	}
}
