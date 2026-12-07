// Package cmd wires the cobra command tree to the application services.
package cmd

import (
	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const toolVersion = "0.1.0"

// NewRootCmd builds the CLI command tree.
func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "codemap",
		Short: "Prebuilt semantic code index with incremental updates",
		Long:  "codemap builds a semantic index of a codebase into SQLite and answers symbol, reference, caller and implementation queries without a running LSP server.",
	}
	f := root.PersistentFlags()
	f.String("root", ".", "workspace root")
	f.String("index-path", ".codemap/index.db", "index database path (default: <root>/.codemap/index.db, relative to project root for index)")
	f.String("build-tags", "", "comma separated build tags")
	f.Int("jobs", 0, "parallel workers (0 = automatic)")
	f.Bool("case-sensitive", false, "case sensitive symbol search")
	f.Bool("fuzzy", false, "fuzzy symbol search")
	f.Bool("regex", false, "regex symbol search")
	f.String("kind", "", "filter by symbol kind")
	f.Int("limit", 100, "maximum number of results")
	f.Bool("json", false, "emit JSON output")
	f.Bool("full", false, "force full reindex")
	f.Bool("index-deps", true, "index dependencies (standard library and third-party modules)")
	f.Bool("no-index-deps", false, "skip dependency indexing; index only the workspace packages")
	f.Int("dep-depth", 10, "maximum import-graph depth for dependency indexing (0 = workspace only, 10 = default)")
	f.String("language", "go", "language to index (go, typescript, php, python)")
	f.Bool("precise", false, "use an external semantic engine to refine JS/TS references (requires tsserver)")
	f.Bool("usn", false, "use NTFS USN Journal for change detection (Windows NTFS, admin required)")

	root.AddCommand(
		newStatusCmd(),
		newMaintenanceCmd(),
		newExportSCIPCmd(),
		newIndexCmd(),
		newMonitorCmd(),
		newSearchCmd(),
		newRefsCmd(),
		newCallersCmd(),
		newImplsCmd(),
	)
	return root
}

// Execute runs the root command.
func Execute() error {
	return NewRootCmd().Execute()
}

func loadConfig(flags *pflag.FlagSet) (*config.Config, error) {
	return config.Load(flags)
}
