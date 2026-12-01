package cmd

import (
	"fmt"
	"os"

	"github.com/jiazhoulvke/codemap/internal/export"
	"github.com/spf13/cobra"
)

func newExportSCIPCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "export-scip [output]",
		Short: "Export the index as a SCIP protobuf file",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(cmd.Flags())
			if err != nil {
				return err
			}
			db, err := openReadOnly(cfg)
			if err != nil {
				return err
			}
			defer db.Close()

			data, err := export.ExportSCIP(db, cfg.Root)
			if err != nil {
				return err
			}
			outPath := "index.scip"
			if len(args) == 1 {
				outPath = args[0]
			}
			if err := os.WriteFile(outPath, data, 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "wrote SCIP index: %s (%d bytes)\n", outPath, len(data))
			return nil
		},
	}
}
