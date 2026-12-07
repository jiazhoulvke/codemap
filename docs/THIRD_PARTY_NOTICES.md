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
| github.com/scip-code/scip/bindings/go/scip (optional) | v0.10.0 | Apache-2.0 |
| github.com/odvcencio/gotreesitter | v0.58.0 | MIT |
| gotreesitter Python grammar (bundled) | v0.58.0 | MIT |

## Code adapted from volmgmt

`internal/incremental/usn/journal_windows.go` adapts the USN journal ioctl
format and record-parsing approach (`USN_RECORD_V2/V3`, `FSCTL_QUERY_USN_JOURNAL`,
`FSCTL_READ_USN_JOURNAL`) from `github.com/jimbertools/volmgmt/usn` (MIT License,
Copyright (c) 2018 Andrew J. Gagle), a fork of `github.com/gentlemanautomaton/volmgmt`.
The adapted code is reimplemented in this repository; the upstream module is
**not** a runtime dependency. Its MIT license text is reproduced below.

```
MIT License

Copyright (c) 2018 Andrew J. Gagle

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

License identification is a technical assessment and is not legal advice.
