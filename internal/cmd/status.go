package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"runtime"

	"github.com/jiazhoulvke/codemap/internal/storage"
	"github.com/spf13/cobra"
)

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show index status (and create an empty index if absent)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig(cmd.Flags())
			if err != nil {
				return err
			}
			db, err := storage.Open(cfg.IndexPath, false)
			if err != nil {
				return err
			}
			defer db.Close()
			if err := storage.Migrate(db); err != nil {
				return err
			}

			meta, err := storage.AllMeta(db)
			if err != nil {
				return err
			}
			meta["index_path"] = cfg.IndexPath
			var symbols, refs, packages, files int
			for _, q := range []struct {
				query string
				dest  *int
			}{
				{`SELECT count(*) FROM symbols`, &symbols},
				{`SELECT count(*) FROM refs`, &refs},
				{`SELECT count(*) FROM packages`, &packages},
				{`SELECT count(*) FROM files`, &files},
			} {
				if err := db.QueryRow(q.query).Scan(q.dest); err != nil {
					return err
				}
			}
			return writeStatus(cmd.OutOrStdout(), cfg.JSON, meta, symbols, refs, packages, files)
		},
	}
}

func writeStatus(w io.Writer, asJSON bool, meta map[string]string, symbols, refs, packages, files int) error {
	if asJSON {
		out := map[string]any{
			"metadata": meta,
			"counts": map[string]int{
				"symbols": symbols, "refs": refs, "packages": packages, "files": files,
			},
		}
		b, err := json.Marshal(out)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(b))
		return err
	}
	fmt.Fprintf(w, "index: %s\n", meta["index_path"])
	fmt.Fprintf(w, "schema_version: %s\n", meta["schema_version"])
	fmt.Fprintf(w, "tool_version: %s\n", toolVersion)
	fmt.Fprintf(w, "go_version: %s\n", runtime.Version())
	fmt.Fprintf(w, "build_tags: %s\n", meta["build_tags"])
	fmt.Fprintf(w, "index_started_at: %s\n", meta["index_started_at"])
	fmt.Fprintf(w, "symbols: %d  refs: %d  packages: %d  files: %d\n", symbols, refs, packages, files)
	return nil
}
