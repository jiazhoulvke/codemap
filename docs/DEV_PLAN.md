# codemap 开发方案（第一期：Go 语义索引工具）

> 文档状态：v2（已根据源码实证与本机实验审计修订，2026-11-27）。
> 证据标注：**源码实证** = 直接阅读依赖库源码；**本机实验** = 实际编译运行验证；**文献** = 官方文档/公开资料（未本机复现）。
> 未验证项已显式标注，禁止据此臆断。

---

## 0. 审计修订说明（v2 相对 v1 的关键更正）

对 v1 方案逐条对照依赖库源码与可运行实验后，发现若干会直接导致实现失败的缺陷，已全部修订。证据见 §15。

| # | v1 说法 | 审计结论（证据） | v2 修订 |
|---|---|---|---|
| 1 | 符号 ID = pkgpath#objectpath，示例 Foo.Bar | **objectpath 真实格式为位置编码**（如 `Foo.M0`、`Foo.UF0`），且**未导出的包级 func/var/const 根本不返回路径**（源码实证 + 本机实验）。实测 `func topLevel()` 报 `no path for non-exported func`。真实 Go 代码大量是未导出函数，若照 v1 会**静默丢弃多数符号** | 改用**基于名字的稳定 ID**：`lang:pkgpath#Name` / `lang:pkgpath#Type.Member`；objectpath 降级为可选互操作工具 |
| 2 | objectpath 位置下标可作稳定 ID | objectpath 的 `M0`/`UF1` 是**位置下标**，编辑后（如在上方新增一个方法）会整体移位，导致**他包已存的引用指向错误目标** | 名字型 ID 不受位置影响；成员名在同类型内唯一（Go 禁止同名字段与方法，已本机实验确认） |
| 3 | objectpath 覆盖「包级 var/const/func/type 全部支持」 | 仅**导出**对象与**未导出类型**有路径；未导出 func/var/const 被拒（源码实证） | §2.3 给出实测覆盖表，并定义名字型回退 |
| 4 | 方法集只存 uint64 位图 + 数量即可判实现 | gopls 实际存**每个方法的 Fingerprint 字符串 + Sum**，并有 Tricky（泛型）分支做统一匹配（源码实证）。仅存位图**无法做精确比对、无法排除哈希碰撞、无法处理泛型约束** | method_sets 必须存**每方法 {name, fingerprint, sum}** + 方法总数 + is_interface + tricky |
| 5 | 辅助 FTS 表建在 normalized 列上 | normalized **不是 symbols 的列**，外部内容表 rebuild 报 `no such column: T.normalized`，查询静默返回 0 行（本机实验） | 在 symbols 增加真实 `normalized` 列，写入时由 Go 计算；或改用非外部内容表 |
| 6 | trigram 3 字符限制（未实测） | 实测 `MATCH "get"`=1，`MATCH "ge"`=0，`"ge"*`=0：2 字符确实查不到 | 保留双表路由，且必须修好辅助表（见 #5） |
| 7 | FTS merge 语法 `VALUES('merge', 500)` | 实测报 `2 values for 1 columns`；正确为 `(symbols_fts, rank) VALUES('merge', 500)` | 修正命令 |
| 8 | REGEXP 在 sql.Open 之前注册即可 | 精确说法：注册只对**其后新建立的连接**生效；若连接池已建立连接再注册则不生效（本机实验） | 在进程初始化、**任何查询之前**完成注册 |
| 9 | ext4 mtime 约 4ms「实测确认」 | 该结论来自**文献**，未本机实测 | 标注为文献；高水位改用**索引开始的墙钟时间**而非「max 源 mtime」 |
| 10 | 增量加载可只索引变更文件 | `packages.Load` 以**包**为粒度，无法只类型检查单文件；且 v1 示例用 `./...` 全量加载，与增量目标矛盾 | 增量按**受影响包**定向加载；明确「仅扫描变更文件」指本工具的写库工作量，非 go list 成本 |
| 11 | callers 可完整找调用方 | 静态引用无法覆盖**接口动态分派**与**函数值调用**（f:=m; f()） | 明确 callers = 静态调用点，列出局限 |
| 12 | impls 支持任意接口 | 不索引标准库/依赖时，外部接口（如 io.Writer）的方法集不在库中，无法判定 | impls 默认仅支持**工作区内定义的接口**；外部接口需可选 `--index-deps` |
| 13 | 模型含 Imports []Import | Import 类型未定义 | 补齐定义 |
| 14 | 各查询命令直接接收 symbol | 未说明**如何把用户输入解析为符号 ID**（歧义处理） | 新增符号解析规则与 `--id/--pkg/--json` |
| 15 | 未提错误容忍/确定性/路径规范/内存 | 真实仓库常含类型错误、大仓内存峰值、跨平台路径 | 新增相应章节与 checklist |

---

## 1. 结论摘要

