package cmd

import (
	"fmt"

	"github.com/jiazhoulvke/codemap/internal/core"
	"github.com/jiazhoulvke/codemap/internal/search"
	"github.com/spf13/cobra"
)

func newSearchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "search <query>",
		Short: "Search symbols (substring/fuzzy/regex)",
		Args:  cobra.ExactArgs(1),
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

			var symbols []core.Symbol
			switch {
			case cfg.Regex && cfg.Fuzzy:
				return fmt.Errorf("--regex and --fuzzy are mutually exclusive")
			case cfg.Regex:
				symbols, err = search.SearchByRegexp(db, args[0], cfg.CaseSensitive, cfg.Kind, cfg.Limit)
			case cfg.Fuzzy:
				symbols, err = search.SearchFuzzy(db, args[0], cfg.CaseSensitive, cfg.Kind, cfg.Limit)
			default:
				symbols, err = search.SearchByFTS(db, args[0], cfg.CaseSensitive, cfg.Kind, cfg.Limit)
			}
			if err != nil {
				return err
			}
			if cfg.JSON {
				return writeJSON(cmd.OutOrStdout(), symbols)
			}
			for _, s := range symbols {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s:%d\n", s.ID, s.Kind, s.File, s.Line)
			}
			return nil
		},
	}
}
