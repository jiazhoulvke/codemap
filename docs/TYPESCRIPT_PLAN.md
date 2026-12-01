# JS/TS 索引实现方案

> 状态：调研完成，待评审。依据：对 `dpo-one-frontend`（Next.js 14 + React，187 个 .ts/.tsx，TypeScript 5.6.3）的真实 tsserver 实测（2026-12-01）与 TypeScript / typescript-language-server 官方文档。

## 1. 结论与边界

### 1.1 能做什么、不能做什么

- **能做**：新增 `internal/languages/typescript` 插件，产出与 Go 插件完全相同的 `core.PackageIndex`，复用现有 storage/search/LSP/CLI/monitor，不改 core 契约。
- **不能做**：像 Go 用 `golang.org/x/tools` 那样在进程内 import TS 的语义引擎。TS 的编译器 API 是 JS API；TS7 的 `typescript/sync` 等入口仍从 JS/Node 调用；`typescript-go` 代码在 `internal/` 且仓库已归档，外部 Go 模块无法 import。
- **语义来源**：外部进程。TS ≤ 6 用 `tsserver`（自定义 JSON 协议，Node）；TS ≥ 7 用 `tsc --lsp --stdio`（标准 LSP，Go 二进制）。

### 1.2 必须接受的语义降级（写入 docs/LIMITATIONS.md）

1. `impls` 退化为**静态声明实现**：只认 `implements` / `extends` / `override` 等显式关系，不承诺结构化类型的"所有可能实现"。实测：对 `interface DPOActionsProps`，tsserver `implementation` 返回 0 条。
2. `callers` 基于 tsserver `callHierarchy` + 名称匹配候选边；函数值回调、动态分派、反射式调用覆盖不全（与 Go 静态调用图限制同类）。
3. 默认**不索引 node_modules / lib.d.ts**；依赖索引为 opt-in 且需范围限制。实测 `navto` 空查询返回 16438 个符号，绝大多数来自标准库。

## 2. 实测基线（真实项目）

| 指标 | 实测值 |
|---|---|
| 项目 | 187 个 .ts/.tsx，单一 tsconfig.json（paths `@/*`、moduleResolution=bundler） |
| TS 版本 | 5.6.3，`tsserver.js` 存在，`tsc --help` 无 `--lsp` |
| 打开 187 个文件 | 1.3 s |
| `definition` | 1–9 ms |
| `references` | 4–54 ms（`login` 跨文件 4 处） |
| `implementation` | 4–9 ms（函数有结果，接口 0 条） |
| `prepareCallHierarchy` / incoming / outgoing | 1–5 ms（`login` incoming 2 条） |
| `navto` 按名查询 | 10–60 ms |
| `navto` 空查询 | 188 ms / 16438 条（含大量 lib.d.ts） |
| `projectInfo` | 0.5 ms，正确解析到 tsconfig.json（非 inferred project） |

结论：查询性能完全够用；主要工程风险在符号过滤、项目边界、双协议映射。

## 3. 总体架构

```
internal/languages/typescript/
  plugin.go          LanguagePlugin 实现（Index 入口、包发现、并发调度）
  discover.go        tsconfig/package.json 解析 → 逻辑“包”（项目）列表
  symbols.go         tree-sitter 语法层：Symbol 抽取、name-based ID
  refs.go            语法层 Reference 候选边（含 FromSymbolID 函数栈）
  methodsets.go      interface/class 方法集（静态声明实现）
  summary.go         ExportHash / Files / Imports / IllTyped
  engine/
    engine.go        Engine 接口：Open/Query/Close
    tsserver.go      TS≤6：换行 JSON 协议客户端（seq/request_seq）
    ts7lsp.go        TS≥7：标准 LSP 客户端（Content-Length，0-based）
    detect.go        探测 tsc 版本，选择后端
    loc.go           位置/URI/offset 归一化（1-based ↔ 0-based，UTF-16 ↔ UTF-8）
  id.go              TS 符号 ID 规则
  filter.go          项目文件白名单、node_modules/lib.d.ts 过滤
```

- 核心/storage/search/CLI/LSP/monitor **不改**
- `cmd/codemap/main.go` 增加一行 blank import（与 Go 插件并列）
- `docs/THIRD_PARTY_NOTICES.md` 增加 TypeScript（Apache-2.0）、typescript-language-server（MIT，仅引用不打包）致谢