| 需求 | 方案要点 | 可行性依据 |
|---|---|---|
| 预构建索引、查询零类型检查 | `packages.Load` 一次性全量类型检查 → 每包摘要写入 SQLite；查询只读库 | gopls v0.12 分离编译 + 文件缓存同构 |
| 增量索引 | 文件 mtime+size 哨兵 → 内容哈希确认 → 导出摘要剪枝；水位用索引开始墙钟 | Git racy-git + gopls pruning |
| 格式通用 | 语言无关模型 + schema 仅含 language/通用列；可选导出 SCIP | SCIP 为语言无关交换格式（Apache-2.0） |
| 符号搜索（大小写/模糊/正则） | FTS5 trigram 子串 + unicode61 辅助表（真实 normalized 列）+ 注册 REGEXP + fzf-V2 打分；大小写/正则在 Go 侧后过滤 | 本机实验通过 |
| 调用关系 | 调用方=引用表按外层函数分组；实现方=方法集逐方法指纹子集匹配 | gopls call_hierarchy 与 methodsets 源码 |
| 插件化 | 中立 `LanguagePlugin` + 编译期注册表；Go 为首个插件 | 规避 Go plugin 包限制 |
| gopls 代码直接复用 | **不可 import**（internal）；照架构自研（BSD-3-Clause 致谢） | 源码实证 |

> 一句话路线：`go/packages`（加载+类型检查）→ `go/types`（语义真值）→ 语言无关索引模型 → SQLite（FTS5+引用+调用+方法集）→ CLI 查询。

---

## 2. 需求映射与边界

### 2.1 功能需求

| 编号 | 需求 | 本期落地 |
|---|---|---|
| R1 | 预构建、运行时零全库索引 | `codemap index` 构建；`search/refs/callers/impls` 只读 SQLite |
| R2 | 增量、记录时间、仅处理变更 | 文件水位表 + 哈希确认 + 导出摘要剪枝（§9） |
| R3 | 通用格式、优先 Go | 语言无关模型/schema；Go 插件；可选 SCIP 导出 |
| R4 | 符号搜索三模式 | `--case-sensitive` / `--fuzzy` / `--regex` 正交（§10.2） |
| R5 | 调用关系 | `callers`（静态调用点）/ `impls`（工作区内接口） |
| R6 | 语言插件化 | 接口 + registry，新增语言零改核心（§6） |

### 2.2 明确不做

- 不实现 LSP server。
- 不支持 Go 之外语言（架构允许）。
- 不做重构/重命名（仅查询）。
- 不链接 gopls 为库（不可能，§3.1）。
- 不做跨仓库导航（需 pkgpath@version 对齐，后续）。
- 默认不索引标准库/依赖源码（影响 impls/refs 外部目标，见 §8.6、§13）。

### 2.3 符号 ID 方案（v2 修正核心）

**采用基于名字的稳定 ID**，跨编辑、跨增量更新稳定，且可读可调试：

```text
package-level object (func/var/const/type, 含未导出):  <lang>:<pkgpath>#<Name>
method:                                              <lang>:<pkgpath>#<TypeName>.<MethodName>
struct field:                                        <lang>:<pkgpath>#<TypeName>.<FieldName>
```

示例：`go:example.com/p#Foo.Bar`（方法）、`go:example.com/p#helper`（未导出函数）、`go:example.com/p#Foo.Field`（字段）。

唯一性依据（均已本机实验确认）：包作用域内名字唯一；同一类型内方法与字段名唯一（Go 禁止「field and method with the same name」）；成员名不含点号，故 `#Type` 与 `#Type.Member` 不会歧义。

**objectpath 的真实覆盖（源码实证 + 本机实验，v0.53.0）**：

| 对象 | objectpath | 备注 |
|---|---|---|
| 导出包级 func/var/const/type | `Name` | 可用 |
| 未导出**类型** | `name` | 可用 |
| 未导出包级 **func/var/const** | **拒绝** | `no path for non-exported ...` |
| 方法（任意导出性，含未导出接收者） | `Type.M0` / `foo.M1` | 位置下标，**编辑后会移位** |
| 结构体字段 | `Type.UF0` | 位置下标 |
| 参数/返回/类型参数 | `Generic.PA0` / `T0O` | 位置下标 |
| 局部变量、builtin、pkgName、label、init | 拒绝 | |

结论：objectpath **不能**作为主键（位置不稳、拒未导出 func/var/const）。它仅作为可选工具：需要与 export data 或外部工具互操作时，用同一 `Encoder` 实例按需转换；本项目持久化主键一律用名字型 ID。

---

## 3. 关键调研结论

### 3.1 gopls 索引代码不可作为库复用

- 索引实现全在 `golang.org/x/tools/gopls/internal/...`（symbols/xrefs/methodsets/typerefs/fuzzy/filecache）。
- 外部模块 import 其 internal 包**编译期失败**（Go 语言规则，非许可证）。许可证为 BSD-3-Clause，可借鉴/移植但需保留声明。
- 合法使用 gopls 仅限子进程 CLI（官方标注 experimental）/ LSP / remote 守护，均有进程边界，不适合批量索引。

**决策：照架构自研，注明来源；不 import。**

