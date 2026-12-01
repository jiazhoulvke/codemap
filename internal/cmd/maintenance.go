package cmd

import (
	"fmt"

	"github.com/jiazhoulvke/codemap/internal/storage"
	"github.com/spf13/cobra"
)

func newMaintenanceCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "maintenance",
		Short: "Merge FTS indexes and verify their integrity",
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
			for _, stmt := range []string{
				`INSERT INTO symbols_fts(symbols_fts,rank) VALUES('merge',500)`,
				`INSERT INTO symbols_fts_aux(symbols_fts_aux,rank) VALUES('merge',500)`,
				`INSERT INTO symbols_fts(symbols_fts,rank) VALUES('integrity-check',1)`,
				`INSERT INTO symbols_fts_aux(symbols_fts_aux,rank) VALUES('integrity-check',1)`,
			} {
				if _, err := db.Exec(stmt); err != nil {
					return err
				}
			}
			fmt.Fprintln(cmd.OutOrStdout(), "maintenance complete")
			return nil
		},
	}
}
