# codemap-lsp 实现方案

> 文档状态：v7（基于对本仓库源码、依赖库与真实索引库的实证调研，2026-11-27）。
> 所有结论均标注证据来源；未验证项显式说明。
> v2 变更：新增 §6.6「启动时后台增量更新」及配套的风险、测试与阶段调整。

## 1. 背景与目标

现有 LSP（如 gopls）需要常驻进程、维护内存索引、响应 `didChange` 并实时类型检查，对"只浏览代码"的场景过重。

**目标**：基于 codemap 已有的预构建 SQLite 索引，实现一个**通用 LSP**：

- 服务名 `codemap-lsp`，入口 `cmd/codemap-lsp/main.go`。
- codemap 支持多少语言，LSP 就支持多少语言：查询层完全走语言无关的模型与 `internal/search`，不针对任何语言写分支。
- 所有语义查询基于 SQLite 数据库；**不在内存中保存索引**。
- 只提供浏览类能力（跳转、引用、实现、符号搜索等），不做实时分析。

## 2. 需求解读与边界

### 2.1 本期落地

| 能力 | LSP 方法 | 数据来源 |
|---|---|---|
| 初始化/关闭 | `initialize`、`initialized`、`shutdown`、`exit` | `metadata` 表 |
| 工作区符号搜索 | `workspace/symbol` | `symbols` + FTS5 双表 |
| 文件符号列表 | `textDocument/documentSymbol` | `symbols WHERE file=?` + `parent_id` |
| 跳转到定义 | `textDocument/definition` | `symbols` / `refs` 解析后定位 |
| 查找引用 | `textDocument/references` | `refs` 表 |
| 查找实现 | `textDocument/implementation` | `method_sets` 表 |
| 悬停提示 | `textDocument/hover` | `symbols.signature` |
| 调用关系（传入） | `callHierarchy/prepareCallHierarchy`、`callHierarchy/incomingCalls` | `refs` 表 |

### 2.2 明确不做（无数据支撑）

`textDocument/completion`、`signatureHelp`、`diagnostics`、`rename`、`formatting`、`codeAction`、`semanticTokens`、`foldingRange`。索引中没有补全候选、类型层级、诊断等信息，强行实现会返回误导性结果。

也不做文件监听（`didChange`/`didSave`）：LSP 不维护内存文档状态，也不在编辑期间实时重索引。但**启动时默认触发一次后台增量更新**（详见 §6.6）——这与"不做文件监听"不矛盾：前者是启动时的一次性动作，后者是持续的变更监听。

## 3. 关键调研结论（决定架构的约束）

### 3.1 LSP 框架：glsp

- gopls 的 `internal/protocol` 位于 `internal/` 下，**外部模块不可 import**（Go 规则）。
- `github.com/tliron/glsp v0.2.2`（Apache-2.0）**已实测可获取**：提供 LSP 3.16 全套消息类型、`protocol.Handler` 回调注册、`server.RunStdio()`。底层 `github.com/sourcegraph/jsonrpc2 v0.2.0` 也已实测可获取。
- 结论：采用 `glsp` 做协议层与 stdio server，自己只写 handler。
- 证据：`go get github.com/tliron/glsp@v0.2.2` 成功；模块含 `protocol_3_16/`（含 `Location`/`Range`/`Position`/`SymbolInformation`/`WorkspaceSymbolParams` 等）与 `server/`（`RunStdio`、`NewServer`）；`handler.go` 中 `InitializeFunc`、`WorkspaceSymbolFunc`、`TextDocumentDefinitionFunc`、`TextDocumentReferencesFunc`、`TextDocumentImplementationFunc`、`TextDocumentHoverFunc`、`TextDocumentDocumentSymbolFunc`、`CallHierarchyIncomingCallsFunc` 签名齐全。
- 备注：调研阶段为验证可用性执行过 `go get`，`go.mod`/`go.sum` 中已出现上述两个依赖（当前标记为 `// indirect`）；实现阶段改为直接依赖即可。

### 3.2 数据库可复用的查询 API（均已实现并测试）

| 需求 | 现成 API | 位置 |
|---|---|---|
| 子串/前缀搜索 | `search.SearchByFTS(db, query, caseSensitive, kind, limit)` | `internal/search/fts.go` |
| 模糊搜索 | `search.SearchFuzzy(...)` | `internal/search/rank.go` |
| 正则搜索 | `search.SearchByRegexp(...)` | `internal/search/regexp.go` |
| 符号解析（歧义） | `search.ResolveSymbol(db, input, id, pkg)` | `internal/search/resolve.go` |
| 引用 | `search.FindReferences(db, symbolID, incoming)` | `internal/search/refs.go` |
| 调用方 | `search.FindCallers(db, symbolID)` | `internal/search/refs.go` |
| 实现方 | `search.FindImplementations(db, ifaceID)` | `internal/search/impls.go` |
| 只读连接 | `storage.Open(indexPath, true)` | `internal/storage/db.go`（`mode=ro`，连接池 4） |

**这是语言无关性的根本保证**：这些函数只认 `symbol_id` 与通用模型字段，不认 Go AST。新增语言只要产出符合 `core.PackageIndex` 的数据，LSP 自动支持。

### 3.3 核心难题：光标位置 → 符号

**这是本方案最重要、也是最容易被忽略的问题。实测证据：**

| 数据 | 索引中的值 | 源码中的实际位置 |
|---|---|---|
| `symbols` 中 `GetUserById` | `line=182, col=1`（`func` 关键字） | 名称在第 21 列 |
| `refs` 中一次调用 | `line=39, col=19`（`userDao.` 的起始） | 方法名约在第 24 列 |