### 3.2 四类索引的真实语义

| 包 | 真实用途 | 本期取舍 |
|---|---|---|
| symbols | 文档/工作区符号，仅 AST，frob 序列化 | 符号抽取参考，但补类型信息 |
| xrefs | **仅跨包、仅导出**引用（注释明言不含包内） | 引用主体参考；本期扩展到包级全部（含未导出） |
| methodsets | 方法集指纹做 implements；不覆盖局部类型/匿名接口；结果不对称 | 照此实现，存逐方法指纹 |
| typerefs | **可达性剪枝**，非 call graph | 仅用于失效剪枝 |

### 3.3 调用关系实现与静态局限

- gopls `IncomingCalls` = 先取 references，再按「引用所在外层函数」分组。故索引必须记录**每个引用的外层函数**。
- 本期在索引时把外层函数写入引用表，查询时纯读库。
- **静态局限（必须文档化）**：
  - 接口方法经**动态分派**调用时，调用点解析到接口方法，不会计入具体实现方法的 callers。
  - 通过**函数值**调用（f := obj.M; f()）解析到变量，不计入目标方法。
  - 反射/unsafe 调用不可见。
  - 结论：`callers` 给出的是**静态可直接解析的调用点**，不是运行时全量。

### 3.4 SQLite 选型（本机实验）

| 维度 | modernc.org/sqlite（采用） | mattn | ncruces |
|---|---|---|---|
| CGO | 纯 Go | 需 cgo | 纯 Go |
| FTS5/trigram | 内置，实测通过 | 需 tag | 需注册 |
| REGEXP | 需注册，实测通过 | 需 tag/注册 | 需注册 |
| Go 版本 | v1.58.0 要求 go 1.25 | 跟随官方 | main 要求 1.26 |
| 风险 | 编译慢；libc 版本随 go.mod（go.sum 已锁定一致即可） | 交叉编译成本 | 每连接内存高 |

实测输出（v1.58.0）：
```text
fts5 trigram create: <nil>
query "user" => [getUserName]      (子串、大小写不敏感)
query "http" => [HTTPResponse]
query "Get"* => [getUserName]
regexp query: 1 <nil>              (注册后可用)
```

要点：
- 在进程初始化、任一查询前，用包级 `RegisterScalarFunction` 注册 regexp；否则已建立的连接不含该函数。
- `SetMaxOpenConns(1)` 写连接；另开只读连接池（`mode=ro`）供查询并发。
- `PRAGMA journal_mode=WAL; synchronous=NORMAL; busy_timeout=5000;`

### 3.5 FTS5 查询路由（本机实验校正）

- **trigram 硬限制**：查询串 ≥3 字符才可召回；实测 `"ge"`、`"ge"*` 均 0 行。
- **外部内容表列约束**：FTS 列必须在 content 表中真实存在；否则 rebuild 报错、查询静默 0 行（实测 `no such column: T.normalized`）。
- **merge 正确语法**：`INSERT INTO symbols_fts(symbols_fts, rank) VALUES('merge', 500)`（缺 rank 报 2 values for 1 columns）。
- **删除正确形式**：`INSERT INTO symbols_fts(symbols_fts, rowid, name, qualified) VALUES('delete', old.id, old.name, old.qualified)`。
- **MATCH 参数安全**：用双引号包裹并把内部双引号写成两个；前缀星号放引号外；禁止拼接用户输入。
- 路由：≥3 字符走 trigram；1–2 字符走 unicode61 辅助表；正则/大小写/模糊走 Go 侧处理（见 §10.2）。

### 3.6 增量检测

- 文献：Linux ext4 mtime 实际约 4ms 粒度，同大小快速重写可能 mtime 不变（racy）。此为文献结论，未本机实测。
- 分层：stat(mtime+size) 快路径 → 内容 SHA-256 确认 → 标脏重索引；相等即视为可疑（`>=`）。
- **高水位** = 索引**开始时刻的墙钟时间**（不是 max 源 mtime）：凡 `file.mtime >= index_started_at` 一律强制哈希。
- 分支切换：`go.mod/go.work` 内容摘要变化 → 全量路径集合核对 + 清空待处理队列（gopls issue #79585 教训）。
- 剪枝判据：**导出摘要哈希**是否变化（函数体内加语句不改导出摘要 → 依赖者全部剪枝）。

### 3.7 插件架构

- Go `plugin` 包（.so）：Windows 不支持、版本强耦合、无卸载 → 排除。
- 编译期注册表（init + blank import）：零 IPC、编译期类型安全、单二进制 → 采用。
- `hashicorp/go-plugin`（gRPC 子进程）：预留升级路径，契约保持可序列化。
- `go/analysis` 仅作 Go 插件内部策略，不作全局 API（其 Pass 为 Go 专有）。

---

## 4. 总体架构

