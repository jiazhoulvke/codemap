package cmd

import (
	"fmt"

	"github.com/jiazhoulvke/codemap/internal/search"
	"github.com/spf13/cobra"
)

func newImplsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "impls <interface>",
		Short: "Find implementations of an interface",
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
			implementations, err := search.FindImplementations(db, id)
			if err != nil {
				return err
			}
			if cfg.JSON {
				return writeJSON(cmd.OutOrStdout(), implementations)
			}
			for _, impl := range implementations {
				fmt.Fprintln(cmd.OutOrStdout(), impl)
			}
			return nil
		},
	}
	cmd.Flags().String("id", "", "full symbol id")
	cmd.Flags().String("pkg", "", "narrow by package path")
	return cmd
}
