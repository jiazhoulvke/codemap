// Command codemap-lsp is a lightweight, read-only LSP server backed by a
// pre-built codemap SQLite index.
package main

import (
	"fmt"
	"os"

	"github.com/jiazhoulvke/codemap/internal/lsp"
	"github.com/spf13/pflag"

	// Register language plugins so the index schema is understood.
	_ "github.com/jiazhoulvke/codemap/internal/languages/golang"
	_ "github.com/jiazhoulvke/codemap/internal/languages/php"
	_ "github.com/jiazhoulvke/codemap/internal/languages/python"
	_ "github.com/jiazhoulvke/codemap/internal/languages/typescript"
)

func main() {
	fs := pflag.NewFlagSet("codemap-lsp", pflag.ContinueOnError)
	lsp.RegisterFlags(fs)
	if err := fs.Parse(os.Args[1:]); err != nil {
		if err == pflag.ErrHelp {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	cfg, err := lsp.LoadConfig(fs)
	if err != nil {
		fmt.Fprintln(os.Stderr, "codemap-lsp:", err)
		os.Exit(1)
	}

	if err := lsp.Run(cfg, flagChanged(fs, "root"), flagChanged(fs, "index-path")); err != nil {
		fmt.Fprintln(os.Stderr, "codemap-lsp:", err)
		os.Exit(1)
	}
}

func flagChanged(fs *pflag.FlagSet, name string) bool {
	if f := fs.Lookup(name); f != nil {
		return f.Changed
	}
	return false
}