```text
CLI (cobra + pflag + viper)
  codemap index | search | refs | callers | impls | status
        |
Application / Query Service
  - 查询：只读 SQLite，零类型检查
  - 索引：change detector -> LanguagePlugin -> storage
        |                         |
   core (语言无关)            storage (SQLite)
   - LanguagePlugin           - schema/migrations
   - Symbol/Reference 模型     - FTS5 + refs + method_sets
   - Registry                 - files/index_state 水位
   - 增量检测                 - 写事务 / 只读池
        |
   languages/go (第一插件)
   packages.Load -> go/types -> 中立模型
   + 方法集指纹 + 导出摘要 + 包内引用 + 外层函数
```

索引数据流：源文件 → 变更检测 → 受影响包集合 → packages.Load（定向）→ 插件逐包产出 → 分批事务写库 → 更新水位。
查询数据流：命令 → 符号解析 → 只读库查询 → Go 侧过滤/打分 → 输出（文本或 --json）。

---

## 5. 模块与包结构

```text
codemap/
  cmd/codemap/main.go            # 入口 + blank import 插件
  internal/
    config/                      # viper 配置
    core/                        # plugin.go model.go registry.go id.go
    storage/                     # db.go schema.sql writer.go reader.go
    incremental/                 # detector.go state.go
    search/                      # fts.go regexp.go rank.go resolve.go
    analyze/                     # orchestrator.go
    languages/golang/            # plugin.go loader.go symbols.go refs.go
                                 # methodset.go summary.go
  docs/DEV_PLAN.md
  go.mod
```

新增语言：新增 `internal/languages/<lang>/`，实现 `LanguagePlugin` 并注册，main 加一行 blank import；核心/存储/查询零改动。

---

## 6. 核心接口与模型（语言无关）

### 6.1 LanguagePlugin（包粒度）

插件以**包**为索引单元返回结果，避免「逐文件无法类型检查」问题：

```go
type LanguagePlugin interface {
    Name() string
    Version() string
    Extensions() []string
    // Index 分析指定包（增量时仅受影响包），内部自行决定加载方式。
    Index(ctx context.Context, req IndexRequest) (IndexResult, error)
}

type IndexRequest struct {
    Root   string
    Pkgs   []string          // 受影响包的标识（如 Go 的 import path）；空表示全量
    Files  []string          // 提示信息，插件可忽略
    Config map[string]string // build_tags / go_version ...
}

type IndexResult struct {
    Packages   []PackageIndex
    RemovedPkgs []string // 已消失的包，由 orchestrator 删除
}

type PackageIndex struct {
    PkgPath   string
    Symbols   []Symbol
    References []Reference
    MethodSets []MethodSet
    Summary   PackageSummary
}
```

不暴露 `*ast.File` / `*types.Package`，保证可跨进程/跨语言。

### 6.2 模型

```go
type Symbol struct {
    ID        string // go:example.com/p#Foo.Bar
    Name      string // Bar
    Qualified string // example.com/p.Foo.Bar（展示/搜索）
    Kind      string // function/method/type/interface/struct/field/variable/constant
    Language  string
    File      string // 相对 root、正斜杠
    Line, Col int
    EndLine   int
    Signature string
    ParentID  string // 所在类型/包
    Exported  bool
}

type Reference struct {
    FromSymbolID string // 外层函数/变量；顶层初始化写其所属变量，或空
    ToSymbolID   string
    File         string
    Line, Col    int
    Kind         string // use/import/call
    Role         string // definition/read/write
}

type Method struct {
    Name        string
    Fingerprint string // (params)(results) 规范化编码
    Sum         uint32 // 校验和，用于快速相等判定
}

type MethodSet struct {
    TypeSymbolID string
    IsInterface  bool
    Tricky       bool   // 含类型参数，需统一匹配
    Methods      []Method
}

type Import struct {
    FromPkg  string
    ToPkg    string
    File     string
}

type PackageSummary struct {
    PkgPath       string
    Files         []string
    ExportHash    string
    Imports       []string
    FileHashes    map[string]string
    IllTyped      bool
}
```

### 6.3 查询命令的符号解析（v2 新增）

`refs/callers/impls` 接受：完整 `symbol_id`，或 `Name` / `pkg.Name` / `Type.Method`（模糊匹配 symbols 表）。
- 命中 1 个：直接执行。
- 命中多个：输出候选清单，退出码 2，提示用 `--id` 或 `--pkg` 收窄。
- 命中 0 个：退出码 2。
所有查询命令支持 `--json` 输出，便于脚本与 AI 工具调用。

---

## 7. 数据库 Schema（v2 修正）