索引存的 `col` 是**声明/表达式起始**（`go/ast` 的 `node.Pos()`），不是标识符名称的起止；schema 只有 `end_line`，**没有 `end_col`**。因此不能直接用 LSP 光标的 `(line, character)` 去匹配 `col`。

可选方案：

| 方案 | 做法 | 评价 |
|---|---|---|
| A. 纯 DB 近似 | 按 `file+line` 取候选，用 `col` 与 `name` 长度估算范围 | 声明行会失败（光标在名称上，但 col 指向 `func`）。不可靠 |
| B. 源码辅助（**推荐 v1**） | 读取光标所在源文件行，用词法规则取出光标下的标识符，再以 `name+file+line` 查 SQLite | 语义查询仍 100% 走 SQLite；不保存索引到内存；无需改 schema；需源文件在运行时可读 |
| C. 扩展索引 | 给 `symbols`/`refs` 增加精确名称列（`name_col`/`name_end_col`），全量重建 | 最干净，纯 DB；但需 schema 迁移 + 用户重建索引，作为 P4 可选项 |

**v1 采用 B，并为源文件不可读时提供 A 的降级路径。** 需要在方案中明确：读取源码只是为了确定"光标落在哪个标识符上"，不属于索引查询，也不缓存到内存。

### 3.4 位置编码

- LSP 3.16 默认 `PositionEncoding` 为 UTF-16；codemap 存的是 `token.Position.Column`，即 **1-based 字节偏移**（UTF-8）。
- **v5 更正**：`capabilities.general.positionEncodings` 是**客户端**在 `initialize` 请求里声明的能力数组；**服务端**应在 `InitializeResult.capabilities.positionEncoding`（单数、字符串）回填所协商的编码。v4 把它写在响应里是错的。
- **协商策略（v5）**：读取客户端 `general.positionEncodings`，含 `"utf-8"` 则回 `"utf-8"`（Helix/Neovim 首选），否则回 `"utf-16"`（LSP 默认，兼容 vim-lsp/coc.nvim/ALE 等 UTF-16 假设的客户端）；不声明时按 UTF-16。详见 §6.8。
- 转换规则：DB 的 `col`（1-based UTF-8 字节）→ LSP `col-1`；编码为 utf-16 时需按源码行做 UTF-8 字节 → UTF-16 code unit 转换（Vim 生态与 Helix 兜底路径依赖此点）。
- 证据：`internal/export/scip.go` 已按 `UTF8CodeUnitOffsetFromLineStart` 处理同类问题；Helix `client.rs` 的 `offset_encoding()` 默认 Utf16；Neovim `client.offset_encoding`。

### 3.5 语言无关性的实现保证

- handler 中**禁止出现** `if lang == "go"` 之类的分支；语言只作为 `symbols.language` 字段原样透传。
- `initialize` 的 `documentSelector` 留空（匹配所有语言），不按扩展名过滤。
- `documentSymbol` 的 `kind` 由 `symbols.kind`（function/method/type/interface/struct/field/variable/constant）统一映射到 LSP `SymbolKind`，与语言无关。
- 新增语言无需改 LSP 任何代码。

### 3.6 索引数据现状（真实库实测，`dpo-one-backend` 副本）

- 58 包 / 2340 符号 / 14576 引用 / 152 文件。
- `metadata` 含 `plugin`、`go_version`、`build_tags`、`schema_version`、`index_started_at`、`index_deps`、`manifest_go.mod`；索引时 root 另存于 `indexed_root`（P3-05 新增，供 §6.6 Root 一致性校验）。
- 依赖库默认完整索引（标准库 + 三方模块），因此 `go:fmt#Println` 等外部符号现在有 `symbols` 行，`definition` 可正常跳转。只有用 `--no-index-deps` 建库时，外部符号才只在 `refs` 中出现 → 此时 `definition` 返回空，不伪造。

### 3.7 编辑器接入兼容性

方案采用**标准 LSP over stdio**，协议层天然与编辑器无关；但各编辑器注册外部 LSP 的机制不同，必须提供对应接入材料，不能假设"实现了 LSP 就自然可用"：

| 编辑器 | 能否仅用 settings 接入任意外部 stdio LSP | 接入方式 |
|---|---|---|
| VS Code | **不能**，安全设计上无对应 settings 键 | 必须提供 `vscode-languageclient` 薄扩展（约 40 行 TS），由扩展启动二进制 |
| Helix | **能**，内置 LSP 客户端 + `languages.toml` 纯配置（无需插件） | `[language-server.codemap]` + `[[language]].language-servers`（§13.2） |
| Neovim | **能**，内置 `vim.lsp`（0.5+，无需插件） | `vim.lsp.config/enable`（0.11+）或 `vim.lsp.start`（0.8+）（§13.2） |
| Vim（原版） | **无内置 LSP 客户端**，必须装第三方插件 | vim-lsp / coc.nvim / yegappan/lsp / ALE，均能纯配置注册 stdio 命令（§13.2） |
| Emacs | 能 | 内置 eglot 的 `eglot-server-programs` |
| Sublime Text | 能 | LSP 包的 `clients` 段 |


证据：VS Code 官方 Language Server Extension Guide；Helix 官方文档 languages.html；Neovim 官方 `:help lsp`；Vim 插件 vim-lsp / coc.nvim / yegappan/lsp 文档。各编辑器的具体配置见 §13。

### 3.8 编辑器协议行为矩阵（v5 调研，决定编码与同步策略）

