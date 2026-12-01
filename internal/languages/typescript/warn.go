package typescript

import (
	"fmt"
	"os"
)

// warnf reports non-fatal indexing issues (currently to stderr). Tests may
// override it to capture warnings deterministically.
var warnf = func(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}
