package python

import (
	"fmt"
	"os"
)

// warnf emits early (pre-logger) diagnostics to stderr. It is a variable so
// tests can capture warnings; stdout stays reserved for CLI output.
var warnf = func(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "codemap-python: "+format+"\n", args...)
}