| 编辑器 / 客户端 | 内置 LSP | 声明 `positionEncodings` | `didChange` 行为 | 对 codemap-lsp 的影响 |
|---|---|---|---|---|
| Helix | 是 | `["utf-8","utf-32","utf-16"]`（UTF-8 优先，自 23.03） | **无条件发增量**，不看 `textDocumentSync` | 必须 no-op 忽略 didChange；回 utf-8 是首选（§6.8） |
| Neovim | 是（0.5+） | 默认多编码，可用 caps 收紧 | 仅在服务器声明 `textDocumentSync.change` 时发 | 不声明 sync 即不收变更；回 utf-8 自然 |
| VS Code | 否（靠扩展） | 视客户端实现 | 依 `textDocumentSync` | documentSelector 用 `*`，容忍未知选项 |
| vim-lsp（Vim 8） | 否（插件） | 无协商声明 | 依 `textDocumentSync` | 按 UTF-32 码点发位置；回 utf-16 仍可能错位（CJK），需文档说明 |
| coc.nvim（Vim 8.1+，Node） | 否（插件） | 无 utf-8 配置项 | 依能力 | 偏 UTF-16，接受 utf-16 最稳 |
| yegappan/lsp（Vim 9.0.1629+） | 否（插件） | `["utf-32","utf-16","utf-8"]`，可 `forceOffsetEncoding` | 依能力 | 唯一明确支持 utf-8 的 Vim 插件 |
| Emacs eglot / Sublime LSP | 是/插件 | 视实现 | 依能力 | 回 utf-8/utf-16 均可，按协商 |

**统一对策**：codemap-lsp 服务端按客户端 `general.positionEncodings` 协商（§6.8）；对 `didChange`/`didSave` 一律 **no-op 忽略**（§7），因为查询只读磁盘索引、不维护内存文档。这样既满足 Helix 的无条件推送，也兼容 Neovim/Vim 的能力门控。

证据：Helix `helix-lsp/src/client.rs` 的 `offset_encoding()` + 源码 didChange 流；Neovim `vim/lsp.lua` changetracking（sync_kind 判定）；LSP spec issue #872（vim-lsp = UTF-32）；PR helix#5711（23.03 编码协商）。

## 4. 总体架构

```text
编辑器
  │ JSON-RPC 2.0 (stdio)
  ▼
cmd/codemap-lsp/main.go          入口：解析 --index-path/--root，启动 server
  ▼
internal/lsp/server.go           glsp Handler 注册 + 生命周期
internal/lsp/index.go            只读 *sql.DB（storage.Open(..., true)），配置读取
internal/lsp/resolve.go          光标 → 标识符 → symbol_id（源码辅助 + DB 查询）
internal/lsp/location.go         DB 行 → LSP Location/Range/SymbolInformation
internal/lsp/handlers_*.go       各类请求实现
  ▼
internal/search（现有，语言无关）  FTS / refs / impls / callers
  ▼
SQLite（只读，mode=ro）           codemap 预构建索引
```

**关键约束**：只有 `*sql.DB` 连接池存在（由 `database/sql` 管理），没有符号表、AST、类型信息的内存缓存。每次请求直接查 SQLite；SQLite 自身的 page cache 由驱动/OS 管理，不算应用内存索引。

## 5. 模块与文件

```text
cmd/codemap-lsp/
└── main.go                      仅入口（用户指定）
internal/lsp/
├── server.go                    glsp.NewServer + Handler 组装 + RunStdio
├── config.go                    --index-path / --root / initialize rootUri 推导
├── index.go                     storage.Open(readonly) + metadata 读取
├── resolve.go                   光标标识符提取 + 符号解析（§6.2）
├── location.go                  DB → LSP 位置/符号结构 + kind 映射 + 编码转换（§6.8）
├── handlers_workspace.go        initialize/shutdown/workspace/symbol
├── handlers_document.go         documentSymbol/hover/definition
├── handlers_navigation.go       references/implementation/callHierarchy
├── resolve_test.go              光标解析单测
└── integration_test.go          stdio 端到端测试
editors/
├── vscode/                      VS Code 薄扩展模板（§13.1）
│   ├── package.json
│   └── src/extension.ts
├── helix/languages.example.toml Helix 纯 TOML 配置示例（§13.2）
├── neovim/init.example.lua      Neovim 0.11+ 与 0.10 双版本配置（§13.2）
├── vim/vimrc.example.vim        Vim 插件（vim-lsp）配置示例（§13.2）
└── README.md                    各编辑器配置片段与兼容性表（§13）
```

为什么入口之外的代码放在 `internal/lsp/`：`cmd/codemap-lsp/main.go` 保持极简（用户只要求新建 main.go），逻辑落在内部包以便单测与复用。

## 6. 关键机制设计

### 6.1 启动与索引定位

优先级：

1. 命令行 `--index-path`（显式指定）。
2. `initialize` 的 `rootUri` / `workspaceFolders[0].uri` → 拼接默认 `.codemap/index.db`。
3. 都没有则报错退出，并写 LSP log（`window/logMessage`）。

`initialize` 阶段用 `storage.Open(path, true)` 打开只读连接；库不存在、库为空或 `schema_version` 不匹配时返回明确错误。**库为空不自动建索引**：`RunIndex` 在 `packageCount == 0` 时走 `fullIndex`（`internal/analyze/orchestrator.go:55`），冷 Go 缓存下首次编译依赖 export data 实测约 8.3 分钟，静默后台跑会让编辑器长时间卡顿且查询结果为空（详见 §6.6）。

### 6.2 光标 → symbol_id（核心算法）

输入：`TextDocumentPositionParams{TextDocument.URI, Position{line, character}}`。