```sql
CREATE TABLE metadata (key TEXT PRIMARY KEY, value TEXT NOT NULL);
-- schema_version, tool_version, go_version, build_tags, index_started_at

CREATE TABLE files (
    path TEXT PRIMARY KEY,        -- root 相对、正斜杠、大小写规范化
    size INTEGER NOT NULL,
    mtime_ns INTEGER NOT NULL,
    content_hash TEXT NOT NULL,
    language TEXT NOT NULL,
    pkg_path TEXT NOT NULL,
    indexed_at INTEGER NOT NULL
);
CREATE INDEX files_pkg ON files(pkg_path);

CREATE TABLE packages (
    pkg_path TEXT PRIMARY KEY,
    language TEXT NOT NULL,
    export_hash TEXT NOT NULL,
    deps TEXT NOT NULL,           -- JSON 数组
    ill_typed INTEGER NOT NULL,
    indexed_at INTEGER NOT NULL
);

CREATE TABLE symbols (
    id INTEGER PRIMARY KEY,
    symbol_id TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    qualified TEXT NOT NULL,
    normalized TEXT NOT NULL,     -- 写入时切分 camelCase/snake_case，供 aux 表
    kind TEXT NOT NULL,
    language TEXT NOT NULL,
    file TEXT NOT NULL,
    line INTEGER NOT NULL,
    col INTEGER NOT NULL,
    end_line INTEGER NOT NULL,
    signature TEXT,
    parent_id TEXT,
    exported INTEGER NOT NULL,
    pkg_path TEXT NOT NULL
);
CREATE INDEX symbols_name ON symbols(name);
CREATE INDEX symbols_pkg ON symbols(pkg_path);

-- 主 FTS：子串召回（列必须存在于 symbols）
CREATE VIRTUAL TABLE symbols_fts USING fts5(
    name, qualified,
    content='symbols', content_rowid='id', tokenize='trigram'
);
-- 辅助 FTS：短查询/词边界（normalized 为 symbols 真实列）
CREATE VIRTUAL TABLE symbols_fts_aux USING fts5(
    normalized,
    content='symbols', content_rowid='id', tokenize='unicode61'
);

-- 触发器（示例：主表；辅助表同理，替换列名）
CREATE TRIGGER symbols_ai AFTER INSERT ON symbols BEGIN
  INSERT INTO symbols_fts(rowid,name,qualified) VALUES (new.id,new.name,new.qualified);
  INSERT INTO symbols_fts_aux(rowid,normalized) VALUES (new.id,new.normalized);
END;
CREATE TRIGGER symbols_ad AFTER DELETE ON symbols BEGIN
  INSERT INTO symbols_fts(symbols_fts,rowid,name,qualified)
    VALUES('delete', old.id, old.name, old.qualified);
  INSERT INTO symbols_fts_aux(symbols_fts_aux,rowid,normalized)
    VALUES('delete', old.id, old.normalized);
END;
CREATE TRIGGER symbols_au AFTER UPDATE ON symbols BEGIN
  INSERT INTO symbols_fts(symbols_fts,rowid,name,qualified)
    VALUES('delete', old.id, old.name, old.qualified);
  INSERT INTO symbols_fts(rowid,name,qualified) VALUES (new.id,new.name,new.qualified);
  INSERT INTO symbols_fts_aux(symbols_fts_aux,rowid,normalized)
    VALUES('delete', old.id, old.normalized);
  INSERT INTO symbols_fts_aux(rowid,normalized) VALUES (new.id,new.normalized);
END;

CREATE TABLE refs (
    id INTEGER PRIMARY KEY,
    from_symbol_id TEXT,          -- 可为空（顶层初始化）
    to_symbol_id TEXT NOT NULL,
    file TEXT NOT NULL,
    line INTEGER NOT NULL,
    col INTEGER NOT NULL,
    kind TEXT NOT NULL,
    role TEXT NOT NULL
);
CREATE INDEX refs_to ON refs(to_symbol_id);
CREATE INDEX refs_from ON refs(from_symbol_id);

CREATE TABLE method_sets (
    type_symbol_id TEXT PRIMARY KEY,
    is_interface INTEGER NOT NULL,
    method_count INTEGER NOT NULL,
    tricky INTEGER NOT NULL,
    methods TEXT NOT NULL          -- JSON: [{name,fingerprint,sum}]
);
CREATE INDEX ms_count ON method_sets(method_count);

CREATE TABLE index_state (
    source TEXT PRIMARY KEY,       -- workspace 或文件路径
    revision TEXT NOT NULL,
    indexed_at INTEGER NOT NULL
);
```

Schema 要点：
- 一个数据库 = 一个构建配置（`build_tags/go_version` 记于 metadata）；切换配置需重建（`--full` 或自动检测后提示），不在单库内混存多配置。
- 方法集存**逐方法指纹**（JSON），查询在 Go 侧做子集判定；不用 uint64 掩码列（避免 SQLite 有符号 64 位溢出），`method_count` 仅作粗筛。
- 外部内容表删除必须用 `delete` 特殊形式；上线前跑 `INSERT INTO symbols_fts(symbols_fts, rank) VALUES('integrity-check', 1)` 校验。

---

## 8. Go 插件实现要点

### 8.1 加载（定向 + 分批 + 容错）

```go
cfg := &packages.Config{
    Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
          packages.NeedImports | packages.NeedDeps | packages.NeedTypes |
          packages.NeedSyntax | packages.NeedTypesInfo,
    Dir:   root,
    Tests: false,
    BuildFlags: []string{"-tags=" + buildTags},
}
pkgs, err := packages.Load(cfg, patterns...) // 全量 ./... ；增量传受影响包的 import path
```

