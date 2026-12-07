# codemap

预构建式代码索引工具：先把代码库的符号与引用关系写入本地数据库，之后查询只读这个库，无需常驻语言服务、无需每次重新分析整个项目。支持 Go、TypeScript/JavaScript（含 `.vue` 单文件组件）、PHP 与 Python。

## 定位

codemap 延续的是 ctags、cscope 那条路线：离线构建一次索引，之后快速回答"这个符号在哪、谁引用了它、它调用了谁"。它服务于**阅读和理解代码**，不参与编写代码——不提供补全、诊断、类型错误检查或重构，因此也不取代你日常使用的语言服务器。

`codemap-lsp` 借用 LSP 协议，只是为了让编辑器复用这套协议来浏览索引结果（跳转定义、查找引用、查看调用层级等），而不是实现一个替代性的语言服务。两者可以共存：LSP 负责写代码时的实时反馈，codemap 负责跨代码库、大规模、可离线的代码导航。

## 快速开始

环境要求：Go 1.27 及以上（无需 cgo、无需外部数据库服务）。

```bash
git clone <your-repo-url>
cd codemap
go build -o codemap ./cmd/codemap
```

三步上手：

```bash
# 1. 建立索引：首次全量，再次执行自动增量更新
codemap index ./path/to/repo

# 2. 搜索符号
codemap search getUserName

# 3. 查看引用与调用方
codemap refs New
codemap callers New
```

索引默认写在项目根目录的 `.codemap/index.db`。语言会自动识别：有 `go.mod` 的按 Go 索引；有 `pyproject.toml`/`setup.py`/`setup.cfg` 且没有 `package.json`/`tsconfig.json`/`composer.json` 的按 Python 索引；有 `composer.json` 且没有 `package.json`/`tsconfig.json` 的按 PHP 索引；有 `package.json`/`tsconfig.json`/JS/TS 源文件的按 TypeScript 索引（Go 优先；混合 `composer.json` + JS/TS 清单时按 TypeScript）。需要强制指定时用 `--language go|typescript|php|python`。没有 `composer.json` 的 PHP 脚本项目需显式传 `--language php`。

## 常用操作

### 索引

```bash
# 建立索引 / 再次执行以增量更新
codemap index ./repo

# 强制全量重建
codemap index ./repo --full

# 指定数据库路径
codemap index ./repo --index-path /tmp/my.db

# 使用 build tags（Go）
codemap index ./repo --build-tags=integration

# 只索引项目自身代码，不索引依赖（前端项目建议开启）
codemap index ./repo --no-index-deps

# TypeScript 项目提高引用准确度（需安装 TypeScript ≤ 6）
codemap index ./frontend --precise
```

### 自动更新

```bash
# 常驻监听代码变更，自动增量更新（默认 3 秒防抖）
codemap monitor ./repo

# 自定义防抖时间
codemap monitor ./repo --debounce 5s
```

按 Ctrl+C 退出。

### 查询

```bash
# 符号搜索：子串、模糊、正则
codemap search getUserName
codemap search gunm --fuzzy
codemap search '^GetUser' --regex

# 大小写敏感、按种类过滤、限制条数
codemap search Get --case-sensitive
codemap search GetUser --kind=method --limit=20

# 引用、调用方、接口实现
codemap refs New
codemap refs New --out
codemap callers New
codemap impls Greeter

# 名称有多个命中时，用 --id 或 --pkg 收窄
codemap refs New --pkg=internal/dao
codemap callers New --id=go:example.com/p#Type.New
```

所有查询命令都支持 `--json`，便于脚本调用。

### 其他

```bash
codemap status                    # 查看索引状态
codemap maintenance               # 维护索引
codemap export-scip index.scip    # 导出 SCIP 格式
```

## 命令与参数

| 命令 | 说明 |
|---|---|
| `codemap index [path]` | 建立或更新索引 |
| `codemap monitor [path]` | 监听变更并自动更新索引 |
| `codemap status` | 查看索引状态 |
| `codemap search <query>` | 符号搜索 |
| `codemap refs <symbol>` | 查找引用 |
| `codemap callers <symbol>` | 查找调用方 |
| `codemap impls <symbol>` | 查找接口实现 |
| `codemap maintenance` | 维护索引 |
| `codemap export-scip [output]` | 导出 SCIP |

### 通用参数

| 参数 | 作用 | 支持的值 | 默认值 |
|---|---|---|---|
| `--index-path` | 指定索引数据库路径 | 文件路径 | `<root>/.codemap/index.db` |
| `--root` | 指定工作区根目录 | 目录路径 | `.`（当前目录） |
| `--language` | 指定索引语言；不指定时自动识别 | `go`、`typescript`、`php`、`python` | 自动识别 |
| `--json` | 以 JSON 输出结果 | 开关（无需值） | 关闭 |

