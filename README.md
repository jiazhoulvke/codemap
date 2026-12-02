# codemap

预构建式代码索引工具：先把代码库的符号与引用关系写入本地数据库，之后查询只读这个库，无需常驻语言服务、无需每次重新分析整个项目。支持 Go 与 TypeScript/JavaScript。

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

索引默认写在项目根目录的 `.codemap/index.db`。语言会自动识别：有 `go.mod` 的按 Go 索引，有 `package.json`/`tsconfig.json`/JS/TS 源文件的按 TypeScript 索引（两者都有时优先 Go）。需要强制指定时用 `--language go|typescript`。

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

所有查询命令都支持 `--json`，便于脚本调用。`--fuzzy` 与 `--regex` 互斥。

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

常用参数：

| 参数 | 适用命令 | 说明 |
|---|---|---|
| `--index-path` | 全部 | 数据库路径，默认 `<项目>/.codemap/index.db` |
| `--root` | 全部 | 工作区根目录，默认当前目录 |
| `--full` | index | 强制全量重建 |
| `--language` | index | 强制指定语言（`go`/`typescript`）；默认自动识别 |
| `--no-index-deps` | index | 不索引依赖；前端项目建议开启 |
| `--dep-depth` | index | 依赖索引的最大层数，默认 10 |
| `--precise` | index | TypeScript 项目提高引用准确度 |
| `--build-tags` | index | Go build tags，逗号分隔 |
| `--jobs` | index | 并行度，`0` 为自动 |
| `--debounce` | monitor | 变更防抖时间，默认 3 秒 |
| `--json` | 查询命令 | 结构化输出 |

完整帮助：`codemap <command> --help`。

配置优先级：命令行参数 > 环境变量 `CODEMAP_*` > `.codemap.yaml` > 默认值。退出码：`0` 成功、`1` 错误、`2` 未找到或有歧义。

## 编辑器接入（codemap-lsp）

`codemap-lsp` 提供代码跳转、查找引用、符号搜索、悬停、调用层级等浏览能力；不提供补全和诊断。查询基于磁盘上已索引的代码，未保存的修改不会反映到结果中。

```bash
go build -o codemap-lsp ./cmd/codemap-lsp

codemap-lsp --root /abs/path/to/repo
```

- 默认自动识别项目语言，无需传 `--language`；强制指定时加 `--language go|typescript`。
- 默认常驻监听代码变更并自动更新索引；用 `--monitor=false` 关闭。
- 数据库默认在 `<root>/.codemap/index.db`；可用 `--index-path` 指定。

各编辑器的配置见 [`editors/README.md`](editors/README.md)。

## 局限

- `callers` 是静态调用点，不覆盖接口动态分派、函数值调用、反射调用。
- 默认会索引依赖；用 `--no-index-deps` 可关闭，此时外部符号查询不可用。
- 不索引局部变量、`_`、`init`；Go 的 `_test.go` 不参与索引。
- TypeScript/JavaScript 的 `impls` 仅识别显式 `implements`/`extends`/`override`；引用可能包含少量同名误报，`--precise` 可缓解。

完整说明见 [docs/LIMITATIONS.md](docs/LIMITATIONS.md)。

## 更多文档

- [已知局限](docs/LIMITATIONS.md)
- [编辑器配置](editors/README.md)
- [性能数据](docs/PERF.md)

## 许可证

BSD-3-Clause，详见 [LICENSE](LICENSE) 与 [docs/THIRD_PARTY_NOTICES.md](docs/THIRD_PARTY_NOTICES.md)。
