package cmd

import (
	"fmt"

	"github.com/jiazhoulvke/codemap/internal/search"
	"github.com/spf13/cobra"
)

func newRefsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "refs <symbol>",
		Short: "Find references to a symbol",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(cmd.Flags())
			if err != nil {
				return err
			}
			idFlag, _ := cmd.Flags().GetString("id")
			pkgFlag, _ := cmd.Flags().GetString("pkg")
			outgoing, _ := cmd.Flags().GetBool("out")

			db, err := openReadOnly(cfg)
			if err != nil {
				return err
			}
			defer db.Close()

			id, err := search.ResolveSymbol(db, args[0], idFlag, pkgFlag)
			if err != nil {
				return resolveError(err)
			}
			refs, err := search.FindReferences(db, id, !outgoing)
			if err != nil {
				return err
			}
			if cfg.JSON {
				return writeJSON(cmd.OutOrStdout(), refs)
			}
			for _, r := range refs {
				marker := ""
				if r.External {
					marker = " (external)"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s:%d\t%s\t%s%s\n", r.FromSymbolID, r.File, r.Line, r.Kind, r.ToSymbolID, marker)
			}
			return nil
		},
	}
	cmd.Flags().String("id", "", "full symbol id")
	cmd.Flags().String("pkg", "", "narrow by package path")
	cmd.Flags().Bool("out", false, "show references emitted by the symbol")
	return cmd
}
