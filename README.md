# codemap

> 预构建式语义代码索引工具：把代码库的语义信息离线写入 SQLite，查询时只读数据库，无需常驻 LSP、无需实时全量索引。

第一期支持 Go，但核心模型、索引格式与插件契约均与语言无关，新增语言只需添加一个插件。

## 目录

- [特性](#特性)
- [快速开始](#快速开始)
- [使用示例](#使用示例)
- [命令参考](#命令参考)
- [符号 ID](#符号-id)
- [工作原理](#工作原理)
- [项目结构](#项目结构)
- [新增语言](#新增语言)
- [codemap-lsp](#codemap-lsp)
- [性能](#性能)
- [局限](#局限)
- [文档](#文档)
- [开发与贡献](#开发与贡献)
- [许可证](#许可证)

## 特性

- **预构建索引，查询零类型检查**——索引阶段一次性完成加载与类型检查，之后所有查询只读 SQLite。
- **增量索引**——记录索引水位，仅扫描并索引变更文件所影响的包；导出摘要不变时剪掉 importer。
- **符号搜索**——支持子串、模糊（fzf 风格打分）、正则三种模式，大小写敏感可切换。
- **调用关系**——查找引用方、静态调用方（按外层函数分组）、接口实现方（含指针接收者）。
- **通用索引格式**——语言无关的数据模型与 schema；可选导出 SCIP protobuf 与主流工具互通。
- **插件化**——编译期注册表，新增语言无需改动核心、存储与查询层。
- **纯 Go 依赖**——`modernc.org/sqlite`，不需要 cgo；单二进制分发。

## 快速开始

### 环境要求

- Go 1.27 及以上
- 无需 cgo、无需外部数据库服务

### 安装

```bash
git clone <your-repo-url>
cd codemap
go build -o codemap ./cmd/codemap
```

或直接安装到 `$GOPATH/bin`：

```bash
go install ./cmd/codemap
```

### 三步上手

```bash
# 1. 建立索引（首次全量，之后再次执行即为增量）
codemap index ./path/to/repo

# 2. 搜索符号
codemap search getUserName

# 3. 查看引用与调用方
codemap refs go:example.com/p#New
codemap callers go:example.com/p#New
```

## 使用示例

### 索引

```bash
# 首次全量索引；数据库默认写到 .codemap/index.db
codemap index ./repo

# 再次执行：自动检测变更，仅重索引受影响的包
codemap index ./repo

# 强制全量重建
codemap index ./repo --full

# 指定索引库路径、并行抽取（0=自动，上限 4）
codemap index ./repo --index-path /tmp/my.db --jobs=4

# 使用 build tags
codemap index ./repo --build-tags=integration

# 默认会索引依赖闭包（标准库 + 三方模块），可查到 fmt.Println 等外部符号
codemap index ./repo

# 只索引工作区自身的包，跳过依赖
codemap index ./repo --no-index-deps
```

### 自动更新索引（monitor）

```bash
# 常驻监听仓库，代码变更后自动增量更新（默认 3 秒防抖）
codemap monitor ./repo

# 自定义防抖时间
codemap monitor ./repo --debounce 5s
```

Windows 下 monitor 基于 `ReadDirectoryChangesW`（`bWatchSubtree=TRUE`，单句柄递归监听整棵目录树），无需管理员权限；Linux/macOS 用 fsnotify 的对应后端。只处理 `.go`/`go.mod`/`go.sum`/`go.work` 变更，忽略 `.codemap`/`.git`/`vendor`/`.worktrees` 等目录。若监听缓冲区溢出导致事件丢失，会自动回退为全量重建。按 Ctrl+C 退出。详见 `docs/MONITOR.md`。

### 符号搜索

```bash
# 子串搜索：≥3 字符走 trigram；1-2 字符走 unicode61 辅助表
codemap search getUserName
codemap search io

# 大小写敏感
codemap search Get --case-sensitive

# 模糊匹配（fzf 风格打分）
codemap search gunm --fuzzy

# 正则（Go RE2 语法）
codemap search '^GetUser' --regex

# 按种类过滤、限制条数、JSON 输出
codemap search GetUser --kind=method --limit=20 --json
```

`--fuzzy` 与 `--regex` 互斥，同时指定会报错。

### 调用关系

```bash
# 查找符号的引用（含定义）
codemap refs go:example.com/p#New

# 查找该符号发出了哪些引用
codemap refs go:example.com/p#New --out

# 查找静态调用方（按外层函数去重分组）
codemap callers go:example.com/p#New

# 查找接口的实现方
codemap impls go:example.com/p#Greeter
```

符号参数接受完整 ID 或名称（如 `New`、`pkg.New`、`Type.Method`）。命中多个时命令会列出候选并返回退出码 2，请用 `--id` 或 `--pkg` 收窄：

```bash
codemap refs New --pkg=internal/dao
codemap callers New --id=go:example.com/p#Type.New
```

### 状态与维护

```bash
# 查看索引统计（库不存在时自动创建空库）
codemap status
codemap status --json

# 合并 FTS 索引并做一致性校验
codemap maintenance

# 导出 SCIP protobuf
codemap export-scip index.scip
```

### 配置与退出码

配置优先级：`命令行 flag` > `环境变量 CODEMAP_*` > `.codemap.yaml` > `默认值`。

退出码：`0` 成功；`1` 错误；`2` 未找到或歧义。

所有查询命令均支持 `--json`，便于脚本与 AI 工具调用。

## 命令参考

| 命令 | 说明 |
|---|---|
| `codemap index [path]` | 建立或更新索引（增量/全量） |
| `codemap monitor [path]` | 常驻监听代码变更并自动增量更新索引（详见 `docs/MONITOR.md`） |
| `codemap status` | 显示索引状态，必要时创建空库 |
| `codemap search <query>` | 符号搜索（子串/模糊/正则） |
| `codemap refs <symbol>` | 查找符号的引用 |
| `codemap callers <symbol>` | 查找符号的静态调用方 |
| `codemap impls <interface>` | 查找接口的实现方 |
| `codemap maintenance` | 合并 FTS 索引并校验完整性 |
| `codemap export-scip [output]` | 导出 SCIP protobuf |

常用参数：

| 参数 | 适用命令 | 说明 |
|---|---|---|
| `--index-path` | 全部 | 索引数据库路径，默认 `<root>/.codemap/index.db`（`index`/`monitor` 命令会锚定到被索引项目的根目录；查询命令默认相对当前目录）。显式指定可覆盖。数据库与 `-wal`/`-shm`/锁文件都在 `.codemap/` 目录内 |
| `--debounce` | monitor | 文件变更后的静默期，默认 3 秒；窗口内的多次变更合并为一次增量更新 |
| `--root` | 全部 | 工作区根目录，默认 `.` |
| `--full` | index | 强制全量重建并清除幽灵条目 |
| `--jobs` | index | 并行抽取 worker 数，`0` 为自动（上限 4） |
| `--build-tags` | index | 构建标签，逗号分隔 |
| `--no-index-deps` | index | 跳过依赖索引（默认会索引标准库 + 三方依赖的完整闭包）；`--index-deps=true` 可显式开启 |
| `--dep-depth` | index | 依赖索引的最大 import 层数，默认 10（工作区包为第 0 层；`0` 表示只索引工作区包；用 `--no-index-deps` 彻底关闭依赖索引） |
| `--case-sensitive` | search | 区分大小写 |
| `--fuzzy` / `--regex` | search | 模糊 / 正则模式（互斥） |
| `--kind` / `--limit` | search | 按符号种类过滤 / 限制结果条数 |
| `--id` / `--pkg` | refs/callers/impls | 用完整 ID 或包名收窄符号 |
| `--out` | refs | 查询该符号发出的引用 |
| `--json` | 查询命令 | 结构化输出 |

完整帮助：`codemap <command> --help`。

## 符号 ID

采用基于名字的稳定 ID，跨编辑与增量更新稳定：

| 对象 | 格式 | 示例 |
|---|---|---|
| 包级对象（含未导出函数/变量/常量） | `<lang>:<pkgpath>#<Name>` | `go:example.com/p#helper` |
| 方法 / 字段 | `<lang>:<pkgpath>#<Type>.<Member>` | `go:example.com/p#Foo.Bar` |

不使用 gopls 的 `objectpath` 作为主键：它是位置编码（如 `Foo.M0`），编辑后会移位，且拒绝未导出的包级 func/var/const。

## 工作原理

```text
源文件
  → 变更检测（mtime+size 快路径 → SHA-256 确认 → 高水位）
  → 受影响包集合（按包粒度，定向加载）
  → packages.Load + go/types（单次加载，无 NeedDeps）
  → 插件逐包产出中立模型（符号/引用/方法集/摘要）
  → SQLite 事务写入（FTS 触发器自动同步）
  → 更新水位
```

查询路径：

```text
命令 → 符号解析（歧义处理）→ 只读 SQLite → Go 侧过滤/打分 → 文本或 --json
```

关键设计：

- **方法集**同时收录值接收者与指针接收者方法，用于精确判定接口实现。
- **引用**记录外层函数 ID，因此 `callers` 可按调用方分组、纯读库完成。
- **导出摘要**用于剪枝：函数体内改动不改变导出签名，则所有 importer 无需重索引。
- **一次数据库对应一份构建配置**；build tags / 工具版本 / Go 版本 / 插件集合变化时整体失效并重建。

## 项目结构

```text
codemap/
├── cmd/codemap/             CLI 入口 + 插件 blank import
├── internal/
│   ├── config/              viper 配置（四级优先级）
│   ├── core/                语言无关模型、插件接口、注册表、符号 ID
│   ├── languages/golang/    第一个 LanguagePlugin（加载、符号、引用、方法集、摘要）
│   ├── storage/             SQLite schema、迁移、写库器、清理、只读连接池
│   ├── incremental/         变更检测、高水位、受影响包、import 反向图剪枝
│   ├── analyze/             全量/增量索引编排
│   ├── search/              FTS 路由、正则、模糊打分、符号解析、implements
│   ├── export/              SCIP protobuf 导出
│   └── cmd/                 cobra 命令实现
├── docs/                    开发方案、任务清单、性能基线、局限、致谢
├── testdata/fixture/        集成测试用 Go 代码库
└── .github/workflows/ci.yml  CI
```

## 新增语言

1. 在 `internal/languages/<lang>/` 实现 `core.LanguagePlugin`，产出语言无关的 `PackageIndex`。
2. 在包的 `init()` 中调用 `core.Register`。
3. 在 `cmd/codemap/main.go` 增加一行 blank import。

核心、存储、查询层无需改动。插件契约可 JSON 序列化，后续可升级为 gRPC 子进程插件。

### JS/TS 插件（实验性）

目前已内置 JS/TS 插件，但需显式选择（Go 仍是默认）：

```bash
codemap index /path/to/frontend --language typescript --no-index-deps
codemap search SomeName --index-path /path/to/frontend/.codemap/index.db
```

不传 `--language` 时会自动识别：根目录有 `go.mod`/`go.work` → Go；有 `tsconfig.json`/`jsconfig.json`/`package.json`（或存在 JS/TS 源文件）→ TypeScript。两者都有时优先 Go。显式传 `--language` 或设置 `CODEMAP_LANGUAGE` 可覆盖。codemap-lsp 同样会按工作区根目录自动识别语言，无需额外传 `--language`。

- 语法层用纯 Go 的 gotreesitter 抽取符号与候选引用；`.ts/.tsx/.js/.jsx/.mts/.cts/.mjs/.cjs` 均支持，`*.test.*`/`*.spec.*`/`*.d.ts` 及 `node_modules`/`dist`/`.next` 不索引。
- 每个 `tsconfig.json` 为一个逻辑包；无 tsconfig 的文件归入 `syntactic` 包并标记 `IllTyped`。
- 加 `--precise` 时，若项目装有 TypeScript ≤ 6（`node_modules/typescript/lib/tsserver.js`），会用 tsserver 的 `definition` 校正候选引用；引擎不可用会自动降级为纯语法索引。TS7 的 `tsc --lsp` 后端尚未实现。
- 符号 ID 为 name-based：`ts:<pkg>#<Name>`、`ts:<pkg>#<Type>.<Member>`。
- `impls` 仅识别显式 `implements`/`extends`/`override`，不支持结构化类型的全部实现（见 `docs/LIMITATIONS.md`）。

插件切换会写进索引元数据，改变 `--language` 会触发全量重建。

## codemap-lsp

`codemap-lsp` 是基于预构建索引的**轻量 LSP 服务**：只读 SQLite、无内存索引、只提供浏览类能力（跳转、引用、实现、符号搜索、悬停、调用层级），不做补全、诊断或实时编辑。codemap 支持多少语言，它就支持多少语言。

```bash
go build -o codemap-lsp ./cmd/codemap-lsp

codemap-lsp --index-path /abs/path/to/index.db --root /abs/path/to/repo \
  [--language=go|typescript] [--auto-update=false] [--monitor=false] [--debounce=3s]
```

- `--index-path`：索引库路径（默认 `<root>/.codemap/index.db`）。
- `--root`：工作区根目录。
- `--language`：auto-update/monitor 写库时使用的语言（go/TypeScript，默认 go）；前端项目需显式传 `typescript`，否则 LSP 后台更新会用错插件。
- `--auto-update`：启动时后台执行一次增量索引更新（默认开启；`false` 时只执行一次启动更新之外的动作）。
- `--monitor`：**默认开启**，LSP 启动后会常驻监听工作区，代码变更时自动增量更新索引（规则同 `codemap monitor`，见 `docs/MONITOR.md`）；`--monitor=false` 或 `CODEMAP_MONITOR=false` 可关闭。
- `--debounce`：monitor 防抖时间，默认 3 秒；也可用 `CODEMAP_DEBOUNCE` 设置。

monitor 在启动的一次性 auto-update 完成后才启动，且与 auto-update 共用索引配置校验与写锁，因此不会并发写库；索引配置与 LSP 不一致时会跳过更新并记日志。`shutdown` 时会停止监听并等待在途更新结束。

### 编辑器接入

各编辑器的完整配置示例与兼容性矩阵见 [`editors/README.md`](editors/README.md) 与 [`docs/CODEMAP_LSP_PLAN.md`](docs/CODEMAP_LSP_PLAN.md) §13。要点：

| 编辑器 | 接入方式 |
|---|---|
| Helix / Neovim | 内置 LSP，纯配置（`editors/helix/`、`editors/neovim/`） |
| VS Code | 需 `editors/vscode/` 薄扩展 |
| Vim（原版） | 需第三方插件，见 `editors/vim/` |
| Emacs / Sublime | 见 `editors/emacs/`、`editors/sublime/` |

> 注意：`didChange`/`didSave` 通知被忽略，查询始终基于磁盘上已索引的源码——未保存的编辑不会反映到跳转结果。

## 性能

在真实仓库副本（工作区 58 包，依赖闭包 615 包）上的实测：

| 场景 | 耗时 |
|---|---|
| 全量索引，含依赖（缓存热） | 约 417 s（169708 符号 / 934331 引用 / 3120 文件） |
| 增量重跑（含依赖，无变更） | 约 61 s |
| 全量索引，`--no-index-deps`（缓存热） | 约 6 s（58 包 / 126 符号） |
| 单叶子包函数体改动增量（`--no-index-deps`） | 约 0.4 s，仅重索引 1 个包 |

查询为纯 SQLite 只读，毫秒级。详细数据与优化说明见 [docs/PERF.md](docs/PERF.md)。

## 局限

- `callers` 是**静态调用点**：不覆盖接口动态分派、函数值调用、反射/unsafe 调用。
- 依赖库默认完整索引（标准库 + 三方模块），最大 import 深度 10 层（可用 `--dep-depth=N` 调整；超过深度的依赖包不入库）；用 `--no-index-deps` 可彻底关闭，此时外部符号与接口不可用。
- 注意：`--dep-depth` 只限制**入库**深度，不减少 `packages.Load` 的加载成本——开启依赖索引时仍需加载完整依赖闭包以解析类型（实测约 41 s / 615 包）。若想同时省去加载时间，请使用 `--no-index-deps`。
- 不索引局部变量、`_`、`init`；`Tests=false`，`_test.go` 不参与索引。
- 泛型接口采用保守的指纹字符串相等判定，可能漏判需要类型统一的场景。

完整说明见 [docs/LIMITATIONS.md](docs/LIMITATIONS.md)。

## 文档

| 文档 | 内容 |
|---|---|
| [开发方案](docs/DEV_PLAN.md) | 需求映射、架构设计、数据库 schema、测试策略、审计证据 |
| [任务清单](docs/TASKS.json) | 机器可读的任务追踪（69 项，含状态、依赖、验收标准、执行结果） |
| [性能基线](docs/PERF.md) | 实测数据与优化记录 |
| [已知局限](docs/LIMITATIONS.md) | 静态分析边界 |
| [第三方致谢](docs/THIRD_PARTY_NOTICES.md) | 依赖许可证与 gopls 算法来源 |

## 开发与贡献

```bash
# 格式化（与 CI 一致）
gofmt -l .

# 静态检查与构建
go vet ./...
go build ./...

# 全量测试
go test ./...

# 运行单个测试
go test ./internal/search -run TestFTSQuote

# 列出所有测试
go test ./... -list .

# 校验任务清单格式
python -m json.tool docs/TASKS.json > /dev/null
```

CI 在每次 push / pull request 时执行：TASKS.json 格式校验、gofmt、go vet、go build、go test。

新增功能时请同步更新 `docs/TASKS.json`：追加任务、验证通过后标记 `done` 并填写 `result`（含 `date` / `summary` / `evidence`）。

## 许可证

BSD-3-Clause，详见 [LICENSE](LICENSE)。

gopls 的索引算法（符号、引用、方法集、模糊匹配）以 BSD-3-Clause 授权，本项目在其架构启发下重新实现，未直接 import 其 `internal` 包。第三方许可证见 [docs/THIRD_PARTY_NOTICES.md](docs/THIRD_PARTY_NOTICES.md)。
