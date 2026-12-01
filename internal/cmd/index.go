package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/jiazhoulvke/codemap/internal/analyze"
	"github.com/spf13/cobra"
)

// newIndexCmd builds the index command.
func newIndexCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "index [path]",
		Short: "Build or update the semantic index",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(cmd.Flags())
			if err != nil {
				return err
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
			// One database per project: when --index-path was not given
			// explicitly, place the default database inside the project root
			// rather than in the caller's current directory.
			if f := cmd.Flags().Lookup("index-path"); f == nil || !f.Changed {
				// Keep the database (and its -wal/-shm/lock sidecars) inside a
				// dedicated .codemap directory at the project root.
				cfg.IndexPath = filepath.Join(abs, ".codemap", "index.db")
			}
			fmt.Fprintf(cmd.OutOrStdout(), "indexing %s\n", abs)
			if err := analyze.RunIndex(cmd.Context(), cfg); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "index complete")
			return nil
		},
	}
}
