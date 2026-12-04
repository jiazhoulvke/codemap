// Command codemap is the CLI entry point.
// Language plugins register themselves via blank imports.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/jiazhoulvke/codemap/internal/cmd"
	_ "github.com/jiazhoulvke/codemap/internal/languages/golang"
	_ "github.com/jiazhoulvke/codemap/internal/languages/php"
	_ "github.com/jiazhoulvke/codemap/internal/languages/python"
	_ "github.com/jiazhoulvke/codemap/internal/languages/typescript"
)

func main() {
	if err := cmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "codemap:", err)
		var exitErr *cmd.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		os.Exit(1)
	}
}