### 索引参数（`codemap index`）

| 参数 | 作用 | 支持的值 | 默认值 |
|---|---|---|---|
| `--full` | 强制全量重建，忽略增量状态 | 开关 | 关闭（增量） |
| `--no-index-deps` | 只索引项目自身代码，不索引依赖 | 开关 | 关闭（索引依赖） |
| `--index-deps` | `--no-index-deps` 的反向开关 | 布尔值 `true`/`false` | `true` |
| `--dep-depth` | 依赖索引的最大 import 层数 | 整数；`0` 表示只索引工作区包 | `10` |
| `--precise` | TypeScript 项目用 tsserver 提高引用准确度 | 开关 | 关闭 |
| `--build-tags` | 指定 Go build tags | 逗号分隔的标签 | 空 |
| `--jobs` | 并行抽取的 worker 数 | 整数；`0` 为自动 | `0` |

### 查询参数（`codemap search` / `refs` / `callers` / `impls`）

| 参数 | 作用 | 支持的值 | 默认值 |
|---|---|---|---|
| `--fuzzy` | 模糊搜索（fzf 风格打分） | 开关 | 关闭 |
| `--regex` | 正则搜索（Go RE2 语法） | 开关 | 关闭 |
| `--case-sensitive` | 区分大小写 | 开关 | 关闭 |
| `--kind` | 按符号种类过滤 | `function`、`method`、`type`、`interface`、`struct`、`field`、`variable`、`constant` | 不过滤 |
| `--limit` | 限制结果条数 | 正整数 | `100` |
| `--id` / `--pkg` | 用完整符号 ID 或包名收窄查询目标 | 符号 ID / 包名 | 无 |
| `--out` | `refs` 专用：查询该符号发出的引用而非引用它的位置 | 开关 | 关闭 |

`--fuzzy` 与 `--regex` 互斥。

### 监听参数（`codemap monitor`）

| 参数 | 作用 | 支持的值 | 默认值 |
|---|---|---|---|
| `--debounce` | 代码变更后的静默期，期内变更合并为一次更新 | Go duration（如 `5s`、`1m`） | `3s` |

完整帮助：`codemap <command> --help`。

配置优先级：命令行参数 > 环境变量 `CODEMAP_*` > `.codemap.yaml` > 默认值。退出码：`0` 成功、`1` 错误、`2` 未找到或有歧义。

## 编辑器接入（codemap-lsp）

`codemap-lsp` 提供代码跳转、查找引用、符号搜索、悬停、调用层级等浏览能力；不提供补全和诊断。查询基于磁盘上已索引的代码，未保存的修改不会反映到结果中。

```bash
go build -o codemap-lsp ./cmd/codemap-lsp

codemap-lsp --root /abs/path/to/repo
```

- 默认自动识别项目语言，无需传 `--language`；强制指定时加 `--language go|typescript|php|python`。
- 默认常驻监听代码变更并自动更新索引；用 `--monitor=false` 关闭。
- 数据库默认在 `<root>/.codemap/index.db`；可用 `--index-path` 指定。
- hover 结果在内存中有 LRU 缓存：`--hover-cache-size`（默认 `512` 条，`0` 关闭）与 `--hover-cache-ttl`（默认 `5m`，`0` 表示不受时间限制）。缓存条目在定义文件发生变化（mtime 或 size 改变）或索引更新后自动失效。对应环境变量为 `CODEMAP_HOVER_CACHE_SIZE` / `CODEMAP_HOVER_CACHE_TTL`。

各编辑器的配置见 [`editors/README.md`](editors/README.md)。

## 局限

- `callers` 是静态调用点，不覆盖接口动态分派、函数值调用、反射调用。
- 默认会索引依赖（Go 的依赖闭包、JS/TS 的 `node_modules`、PHP 的 `vendor`）；用 `--no-index-deps` 可关闭，此时外部符号查询不可用。`--dep-depth` 限制导入图深度（默认 `10`）；JS/TS/PHP 对大依赖树采用流式写库以控制内存，依赖包只索引符号不建内部引用图。
- 不索引局部变量、`_`、`init`；Go 的 `_test.go` 不参与索引。
- TypeScript/JavaScript 的 `impls` 仅识别显式 `implements`/`extends`/`override`；引用可能包含少量同名误报，`--precise` 可缓解。

完整说明见 [docs/LIMITATIONS.md](docs/LIMITATIONS.md)。

## 更多文档

- [已知局限](docs/LIMITATIONS.md)
- [编辑器配置](editors/README.md)
- [性能数据](docs/PERF.md)

## 许可证

BSD-3-Clause，详见 [LICENSE](LICENSE) 与 [docs/THIRD_PARTY_NOTICES.md](docs/THIRD_PARTY_NOTICES.md)。
