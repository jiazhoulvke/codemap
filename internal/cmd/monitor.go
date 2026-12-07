package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jiazhoulvke/codemap/internal/monitor"
	"github.com/spf13/cobra"
)

// newMonitorCmd builds the monitor command: a long-running watcher that
// reindexes the repository automatically after code changes.
func newMonitorCmd() *cobra.Command {
	var debounce time.Duration
	cmd := &cobra.Command{
		Use:   "monitor [path]",
		Short: "Watch the repository and update its index automatically",
		Long: "Watches the repository tree (recursively on Windows via ReadDirectoryChangesW) " +
			"and triggers an incremental index update after code changes settle. " +
			"Press Ctrl+C to stop.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(cmd.Flags())
			if err != nil {
				return err
			}
			if cfg.USN {
				return fmt.Errorf("--usn only applies to 'codemap index'; monitor uses fsnotify")
			}
			root := cfg.Root
			if len(args) == 1 {
				root = args[0]
			}
			abs, err := filepath.Abs(root)
			if err != nil {
				return err
			}
			cfg.Root = abs
			// Same one-database-per-project rule as `index`.
			if f := cmd.Flags().Lookup("index-path"); f == nil || !f.Changed {
				cfg.IndexPath = filepath.Join(abs, ".codemap", "index.db")
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "monitoring %s (index: %s, debounce: %s)\n", abs, cfg.IndexPath, debounce)

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			opts := monitor.Options{
				Debounce: debounce,
				OnUpdate: func(full bool, runErr error) {
					if runErr != nil {
						fmt.Fprintf(out, "reindex failed: %v\n", runErr)
						return
					}
					if full {
						fmt.Fprintln(out, "index updated (full rebuild)")
					} else {
						fmt.Fprintln(out, "index updated (incremental)")
					}
				},
			}
			if err := monitor.Run(ctx, cfg, opts); err != nil {
				return err
			}
			fmt.Fprintln(out, "monitor stopped")
			return nil
		},
	}
	cmd.Flags().DurationVar(&debounce, "debounce", monitor.DefaultDebounce,
		"quiet period before reindexing after the last file change")
	return cmd
}