1. **URI → 相对路径**：去掉 `file://` 前缀、URL 解码、转相对 `root` 的正斜杠路径；复用 `core.NormalizePath` 的规范化思路。
2. **取标识符**：读取该文件源码（按行读取，不缓存），在 `line` 行**先按 §6.8 协商的编码把客户端 `character` 转换为 UTF-8 字节偏移**（utf-8 时 `character` 即字节偏移；utf-16 时需读该行做 code unit → UTF-8 字节换算，依赖 P1-02 的转换函数），再按字节定位并向两侧扩展，取 `[A-Za-z0-9_]`（含 Unicode letter/digit）组成 token。
3. **查 DB**（按优先级）：
   - a. 定义处：若该行是声明行，查 `symbols WHERE file=? AND line=? AND name=?` → 得到 `symbol_id`（定义位置即当前位置）。
   - b. 引用处：查 `refs JOIN symbols ON refs.to_symbol_id=symbols.symbol_id`，条件 `refs.file=? AND refs.line=? AND symbols.name=?`，取 `to_symbol_id`。
   - c. 仍无结果：按该行所有 `refs` 的 `col` 取距离光标最近的一条，用其 `to_symbol_id` 降级。
4. 多候选时：返回第一个并按 `window/logMessage` 记录歧义；不改变符号 ID 方案。

**为什么需要读源码**：§3.3 证明索引没有标识符起止列；§6.8 证明 utf-16 客户端的 `character` 需按源码行换算为字节偏移。读源码只用于取 token 与编码换算，语义判断仍由 SQLite 完成，不缓存源码。

### 6.3 各 handler 与 SQL 映射

| LSP 方法 | 处理 |
|---|---|
| `workspace/symbol` | `params.Query` → `SearchByFTS`（默认）或 `SearchFuzzy`（空查询/含空格）；`limit` 取 `params.Limit`（默认 100）；`SymbolInformation{Name, Kind, Location}` |
| `textDocument/documentSymbol` | `SELECT ... FROM symbols WHERE file=? ORDER BY line`；按 `parent_id` 组装层级；`selectionRange` = 名称范围 |
| `textDocument/definition` | §6.2 解析 → `SELECT line,col,name FROM symbols WHERE symbol_id=?` → `Location`；外部符号返回空数组（与 §3.6、§6.5 一致） |
| `textDocument/references` | 解析 → `FindReferences(db, id, true)`；`params.Context.IncludeDeclaration` 为 false 时过滤 `role='definition'` |
| `textDocument/implementation` | 解析 → `FindImplementations(db, id)` → 逐个查符号位置 → `[]Location`；接口不存在时返回空 |
| `textDocument/hover` | 解析 → `symbols.signature` + `qualified` 组成 `MarkupContent`（Markdown） |
| `callHierarchy/prepareCallHierarchy` | 解析 → 构造 `CallHierarchyItem`，把 `symbol_id` 放进 `data` 字段（避免二次解析） |
| `callHierarchy/incomingCalls` | 从 `item.data` 取 `symbol_id` → `FindCallers` → `CallHierarchyIncomingCall{From, FromRanges}` |

### 6.4 kind 映射

`symbols.kind` → `protocol.SymbolKind`：

| codemap kind | LSP SymbolKind |
|---|---|
| function | Function |
| method | Method |
| type / struct / interface | Struct / Interface / Class |
| field | Field |
| variable | Variable |
| constant | Constant |

无需语言分支。

### 6.5 外部符号与空结果

- `refs` 中目标无 `symbols` 行 → `definition` 返回空数组，不猜测。
- `impls` 对非接口 ID → 返回空。
- 光标在空白/关键字/包别名上 → 返回空，不抛异常。

### 6.6 启动时后台增量更新（v2 新增）

**默认开启**，但在 `initialize` 完成、只读连接建立**之后**异步执行；语义是「启动时追平一次索引」，不是持续监听（§2.2 的 `didChange`/`didSave` 仍不做）。

**触发条件**（全部满足才执行）：

1. 索引库**已存在且 `packages` 非空**。库不存在/为空时按 §6.1 报错退出并提示先运行 `codemap index`——`RunIndex` 在 `packageCount == 0` 时走 `fullIndex`（`internal/analyze/orchestrator.go:55`），冷 Go 缓存下首次编译依赖 export data 实测约 8.3 分钟，后台静默跑会让编辑器长时间卡顿且查询结果为空。
2. 命令行未显式指定 `--auto-update=false`。
3. 写库目录可写；打开写连接失败则跳过本次，仅记 log，不阻断启动。

**配置一致性（关键陷阱）**：`RunIndex` 通过 `ConfigChanged` 比对 `tool_version`、`runtime.Version()`、`build_tags`、`index_deps`、`plugin`（`internal/analyze/orchestrator.go:21,64`）。LSP 必须复用 `config.Load` 读取与 CLI 同一份 `.codemap.yaml` / `CODEMAP_*`，**禁止自行构造零值 `config.Config`**，否则每次启动都会判定配置变化 → 触发全量重建并覆盖原索引配置。实际生效的 root / build_tags / index_deps 应写入 `window/logMessage`。

**Root 一致性**：`cfg.Root` 影响变更扫描、路径规范化与 manifest 记录。当前 `metadata` 表**未存 root**；LSP 从 `rootUri` 推导的路径若与索引时不同，会导致相对路径全部落空。P3 实施时需在 `metadata` 增加 `indexed_root` 并在更新前校验，不一致则跳过后台更新并 log 警告。