## 4. 关键设计

### 4.1 「包」的定义

Go 以 import path 为包；TS 没有完全等价物。采用**以 tsconfig.json 为逻辑包**：

- `PkgPath` = 相对 root 的 tsconfig 路径（如 `packages/api/tsconfig.json` → `tsconfig:packages/api`）
- 单 tsconfig 项目（如本调研项目）→ 单个逻辑包
- 无 tsconfig 的目录 → 不建索引（避免 inferred project 语义缺失）；或降级为纯语法包（需明确配置）
- monorepo 多个 tsconfig / project references → 多个逻辑包，`Summary.Imports` 记录 `references` 与 `paths` 别名解析出的依赖边

理由：`Incremental`、`PrunePackages`、`ExportHash`、`FindImporters` 都以包为粒度；用 tsconfig 粒度能直接复用，不必改 analyze 层。

### 4.2 符号 ID

沿用 name-based，避免 positional：

```
ts:<pkgPath>#<Name>                  顶层函数/类/接口/类型/变量
ts:<pkgPath>#<Type>.<Member>         类/接口成员
```

- 重载：同名函数按签名序号后缀区分，如 `ts:pkg#parse.2`，并在 Symbol.Signature 中保留完整签名
- 类型/值双空间：TS 中 `interface Foo` 与 `const Foo` 可共存 → ID 增加命名空间前缀 `type:`/`value:`，或合并为一个 Symbol 但 `Kind` 区分（推荐后者，减少查询歧义，二者同 ID 时取并集）
- 匿名/默认导出：`default` 符号用所在文件相对路径限定，如 `ts:pkg#<file>.default`
- **绝对禁止**用 tsserver 的位置（line/offset）直接当 ID —— 文件改动即失效，与 gopls `objectpath` 同理

### 4.3 两层边：候选边 → 精确边

1. **语法层**（tree-sitter，纯 Go）：遍历 AST 抽取所有声明与标识符引用，按名字匹配生成 `Reference` 候选边（`Kind: use/call/import`）。这一步不依赖任何外部进程，速度快、确定性强。
2. **语义层**（外部引擎）：对候选边抽样或全量调用 `definition`/`references`/`callHierarchy`，把"名字相同但实体不同"的边修正/剔除，并补上候选边找不到的跨文件边。

策略：
- 默认：**语法层全量 + 语义层按候选边批量校验**（按文件分批 `open`，每个候选位置一次 `definition`，比对返回的 target ID 是否与候选一致）
- `--precise`（可选增强）：对 Top-N 高频符号调用 `references`/`callHierarchy`，补齐别名导入、re-export 带来的遗漏边
- 语义引擎不可用时：退回纯语法索引并标记 `Summary.IllTyped=true`，不报错、不写半成品

### 4.4 引擎接口与双后端

```go
type Engine interface {
    Open(projectRoot string, files []string) error        // 批量 open
    Definition(loc Location) ([]Location, error)
    References(loc Location) ([]RefItem, error)
    Implementation(loc Location) ([]Location, error)
    PrepareCallHierarchy(loc Location) ([]CallItem, error)
    IncomingCalls(item CallItem) ([]CallItem, error)
    OutgoingCalls(item CallItem) ([]CallItem, error)
    NavTo(query string) ([]NavItem, error)                 // workspace symbol
    Close() error
}
```

- `tsserver.go`：seq 递增、request_seq 关联响应、换行 JSON、`open/change/close` 维护文件版本；位置 1-based
- `ts7lsp.go`：Content-Length 帧、`initialize/initialized/didOpen`、0-based、UTF-8 offset；复用与 codemap-lsp 相同的 JSON-RPC 帧处理（可抽公共包）
- `detect.go`：读项目 `node_modules/typescript/package.json` 与全局 `tsc --version`；≥7 走 LSP，≤6 走 tsserver；找不到则降级纯语法
- 进程失败/超时：每次查询带超时（建议 5s），连续失败 N 次则重启引擎并标记本轮降级

### 4.5 与现有增量体系对接

