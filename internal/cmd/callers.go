package cmd

import (
	"fmt"

	"github.com/jiazhoulvke/codemap/internal/search"
	"github.com/spf13/cobra"
)

func newCallersCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "callers <symbol>",
		Short: "Find static callers of a symbol",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(cmd.Flags())
			if err != nil {
				return err
			}
			idFlag, _ := cmd.Flags().GetString("id")
			pkgFlag, _ := cmd.Flags().GetString("pkg")

			db, err := openReadOnly(cfg)
			if err != nil {
				return err
			}
			defer db.Close()

			id, err := search.ResolveSymbol(db, args[0], idFlag, pkgFlag)
			if err != nil {
				return resolveError(err)
			}
			callers, err := search.FindCallers(db, id)
			if err != nil {
				return err
			}
			if cfg.JSON {
				return writeJSON(cmd.OutOrStdout(), callers)
			}
			for _, c := range callers {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s:%d\n", c.FromSymbolID, c.File, c.Line)
			}
			return nil
		},
	}
	cmd.Flags().String("id", "", "full symbol id")
	cmd.Flags().String("pkg", "", "narrow by package path")
	return cmd
}