**并发与写锁**：写连接 `storage.Open(path, false)` 为单连接 + WAL + `busy_timeout=5000`；只读连接池 4 条但**当前未设 busy_timeout**（`internal/storage/db.go:15-38`）。WAL 下单条查询看到一致快照，不会读到半写状态；但跨请求可能跨越一次提交看到不同版本（浏览场景可接受）。需在 storage 层给只读连接补 `PRAGMA busy_timeout=5000`。`PrunePackages → WritePackages → RecordManifests → writeConfigMeta` 不在同一事务，用户手动 `codemap index` 与后台更新并发有写坏风险 → 更新前加单实例写锁（文件锁或 SQLite 锁表），获取不到就跳过本次。

**生命周期**：goroutine 绑定 `context.WithCancel()`；`shutdown` 时 cancel 并带超时等待，避免进程退出时仍在写库留下 WAL/SHM 或半更新状态。注意 `RunIndex` 虽接收 ctx，但底层 `packages.Load` 不检查 ctx，取消不会立即生效，等待超时后应放弃等待。

**通知**：更新开始、成功、失败都发 `window/logMessage`；**失败不阻断查询**，继续使用旧索引。

### 6.6.1 工作区持续监听（v8 新增，默认开启）

在 §6.6 的一次性 auto-update **完成之后**，LSP 默认启动常驻文件监听（`internal/monitor`，Windows 走 `ReadDirectoryChangesW`，见 `docs/MONITOR.md`）：

- **默认开启**，`--monitor=false` 或 `CODEMAP_MONITOR=false` 关闭；`--debounce`/`CODEMAP_DEBOUNCE` 配置静默期（默认 3 秒）。
- `--root`/`--index-path` 由 `initialize` 的 `rootUri` 推导后传入 monitor，与查询使用同一份索引。
- **并发安全**：monitor 等待 auto-update 完成后才启动；每次更新复用 §6.6 的 `verifyConfig` 配置校验与 `acquireWriteLock` 文件锁，因此不会与启动更新或用户手动 `codemap index` 并发写库；校验失败只记 log 并跳过。
- **生命周期**：独立 `context.WithCancel()`；`shutdown` 时先 cancel monitor 并等待最多 3 秒，再 cancel auto-update。
- 文件事件过滤、防抖合并、溢出回退全量等语义与 CLI `codemap monitor` 完全一致（复用同一 `monitor.Run`）。

### 6.7 stdio 通道与启动约束（v3 新增）

为兼容所有 LSP 客户端，必须满足：

1. **stdout 纯净**：stdout 只允许 LSP JSON-RPC 帧（`Content-Length` 分帧）；任何 `fmt.Println`/调试输出都会破坏会话。启动、配置、更新日志一律走 stderr 或 `window/logMessage`（§6.6）。验证方法：启动后读取 stdout 前若干字节，必须是 `Content-Length: ` 开头。
2. **传输方式固定 stdio**：不实现 TCP/WebSocket（§12 第 3 项据此收口）；入口默认 stdio，不提供额外传输参数。
3. **绝对路径可用**：VS Code 等编辑器可能在非 shell 环境启动进程，`--index-path` 与二进制路径应支持绝对路径；文档统一使用绝对路径示例。
5. **languageId 无关**：`documentSelector` 留空（§3.5），由客户端决定 languageId，同一二进制可服务任意语言，无需为 VS Code 的 `contributes.languages` 逐语言声明。

### 6.8 位置编码协商机制（v5 新增）

**背景**：DB 的 `symbols.col`/`refs.col` 是 UTF-8 **字节**偏移（`go/token.Position.Column`）；而 LSP 客户端的 `character` 编码各异（§3.8）。服务端必须按客户端能力协商，不能固定一种：

1. 读取 `initialize` 请求的 `capabilities.general.positionEncodings`（字符串数组，按客户端偏好排序）。
2. 选择规则：含 `"utf-8"` → 回 `"utf-8"`（Helix/Neovim 可）；否则 → 回 `"utf-16"`（LSP 默认，兼容 vim-lsp/coc.nvim/ALE 与 Helix 兜底）。
3. 在 `InitializeResult.capabilities.positionEncoding` 回填所选值（**单数字符串**，不是 general 数组）。
4. 位置输出按所选编码转换：
   - utf-8：`character = col-1`（字节）。
   - utf-16：读取源码行，把 `col-1` 之前的 UTF-8 字节序列转换为 UTF-16 code unit 数（中文/emoji 会放大）。读取源码仅用于换算，不缓存，符合 §3.3 的"源码辅助"定位。
5. 光标输入解析（§6.2）同理反向转换：客户端 character → 该行 UTF-8 字节偏移 → 匹配 DB。
6. 单元测试必须覆盖：ASCII、CJK 汉字、emoji（代理对）在两种编码下的往返一致性。

> 注意：Helix 自 23.03 起按协商编码换算（此前硬编码 utf-8 曾错位，PR #5711）；vim-lsp 发 UTF-32 码点，即使回 utf-16 在 CJK 行仍可能错位——这是插件侧限制，文档在 §13.2 标注。

## 7. 不支持的 LSP 能力（首期）

| 能力 | 原因 |
|---|---|
| completion / signatureHelp | 索引无补全候选与重载排序数据 |
| diagnostics | 索引只记 `ill_typed` 布尔值，无诊断位置与消息 |
| rename | 需写回源码，且需精确 token 范围（索引无 `end_col`） |
| formatting / codeAction / semanticTokens | 与预构建索引无关 |

客户端**请求**（request，带 id、期待响应）上表中的方法时，返回"方法不支持"的标准 JSON-RPC 错误码（-32601），不要返回空结果假装成功。