- **增量必须定向**：传受影响包的 import path（或 `file=...` 模式），禁止增量时用 `./...`。
- **粒度为包**：无法只类型检查单文件；包内任一文件变更即重索引整包。
- **内存分批**：大仓按 go.mod / 目录分批 Load，逐批抽取后释放 `TypesInfo/Syntax` 引用，避免一次性加载全仓。
- **容错**：读取 `pkg.Errors` 与 `pkg.IllTyped`；即使有类型错误，仍从 `pkg.Syntax` 抽取语法级符号，跳过依赖类型的功能（方法集/签名精度），包标记 `ill_typed`。
- **Tests=false**：`_test.go` 不索引；callers 不含测试调用（文档注明；后续可加 `--tests`）。
- **路径规范化**：存 root 相对路径、正斜杠；Windows 大小写不敏感，键按小写化匹配。
- **确定性**：所有集合排序后写库；ID 由名字派生，保证同输入同输出。

### 8.2 符号抽取

- 遍历包级声明 + 类型字段/方法；`types.Info.Defs` 定位对象；名字型 ID（§2.3）。
- Kind：func/method/type/interface/struct/field/var/const。
- 签名用 `types.TypeString` 规范化；文档注释预留（SCIP）。
- 排除 `_`、init、局部变量（v1 不做局部符号）。
- 泛型方法用 `(*types.Func).Origin()` 归一（Go 1.19+ 可用）；ID 用名字，天然稳定。

### 8.3 引用抽取

- 遍历 `ast.Ident`：`Defs` 记定义、`Uses` 记使用。
- 进入 `FuncDecl/FuncLit` 维护函数栈，取最内层函数 ID 作 `from_symbol_id`。
- 记录所有 `obj.Pkg() != nil` 的对象（含同包未导出包级符号）；对同包包级目标同样入库以支持 callers。
- 识别 call：`CallExpr.Fun` 若为 `Ident` 或 `SelectorExpr`，用 `types.Info.Uses` 取目标；方法调用用 `types.Info.Selections` 的 `Obj()` 取方法对象。
- 目标若为外部符号（无定义行），仍记 `to_symbol_id`；输出标注 external。

### 8.4 方法集 / implements（v2 修正）

照 gopls methodsets 的**逐方法指纹**方案（源码实证）：
1. 对每个包级类型，取 `types.NewMethodSet`（含提升方法）的方法。
2. 每方法计算 `Fingerprint = "(params)(results)" 规范化串` 与 `Sum = checksum(name+fingerprint)`。
3. 存 `type_symbol_id, is_interface, method_count, tricky, methods[{name,fingerprint,sum}]`。
4. 查询接口 I 的实现者：
   - 取 I 的 `methods`（B）；SQL 用 `method_count >= |B|` 粗筛（|B| 为接口方法数）。
   - 逐个候选 T：要求 B 的每个方法在 T 中**同名且指纹相等**（`sum` 相等且 `fingerprint` 相等）。
   - 泛型（tricky）：指纹含类型参数，需结构统一匹配；v1 可先**不支持泛型接口精确判定**并标注，或仅做保守字符串相等（可能漏判）。
5. 局限（与 gopls 一致，文档化）：不索引函数内局部类型、匿名接口；结果不对称；依赖提升方法时需回溯声明包（v1 仅工作区内）。

### 8.5 导出摘要（剪枝）

- 对包 scope 所有 `Exported()` 声明规范化（名+类型+签名）计算 SHA-256。
- 写 `packages.export_hash`；增量时导出摘要未变 → 剪掉所有 importer。

### 8.6 外部符号与 impls 范围

- 引用到外部（标准库/依赖）的目标：记 ID，不建 symbols 行；查询输出 `external: <id>`。
- `impls` 默认仅支持**工作区内定义的接口**（否则缺 I 的方法集）。
- 可选 `--index-deps`：从依赖 export data 提取导出接口的方法集（标记 external），使 `impls io.Writer` 可用；默认关闭（P4）。

---

## 9. 增量索引流程

### 9.1 首次全量

1. 记录 `index_started_at = 当前墙钟`。
2. 按 go.mod/目录分批 `packages.Load`，逐包抽取。
3. **分批事务**写入（每 N 包或每包一事务），降低内存峰值、支持中断续跑；`files` 水位随事务更新。
4. 全部完成后写 `metadata.index_started_at`。

### 9.2 增量

```text
1. 记录 start = 当前墙钟
2. 全量 stat 受管目录（排除 .git/vendor/testdata/_*）
3. for each file:
   - 不在 files 表: 新文件 -> 标脏
   - 存在于磁盘、不在 files: 标脏
   - 从 files 表存在但磁盘消失: 删除该文件符号/引用（触发器清 FTS），删 files 行
   - stat 相同 且 mtime < 上次 index_started_at: 跳过
   - 否则算 SHA-256: 相同->更新 stat 跳过; 不同->标脏并更新 hash
4. go.mod/go.work 摘要变化 -> 全量路径核对 + 清空待处理队列 + 建议 --full
5. 脏文件 -> 受影响包集合（包粒度）-> 插件定向加载并重索引
6. 沿 import 反向图: 脏包 export_hash 变 -> 重索引直接 importer 并继续; 未变 -> 剪枝
7. 分批事务写入; 更新 files/index_state; 写 metadata.index_started_at = start
```