- 新增文件类型：`.ts .tsx .js .jsx .mts .cts`；跳过 `*.test.* *.spec.*` 与 `node_modules/`、`dist/`、`.next/`（与 Go 插件跳 `_test.go` 同理）
- `Detector.Scan` 现有 `filepath.Ext(path) != ".go"` 硬编码需扩展为"任意已注册插件的 Extensions() 并集"，否则 TS 文件根本进不了变更检测 —— **这是必须改的 core/incremental 层唯一一处**
- `AffectedPackages`：TS 文件 → 所属 tsconfig 包（由路径前缀匹配最近的 tsconfig），而不是 `go/packages.Load("file=")`
- `ExportHash`：导出声明的规范化签名（名字 + 参数/返回类型 + kind），稳定排序；文件变化但导出签名未变 → 不传播 importer
- 依赖索引 opt-in：默认只索引 workspace 的 tsconfig 包；开启时才索引 `paths` 指向的本地包，`node_modules` 仍默认排除

### 4.6 并发与资源

- tree-sitter 语法抽取按文件并行（参考 Go 插件 workerCount）
- 语义引擎单进程串行查询（tsserver 不保证并发安全），批量 `open` 后按序查询
- 大项目按 tsconfig 分片，多个引擎进程并行（上限 2–4，避免内存爆炸）
- 内存：tsserver `maxTsServerMemory` 默认 2GB，可通过 `CODEMAP_TS_MEMORY` 调整

## 5. 分阶段实施

| 阶段 | 内容 | 验收 |
|---|---|---|
| P0 | tree-sitter 语法层：Symbol/Reference/MethodSet/Summary 抽取；插件注册；不依赖引擎 | 对 187 文件项目建索引，能搜到定义符号，确定性写入 |
| P1 | tsserver 引擎：detect + 换行 JSON 客户端 + open/definition/references/callHierarchy/navto；候选边校正 | 真实项目上 `refs`/`callers` 与 tsserver 直查结果一致；引擎不可用自动降级 |
| P2 | 增量集成：Detector 扩展多语言、AffectedPackages 按 tsconfig 映射、ExportHash 传播 | 单文件改动增量 < 5s；无变更增量亚秒级（与 Go 当前水平一致） |
| P3 | TS7 LSP 后端 + 双版本矩阵 | TS5.6 与 TS7 两个样例项目均通过相同查询集 |
| P4 | 文档与限制：LIMITATIONS impls 降级、THIRD_PARTY、PERF 基线、TASKS | CI 全绿；文档与实现一致 |

## 6. 风险与缓解

| 风险 | 等级 | 缓解 |
|---|---|---|
| 符号 ID 冲突（重载/类型值双空间/同名） | 高 | 命名空间 + 签名序号；用 `definition` 返回位置反查 ID，禁止位置当 ID |
| `impls` 无法等价 | 高 | 静态 `implements/extends` 扫描 + 文档明确降级 |
| lib.d.ts / node_modules 淹没索引 | 高 | 项目文件白名单过滤；依赖默认不索引；`navto` 结果按白名单筛选 |
| TS5/TS6/TS7 双协议 | 中 | Engine 接口隔离；P1 先做 tsserver，P3 再做 LSP；位置归一化集中到 loc.go |
| 无 tsconfig 项目语义缺失 | 中 | 默认不建索引；纯语法降级需显式 opt-in 并标记 IllTyped |
| 外部进程崩溃/超时 | 中 | 每查询超时 + 连续失败重启 + 降级纯语法，绝不写半成品 |
| 增量 Detector 硬编码 .go | 中 | P2 第一件事改为插件扩展名并集，并补多语言单测 |
| tree-sitter 绑定选型 | 低 | 优先纯 Go 无 cgo 绑定（与 modernc sqlite 一致）；CI 在 Linux 跑 |

## 7. 不在本方案范围

- Vue/Svelte/Astro 等嵌入语言（需 TS7 content mapper，生态未稳）
- 编辑/补全/诊断（codemap 定位是只读浏览）
- 依赖的完整符号索引（默认不索引 node_modules；如需，另立任务限范围）
- 把 TS 源码复制进项目重写（许可与工程量均不合理）

## 8. 决策点（进入实现前需确认）

1. 第一期是否只支持 TS ≤ 6（tsserver），把 TS7 LSP 放到 P3？
2. `*.test.ts`/`*.spec.ts` 是否纳入索引？（建议：不纳入，与 Go 跳过 `_test.go` 一致）
3. 是否允许"无 tsconfig 项目"的纯语法降级？（建议：允许但显式 opt-in）
4. `impls` 降级是否接受？（建议：接受并写 LIMITATIONS）
