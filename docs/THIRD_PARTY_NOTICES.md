# Third-party notices

The design of the symbol, cross-reference, method-set and fuzzy-matching
components is inspired by the Go language server `gopls`, which is distributed
under the BSD-3-Clause license. No `gopls` source is imported (its index code
lives under `internal/` and cannot be used by external modules); the algorithms
are reimplemented. Copyright (c) 2009 The Go Authors. All rights reserved.

The following dependencies are used:

| Module | Version | License |
|---|---|---|
| modernc.org/sqlite | v1.58.0 | BSD-3-Clause |
| golang.org/x/tools | v0.53.0 | BSD-3-Clause |
| github.com/spf13/cobra | v1.10.2 | Apache-2.0 |
| github.com/spf13/pflag | v1.0.10 | BSD-3-Clause |
| github.com/spf13/viper | v1.21.0 | MIT |
| github.com/sourcegraph/scip (optional) | latest | Apache-2.0 |
| github.com/odvcencio/gotreesitter | v0.58.0 | MIT |
| gotreesitter Python grammar (bundled) | v0.58.0 | MIT |

License identification is a technical assessment and is not legal advice.