### 9.3 健壮性 checklist

- [ ] mtime 比较用 `>=`（相等即疑）。
- [ ] `file.mtime >= 上次 index_started_at` 强制哈希。
- [ ] 工具/Go 版本/build tags/插件集合变化 → 缓存整体失效（版本键）。
- [ ] 分支切换 → 全量路径核对，清幽灵条目。
- [ ] FTS 定期 `(symbols_fts, rank) VALUES('merge', 500)`。
- [ ] FTS 删除用 `delete` 特殊形式；定期 integrity-check（rank=1）。
- [ ] 事务失败回滚；水位与数据同事务，原子一致。
- [ ] 写库顺序/排序确定，保证幂等重跑结果一致。

---

## 10. CLI 设计

### 10.1 命令

```text
codemap index [path]      --full --tags=... --jobs=N --index-deps
codemap search <query>    --case-sensitive --fuzzy --regex --kind=... --limit=N --json
codemap refs <symbol>     --json
codemap callers <symbol>  --json
codemap impls <interface> --json
codemap status
```

配置优先级：flag > 环境变量 CODEMAP_* > .codemap.yaml > 默认。退出码：0 成功；1 错误；2 未找到/歧义。

### 10.2 三种搜索模式的执行策略（v2 明确）

| 模式 | 召回 | 过滤/排序 | 说明 |
|---|---|---|---|
| 默认（子串/前缀） | ≥3 字符走 trigram；1–2 字符走 aux（unicode61） | 大小写敏感时 Go 侧 `strings.Contains` 后过滤 | trigram 大小写不敏感，其召回是敏感查询的超集，后过滤正确 |
| `--fuzzy` | 不走 FTS，遍历 symbols（或按首字母预筛） | fzf-V2 打分（边界/驼峰加分、连续加分、gap 惩罚） | 10^5 符号量级可在毫秒级完成 |
| `--regex` | 不走 FTS，全表 `name REGEXP ?` | Go RE2 | 无索引，属全扫描；结果集大时用 `--kind`/`--limit` 收窄 |

注：大小写开关对 fuzzy/regex 分别传参给打分器/编译选项（`(?i)`）；默认不区分。

### 10.3 输出

- 文本表格为默认；`--json` 输出结构化（符号、位置、kind、引用列表），便于下游。

---

## 11. 测试策略

| 层级 | 内容 |
|---|---|
| 单元 | ID 派生与唯一性；objectpath 覆盖表对照；FTS quote；正则注册；方法集子集判定；指纹编码 |
| 集成 | 30–50 包 fixture（接口/实现/泛型/跨包调用/未导出符号）；index → search/refs/callers/impls 断言 |
| 增量 | 改函数体（导出摘要不变）仅重索引 1 包；改导出签名重索引 importer；touch 被哈希吞；删文件清幽灵；分支切换 |
| 幂等/确定性 | 同一输入二次索引，DB 内容（排序后）逐字节一致 |
| 错误容忍 | 含类型错误的包仍产出语法符号；不崩溃 |
| 性能 | 500 包合成仓：冷启动、改叶子/改底层公共包的重索引包数 |
| FTS 一致性 | 定期 integrity-check(rank=1)；短查询 1/2/3 字符 |

---

## 12. 分阶段计划

| 阶段 | 交付 | 验收 |
|---|---|---|
| P0 | CLI/config/core 模型与接口/storage schema+迁移 | status 建库；go build 通过 |
| P1 | Go 插件：加载（定向+分批+容错）、符号/引用/摘要抽取、分批事务 | fixture 全量 index；search/refs 可用 |
| P2 | FTS 路由（修好的双表）、regexp、fzf 打分、callers/impls、符号解析、--json | §11 集成测试通过 |
| P3 | 增量（stat/hash、导出剪枝、水位、全量核对）、确定性与幂等 | §11 增量/幂等测试通过 |
| P4 | 性能基线、SCIP 导出（可选）、--index-deps（外部接口 impls，可选）、CI | 性能数据、README 扩展指引 |

---

## 13. 风险与对策