**didChange / didSave 通知的 no-op 策略（v5 新增，v6 更正）**：`didChange`/`didSave`/`didOpen`/`didClose` 是客户端推送的**通知**（notification，无 id、不期待响应），**不属于**上表的 -32601 范围——对通知返回错误没有意义。Helix 无条件发送增量 `didChange`（不看 `textDocumentSync`，§3.8），Neovim/Vim 依能力门控发送。codemap-lsp **不声明 `textDocumentSync`**，并在收到这些通知时**直接 no-op 忽略**（不报错、不写库、不更新任何状态）。语义：查询始终基于磁盘上已索引的源码；用户未保存的编辑不会反映到跳转结果——这是"浏览型、非实时"的明确边界，需在 README 与 §9 标注。

## 8. 测试策略

| 层级 | 内容 |
|---|---|
| 单元 | `resolve.go`：各种光标位置（声明名、调用名、接收者、空白、UTF-8 多字节）→ 期望 `symbol_id`；`location.go`：kind 映射、1-based→0-based 转换；编码转换（§6.8）：ASCII/CJK/emoji 在 utf-8 与 utf-16 下往返一致 |
| 集成 | 启动 `codemap-lsp`，通过 stdio 发送 JSON-RPC：`initialize` → `initialized` → `workspace/symbol` → `documentSymbol` → `definition` → `references` → `implementation` → `hover` → `callHierarchy` → `shutdown` → `exit`，断言响应 |
| 一致性 | 同一符号的 LSP 结果与 `codemap` CLI 结果对比；已有 gopls 交叉验证基线（references 6/6、impls 2/16/1）可直接复用 |
| 性能 | 单次请求查询次数 ≤3；无内存索引增长（连续 1000 次请求后 RSS 稳定） |
| 边界 | 索引不存在、schema 不匹配、外部符号、歧义符号、文件不可读 |
| 后台更新（§6.6） | 空库不自动建索引；配置/Root 与 CLI 不一致时不触发全量；`--auto-update=false` 生效；更新期间查询不报错；写锁竞争时跳过；`shutdown` 取消 goroutine 后进程干净退出 |
| stdio 通道（§6.7） | stdout 前若干字节为 `Content-Length:`；注入调试输出后立即失败；日志走 stderr/logMessage |
| 编辑器接入（§13） | VS Code 薄扩展、Helix TOML、Neovim 0.11+/0.10 双版本、Vim 插件（至少一个）、Emacs/Sublime 片段均能握手；配置示例可解析 |
| 编码协商（§6.8） | Helix/Neovim 回 utf-8、vim-lsp/coc 回 utf-16；CJK/emoji 行位置往返一致 |
| 文档同步 no-op（§7） | 注入 didChange/didSave/didOpen 通知，断言无报错、无写库、后续查询结果不变 |

测试库使用 `testdata/fixture`（31 包）与真实副本 `d:/tmp/dpo-one-backend`（58 包，已构建索引）。

## 9. 风险与对策

| 风险 | 影响 | 对策 |
|---|---|---|
| 索引位置无 `end_col`（§3.3） | 光标解析不准 | v1 源码辅助 + DB 降级；P4 可选扩展 schema 存精确 token 范围 |
| 索引陈旧 | 跳转结果过期 | 启动时后台增量（§6.6）+ `window/logMessage` 提示；不假装实时，失败时继续用旧索引 |
| 后台更新配置不一致 | 每次启动触发全量重建，覆盖原索引配置 | 复用 `config.Load` 同一份配置；更新前比对 metadata 中的 tool/go/build_tags/index_deps/root，不一致则跳过并 log |
| 空库冷启动 | 后台全量 8.3 分钟，编辑器卡顿且查询为空 | 库为空不自动建索引，按 §6.1 拒绝启动并提示 |
| 只读连接无 busy_timeout | 写库 checkpoint 期间读请求立即 `SQLITE_BUSY` 失败 | storage 层给只读连接补 `PRAGMA busy_timeout=5000` |
| 并发写竞争 | 手动 `codemap index` 与后台更新并发，可能写坏索引 | 加单实例写锁（文件锁或 SQLite 锁表），获取不到跳过本次 |
| 源文件不可读（编辑器打开未保存内容） | 取不到 token | 降级到按行最近 `col`；返回空而非错误 |
| 未保存编辑导致定位偏差（v5） | Helix 无条件推送 didChange，但查询基于磁盘索引 → 用户看到的位置与跳转不一致 | didChange/didSave no-op 忽略（§7）；文档明确"基于磁盘已索引源码、非实时" |
| 语言无关性被破坏 | 新语言不可用 | code review 检查：handler 不得依赖 `language` 字段做逻辑分支 |
| 大结果集 | 响应慢/内存 | `workspace/symbol` 强制 limit；`references` 按文件数限制 |
| glsp 为早期版本 | 协议覆盖有限 | 只实现浏览类方法（3.16 已覆盖）；锁定 v0.2.2 |
| 外部符号无定义 | definition 空结果 | 明确语义，不伪造 Location |
| UTF-16/UTF-8 混淆 | 位置偏移 | 按 §6.8 协商：含 utf-8 回 utf-8，否则回 utf-16；往返测试覆盖 ASCII/CJK/emoji |
| vim-lsp/coc 按 UTF-32/UTF-16 计算（v5） | CJK 行即使回 utf-16 仍可能错位 | 属插件侧限制；文档标注并用 ASCII 标识符验证；优先 yegappan/lsp（Vim 9.0.1629+ 支持 utf-8） |
| stdout 被调试输出污染 | 所有编辑器连接立即断开 | stdout 只输出 LSP 帧；日志走 stderr/logMessage；加启动字节断言（§6.7） |
| VS Code 无 settings 接入通道 | 用户无法在 VS Code 使用 | 随仓库提供最小薄扩展模板（§13.1），不依赖通用客户端扩展 |

