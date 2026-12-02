package php

import (
	"fmt"
	"os"
)

// warnf emits early (pre-logger) diagnostics to stderr. It is a variable so
// tests can capture warnings; stdout stays reserved for CLI output.
var warnf = func(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "codemap-php: "+format+"\n", args...)
}