| 风险 | 影响 | 对策 |
|---|---|---|
| objectpath 位置不稳/拒未导出 | 高 | v2 改用名字型 ID；objectpath 仅互操作 |
| 方法集仅存位图不可判定 | 高 | 存逐方法指纹；泛型标 tricky 并限缩 |
| 辅助 FTS 列不存在 | 高 | symbols 增真实 normalized 列 + Go 填充 |
| trigram 短查询 | 中 | 双表路由；1–2 字符走 aux |
| REGEXP 注册时机 | 中 | 进程初始化、查询前注册 |
| FTS 删除静默不一致 | 高 | delete 特殊形式 + integrity-check |
| mtime racy | 高 | 墙钟水位 + 内容哈希 |
| 分支切换幽灵条目 | 中 | go.mod/work 摘要触发全量核对 |
| callers 静态局限 | 中 | 文档化（接口分派/函数值/反射不可见） |
| impls 外部接口缺方法集 | 中 | 默认仅工作区接口；--index-deps 可选 |
| 大仓 Load 内存峰值 | 中 | 分批 Load + 及时释放 |
| go list 依赖模块缓存 | 中 | 先 go mod download；或 GOPACKAGESDRIVER（记录跨仓限制） |
| build tags 无法枚举 | 中 | 单库单构建配置，记 metadata，切换需重建 |

---

## 14. 依赖清单

| 依赖 | 版本 | 用途 | 许可证 |
|---|---|---|---|
| modernc.org/sqlite | v1.58.0 | 纯 Go SQLite + FTS5 | BSD-3-Clause |
| golang.org/x/tools | v0.53.0 | go/packages、go/types、objectpath（辅助） | BSD-3-Clause |
| spf13/cobra | v1.10.2 | 命令树 | Apache-2.0 |
| spf13/pflag | v1.0.10 | flag | BSD-3-Clause |
| spf13/viper | v1.21.0 | 配置 | MIT |
| （可选）sourcegraph/scip | 最新 | SCIP 导出 | Apache-2.0 |

本机 Go 1.27.4 满足全部最低版本要求。libc 版本由 go.sum 锁定，与 sqlite 的 go.mod 一致即可。

---

## 15. 审计证据附录

### 15.1 objectpath 覆盖（本机实验，x/tools v0.53.0）

```text
Foo        TypeName  path="Foo"          (导出类型)
Bar        Func      path="Foo.M0"       (方法，位置下标)
Foo.Field  Var       path="Foo.UF0"      (字段，位置下标)
foo        TypeName  path="foo"          (未导出类型: 有路径)
foo.method Func      path="foo.M0"       (未导出类型的方法: 有路径)
topLevel   Func      err="no path for non-exported func"   (未导出函数: 拒绝)
v          Var       err="no path for non-exported var"    (未导出变量: 拒绝)
c          Const     err="no path for non-exported const"  (未导出常量: 拒绝)
Generic    Func      path="Generic"      (导出函数)
t          Var       path="Generic.PA0"  (参数)
T          TypeName  path="Generic.T0O"  (类型参数)
localVar   Var       err="no path for local var"          (局部: 拒绝)
init       Func      err="func is not a method"           (init: 拒绝)
```

源码依据：objectpath.go 中 For() 的包级分支注释「Only exported objects (and non-exported types) have a path.」，未导出非类型对象直接返回错误。

### 15.2 同名字段与方法（本机实验）

```text
type T struct{ X int }
func (t T) X() {}
=> 编译错误: field and method with the same name X
```

故 `Type.Member` 在类型内唯一，名字型成员 ID 安全。

### 15.3 SQLite 行为（本机实验，modernc v1.58.0）

```text
create trigram fts:            ok
create aux(normalized) fts:    ok (建表不校验列)
rebuild aux:                   err: no such column: T.normalized   (外部内容列必须真实存在)
query aux:                     ok 但 0 行 (静默失败)
MATCH "get":                   count=1
MATCH "ge":                    count=0   (trigram 3 字符下限)
MATCH "ge"*:                   count=0
merge (ft):                    err: 2 values for 1 columns
merge (ft,rank):               ok
delete 特殊形式:               ok
regexp (查询前注册):           ok
```

### 15.4 methodsets 存储（源码实证，gopls v0.24.0）

- `gobMethod{Fingerprint string, Sum uint32, Tricky bool}`、`gobMethodSet{Mask uint64, Tricky bool, Methods []*gobMethod}`。
- `implements(x,y)`：非 tricky 用 `Mask` 子集 + `Sum/Fingerprint` 相等；tricky 用 `fingerprint.Matches` 做类型统一。
- 结论：只存位图无法完成精确判定，必须存逐方法指纹。

### 15.5 参考来源

1. gopls v0.24.0 源码：`internal/cache/{symbols,xrefs,methodsets,typerefs}`、`internal/golang/{call_hierarchy,references}.go`、`internal/fuzzy/`。
2. x/tools v0.53.0：`go/types/objectpath/objectpath.go`、`go/packages/packages.go`。
3. Go Blog《Scaling gopls for the growing Go ecosystem》(2023-09-08)。
4. SQLite FTS5 官方文档（trigram、external content、delete/merge 指令）。
5. Git `Documentation/technical/racy-git.txt`。
6. SCIP 规范与 scip-go 架构（Apache-2.0）；fzf algo 源码；hashicorp/go-plugin。

**合规**：移植 gopls 算法保留 BSD-3-Clause 声明并在致谢注明；SCIP 导出遵守 Apache-2.0 归属。许可证判断为技术性结论，不构成法律意见。