## 10. 分阶段计划

| 阶段 | 交付 | 验收 |
|---|---|---|
| P0 | `cmd/codemap-lsp/main.go` + `internal/lsp` 骨架；glsp 接入；`initialize`/`shutdown`/`exit`；只读 DB 打开与 metadata 校验；stdio 通道纯净性（§6.7） | 客户端能完成握手与优雅退出；stdout 首帧断言通过；`go build ./...` 通过 |
| P1 | `workspace/symbol`、`documentSymbol`、`hover`、`definition`；光标解析（§6.2）；位置编码协商与转换（§6.8） | 集成测试响应符合 LSP 规范；ASCII/CJK/emoji 在 utf-8/utf-16 下往返一致 |
| P2 | `references`、`implementation`、`callHierarchy` 两个方法；didChange/didSave/didOpen no-op（§7）；Helix 接入验证（§13.2） | 与 codemap CLI 及 gopls 基线结果一致；Helix TOML 可跳转且不因 didChange 报错 |
| P3 | 边界处理（外部符号、歧义、陈旧索引、文件不可读）；启动时后台增量（§6.6，含配置/Root 校验、写锁、生命周期、只读连接 busy_timeout）；性能与无内存索引验证；VS Code 薄扩展模板（§13.1） | §8 全部测试通过；后台更新期间查询不报错、退出无残留；VS Code 扩展开发宿主可握手 |
| P4（可选） | schema 扩展精确 token 范围，去掉源码依赖；Neovim 双版本 / Vim 插件 / Emacs / Sublime / Helix 配置片段（§13.2）；README 与 CI 更新 | 纯 DB 光标解析；向后兼容旧库；各编辑器配置片段可用 |

## 11. 验收标准（总）

1. `codemap-lsp` 通过 stdio 与任意 LSP 客户端完成握手，声明仅浏览类能力。
2. 对 `testdata/fixture` 与真实库，§2.1 中 8 类查询均返回符合 LSP 3.16 结构的结果。
3. 查询层无任何语言特化分支；新增语言无需改 LSP 代码。
4. 进程内不保存索引结构；所有语义答案来自 SQLite。
5. 与 `codemap` CLI / gopls 的交叉验证结果一致。
6. `gofmt` / `go vet` / `go build` / `go test ./...` 全绿。
7. 启动时后台增量（§6.6）在配置一致时生效、失败不阻断查询、`--auto-update=false` 可关闭；写库不引入内存索引，仍满足第 4 条。
8. 同一二进制可在 VS Code（薄扩展）、Helix、Neovim 完成握手与查询；Vim 至少一个插件可握手；stdout 无 LSP 帧以外输出（§6.7、§13）。
9. 位置编码按客户端协商（§6.8），多字节标识符（CJK/emoji）位置往返一致；didChange/didSave 通知 no-op 忽略且不影响查询（§7）。

## 12. 待确认事项

1. **是否接受"读取源文件确定光标 token"**（§3.3 方案 B）。若要求绝对纯 DB，则需先做 P4 的 schema 扩展并全量重建索引。
2. **默认索引路径**：建议 `.codemap/index.db`（与 CLI 一致）；是否支持多 workspace folder，首期建议单根。
3. **传输方式**：已确认固定 stdio（§6.7）——VS Code、Helix、Neovim、Vim 插件、Emacs、Sublime 均以 stdio 为默认或唯一通道，无需 TCP/WebSocket。
4. **是否默认开启启动时后台增量更新**（§6.6）：建议默认开启，保留 `--auto-update=false` 关闭开关；若要求 LSP 进程绝不写库，需在 P3 前确认，届时应改为纯只读 + 文档提示手动 `codemap index`。

以上事项不影响 P0 启动；第 1、2 点应在 P1 前确认，第 4 点在 P3 前确认；第 3 点已确认固定 stdio。

---

## 13. 编辑器集成配置

同一 `codemap-lsp` 二进制服务所有编辑器；差异只在"如何启动这个进程"。以下路径均须替换为实际绝对路径（Windows 用正斜杠或转义反斜杠）。

### 13.1 VS Code（必须薄扩展）

VS Code core 不提供"从 settings 启动任意 stdio LSP"的通道（安全边界），必须提供扩展。随仓库提供 `editors/vscode/` 最小模板：

- `package.json`：`engines.vscode: ^1.90.0`、`dependencies: { "vscode-languageclient": "^9.0.1" }`；配置项 `codemap.languageServer.path`（默认 `codemap-lsp`）与 `codemap.languageServer.arguments`；**不声明 `contributes.languages`**（本方案 languageId 无关，见 §3.5）。
- `src/extension.ts`（约 40 行）：
  1. `ServerOptions = { command, args, transport: TransportKind.stdio, options: { cwd: workspaceFolders[0].uri.fsPath } }`——外部二进制必须用 `command` 形式，不能用 `module`（那是给 Node server 用的）。
  2. `LanguageClientOptions.documentSelector` 用 `{ scheme: 'file', language: '*' }` 统一匹配所有语言（若需收窄可列出具体 languageId）。
  3. `client.start()` 不阻塞 `activate`；`deactivate` 中 `client.stop()`。
- 工作区设置：`.vscode/settings.json` 中 `codemap.languageServer.path` 填绝对路径。
- 排障：F5 启动扩展开发宿主；Output → 扩展输出通道看日志。
- 不推荐依赖社区通用 LSP 客户端扩展做团队分发（documentSelector、服务器路径、日志均不可控）。

### 13.2 Helix / Neovim / Vim（调研）

#### Helix（内置 LSP，纯 TOML，最简单）

`~/.config/helix/languages.toml`（或项目内 `.helix/languages.toml`）：

```toml
[language-server.codemap]
command = "/abs/path/codemap-lsp"   # 文档要求二进制在 $PATH，绝对路径最稳
args = []

[[language]]
name = "go"
roots = ["go.mod", ".git"]          # 决定 workspace root → rootUri
language-servers = ["codemap", "gopls"]
```

- 用 `only-features`/`except-features` 精确分工，让 codemap 只处理浏览类、gopls 处理补全/诊断：
  ```toml
  language-servers = [
    { name = "codemap", only-features = ["goto-definition","goto-reference","goto-implementation","document-symbols","workspace-symbols","hover"] },
    "gopls",
  ]
  ```
- **编码**：Helix 声明 `positionEncodings = ["utf-8","utf-32","utf-16"]`，codemap 回 utf-8 即按 UTF-8 字节换算（§6.8）。
- **同步**：Helix 无条件发增量 `didChange`，codemap no-op 忽略（§7）。
- `config = {}` 是 `initializationOptions`；`environment = { KEY = "v" }` 注入环境变量；`timeout` 默认 20 秒。
- 排障：`hx -v <file>` / `:log-open` 看 initialize 协商；`hx --health go` 看服务器状态。

#### Neovim（内置 vim.lsp，0.5+，无需插件）

0.11+（当前稳定 0.12）：

```lua
vim.lsp.config('codemap', {
  cmd = { '/abs/path/codemap-lsp' },
  filetypes = { 'go' },
  root_markers = { 'go.mod', '.git' },   -- 找不到 root 不启动，除非 workspace_required=false
})
vim.lsp.enable('codemap')
```

0.10 及更早（无 `vim.lsp.config`，需 autocmd）：

```lua
vim.api.nvim_create_autocmd('FileType', {
  pattern = 'go',
  callback = function(args)
    vim.lsp.start({
      name = 'codemap',
      cmd = { '/abs/path/codemap-lsp' },
      root_dir = vim.fs.root(args.buf, { '.git', 'go.mod' }),  -- 0.10+；更早用 vim.fs.find
    })
  end,
})
```

- `cmd` 原样执行，不查找 `node_modules/.bin`，用绝对路径。
- 本方案不声明 `textDocumentSync` → Neovim 不发 `didChange`（§3.8）；即便配置，也 no-op 忽略。
- `positionEncoding` 协商：Neovim 内部 UTF-8 字节，回 utf-8 最自然。
- 排障：`:checkhealth vim.lsp`（0.11+）、`:LspLog`、`=vim.lsp.get_clients()[1].offset_encoding`。

#### Vim（原版，无内置 LSP，必须装插件）

Vim 核心**没有** LSP 客户端（9.1 的 virtual text 只是底层零件，不是客户端）。各插件均能纯配置注册 stdio 命令：

| 插件 | 最低版本 | 配置方式 | 编码兼容性 |
|---|---|---|---|
| vim-lsp | Vim 8.0 | `.vimrc` 里 `lsp#register_server({...})` | 按 UTF-32 码点发位置；CJK 行可能错位（LSP #872） |
| coc.nvim | Vim 8.1.1719 + Node 14.14 | `coc-settings.json` 的 `"languageserver"` 段 | 偏 UTF-16，无 utf-8 切换项 |
| yegappan/lsp | Vim 9.0.1629+ | `.vimrc` 里 `LspAddServer([#{...}])` | 唯一明确协商 utf-8，可 `forceOffsetEncoding` |
| ALE | Vim 8 +job/+channel/+timers | `ale#linter#Define()`，功能面最窄 | 无协商，按 UTF-16 假设 |

vim-lsp 示例（纯 vimrc）：

```vim
au User lsp_setup call lsp#register_server({
      \ 'name': 'codemap',
      \ 'cmd': {server_info->['/abs/path/codemap-lsp']},
      \ 'allowlist': ['go'],
      \ })
```

**Vim 兼容性结论**：可用，但除 yegappan/lsp 外无法保证 CJK/emoji 行的列精度；本方案回 utf-16 是 vim-lsp/coc/ALE 的最稳选择，仍建议在这些插件下用 ASCII 标识符验证。

#### 其他

Emacs（内置 eglot，29+）：

```elisp
(add-to-list 'eglot-server-programs
             '(go-mode . ("/abs/path/codemap-lsp")))
```

Sublime Text（LSP 包）：

```jsonc
{
  "clients": {
    "codemap": {
      "enabled": true,
      "command": ["/abs/path/codemap-lsp"],
      "selector": "source.go",
      "schemes": ["file"]
    }
  }
}
```

### 13.3 跨编辑器验收清单

- [ ] 启动后 stdout 首帧为 `Content-Length:`，无其他输出（§6.7）
- [ ] VS Code / Helix / Neovim 均完成 `initialize` 握手；Vim 至少一个插件完成握手
- [ ] `workspace/symbol` 在各客户端均返回结果
- [ ] `definition` 光标解析在各客户端的 languageId 下均正确
- [ ] 编码协商：Helix/Neovim 回 utf-8、vim-lsp/coc 回 utf-16，ASCII/CJK/emoji 位置往返一致（§6.8）
- [ ] Helix 无条件 `didChange` 推送被 no-op 忽略，不报错、不改库（§7）
- [ ] 未保存 buffer 的编辑不影响查询（定位基于磁盘索引，§7）
- [ ] 后台更新期间客户端不报错（§6.6）
- [ ] 编辑器关闭后进程退出、无 WAL/SHM 残留
