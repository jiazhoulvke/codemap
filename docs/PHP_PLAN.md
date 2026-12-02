# PHP 语言插件评估方案（P0 可行性 + 实施方案）

codemap 目前支持 Go 与 TypeScript/JavaScript（含 `.vue`）。本文评估新增 PHP 支持的复杂度与可行性，基于实际代码审查与 gotreesitter 实测，给出**已验证的事实、分级实施方案、风险清单、工作量估计**，供决策是否开工。

文中同时记录一个在调研中发现的既有 bug（LSP auto-update 的语言来源不一致，见 2.4），该 bug 影响所有靠自动识别的语言（含 TypeScript），与 PHP 实施解耦，已独立修复。

## 一、实测结论（已验证，非推测）

### 1.1 grammar 可用性

- gotreesitter 内置 `grammars.PhpLanguage()`，能完整解析 PHP AST：`namespace_definition`、`class_declaration`、`interface_declaration`、`trait_declaration`、`method_declaration`、`function_definition`、`const_declaration`/`const_element`、`property_declaration`/`property_element`、各类调用表达式。
- 结论：**parser 层无需预处理源码**（与 Vue 需要自己分块不同）。实测混合 HTML/PHP 文件时，`<?php ?>` 之外的 HTML 被解析为 `(text)` / `(text_interpolation)` 节点，但 PHP 代码的位置仍是整文件坐标，因此符号定位不受影响；该边界的 query 注意事项见「三、风险清单」。

### 1.2 FactProgram 不可用（关键差异）

- `grammars.DeclarationRules` 的规则表只有 `python`/`javascript`/`go`，**没有 PHP**。直接对 PHP 用 `FactProgram` 抽取得到 **0 个符号**。
- 但主包 re-export 了 `gotreesitter.DeclarationRule`（type alias 到 internal 包，字段全导出），外部可自定义规则。实测结果：

| 符号 | 自定义规则可否抽出 | 规则要点 |
|---|---|---|
| function / class / interface / trait | ✅ | `NameField:"name"`, `NameNodeType:"name"` |
| method | ✅ 但 container 为空 | 同上；**加 `ContainerPath`/`ContainerNameField` 会导致规则被 gate 校验静默丢弃** |
| property | ✅ | `NameField:"name"`, `NameNodeType:"variable_name"`（得到 `$name`） |
| const | ❌ | `const_element` 的 `name` 是无字段绑定的 named child，规则抓不到 |

- 结论：符号抽取需要**自定义规则 + 自建补充 query**（method container、const、namespace），不能照搬 TS 的 `FactProgram` 直抽路径。

### 1.3 引用 query 实测

- 泛化 `(name) @id` 误报极多：namespace 名、类名、参数名、局部变量名、函数名全部命中。
- 精准 query 验证可用：
  - `(function_call_expression (name) @id)` → 函数调用
  - `(member_call_expression (name) @id)` → `$this->foo()`
  - `(scoped_call_expression (name) @id)` → `C::baz()`（会同时捕获类名 `C` 与方法名 `baz`，需过滤）
  - `(object_creation_expression (name) @id)` → `new C()`
- 结论：引用层必须用**按调用上下文区分的 query**，并过滤掉 `scoped_call_expression` 里的类名捕获。

## 二、实施方案（推荐路径）

### 2.1 新建插件 `internal/languages/php`

文件结构对齐 typescript 插件（同构，但**不可直接复用**——TS 的 `extractSymbols`/`extractReferences`/`parsedSegment` 等均为包内未导出）：

- `plugin.go` — 实现 `core.LanguagePlugin` 四方法：`Name()="php"`、`Version()`、`Extensions()=[".php",".phtml"]`、`Index()`；同时实现 `Detector.LooksLike(root)`。

  `LooksLike` 的判定需要明确两条边界：

  1. **混合项目冲突（必须处理）**：`core.DetectLanguage`（`internal/core/detect.go:30-36`）除 `go` 优先外按插件名字典序，`"php" < "typescript"`。一个同时有 `composer.json` 与 `package.json`/`tsconfig.json` 的全栈仓库（如 Laravel + Vue）会被优先识别为 PHP，前端代码完全不索引。本阶段约定：**PHP 的 `LooksLike` 在根目录存在 JS/TS manifest（`package.json`/`tsconfig.json`/`jsconfig.json`）时返回 false**，把选择权交给 TypeScript；此类项目若要索引 PHP，须显式传 `--language php`（此时按单库单语言建索引，前端另行建库）。实施时需在 `lsp/config_test.go` 加一个"混合清单 → typescript"的用例锁定该行为。
  2. **无 composer.json 的遗留项目**：TS 插件在 manifest 缺失时会遍历源码文件兜底（`typescript/plugin.go:40` 起）。PHP 本阶段**不做源码兜底**（PHP 脚本目录缺乏可靠特征，误判代价高）；没有 `composer.json` 的纯脚本项目必须显式 `--language php`。这是刻意取舍，需写入 README 的自动识别说明。
- `grammar.go` — `php.Language()` + 自定义 `DeclarationRule` 表（见 1.2）。
- `discover.go` — 扫描 `composer.json` 作为逻辑包锚点（仿 TS 的 `discoverProjects`）。
- `id.go` — 符号 ID `php:<pkg>#<Name>` / `php:<pkg>#<Type>.<Member>`；`packageID` 生成规则必须与增量层镜像一致。
- `symbols.go` — `FactSet` → `core.Symbol`；用 scoped query 补 method 的 container。实测 `method_declaration` 的直接 `Parent()` 是 `declaration_list`（不是 class 节点），必须沿 `Parent()` 再上溯一级才能拿到 `class_declaration`/`interface_declaration`/`trait_declaration` 的 `name` 字段。若只看直接 parent 会得到空 container，方法 ID 退化为 `php:<pkg>#greet` 而非 `php:<pkg>#C.greet`，`impls`/`refs` 归属随之失效——单测必须断言 method ID 含类型前缀。
- `const.go`（或并入 symbols）— 用 query `(const_element (name) @n)` 补常量符号；namespace 用 `(namespace_definition (namespace_name (name) @n))` 作为可选前缀。
- `refs.go` — 按 1.3 的精准 query 建候选边，复用 TS 的"包级符号表 + 名字匹配 + enclosingSymbol 去重"思路。
- `summary.go` — 对齐 TS 的 ExportHash 计算与包级文件列表（用于增量剪枝）。
- `methodsets.go` — 对齐 TS 的 `extractMethodSets`（`typescript/methodsets.go:13-61`）：它只从 `facts.Declarations` 中收集**显式声明**的方法/字段，按 container 分组产出 `core.MethodSet`；与 ExportHash、package 级符号去重是三件独立的事，不要混改。注意：TS 该实现不建模继承，`IsInterface` 硬编码为 `true`（详见「五、明确不做」中关于 `impls` 的说明）。

### 2.2 注册链路（必改）

- `cmd/codemap/main.go` 与 `cmd/codemap-lsp/main.go` 各加一行 blank import `internal/languages/php`。
- `internal/lsp/config_test.go`、`internal/incremental/detector_test.go` 的 blank import 补 php（否则自动识别/增量的 PHP 测试无效）。
- **不要**改 `internal/core/detect_test.go` 的 import（它依赖"未注册语言包"的假设）。

### 2.3 增量层（最易漏的隐藏依赖）

1. **`AffectedPackages`（`internal/incremental/packages.go:92-125`）**：新增/修改的 `.php` 若不在 files 表，会回落到 Go 的 `packages.Load("file=...")` 而得到空 pkg → 静默漏更新。必须新增 `isPHP(rel)` 与 `composerPackage(root, rel)`（仿 `tsconfigPackage` 的向上找配置 + Rel 归一），并与插件 `id.go` 的 `packageID` **逐字符镜像**。
2. **manifest 全量重建**：`RecordManifests`（`packages.go:16-33`）、`IsManifestChange`（`:172-180`）、`detector.go:198-214` 三处需把 `composer.json`/`composer.lock` 纳入；新增/删除 composer.json 会改变包集合，必须触发全量重建以清除幽灵包。
3. **monitor `relevant()`（`internal/monitor/monitor.go:67-84`）**：当前硬编码 `.go`，`.php`（以及 `.ts`）变更根本不触发 monitor 更新。改为从 `core.All()` 收集所有插件扩展名（推荐，顺带修复 TS），或至少白名单加 `.php`/`composer.json`。
4. **测试文件排除（本阶段明确决策：不排除）**：PHPUnit 的 `*Test.php`/`*Tests.php` 与 `tests/` 目录是默认约定，但本阶段**索引所有 `.php` 文件**，与"不索引 Go `_test.go`"的规则不同——理由是 PHP 测试类也是有价值的符号来源，且排除会让包依赖图不完整。因此 `detector.go:103-116` 的 `isNonIndexedTest` **无需改动**。若将来改为排除，必须同时在该函数的后缀列表加入 `Test.php`/`Tests.php`，否则被排除文件每次增量都当"新增"，触发无谓重建——这一耦合关系必须记住。
5. `vendor/` 已在 `detector.go:148-156` 的排除列表，无需额外改。

### 2.4 配置与 LSP（字符串自然支持，但有潜在 bug）

- `config.Config.Language` 是自由字符串，`--language php` 自然可用；`selectPlugin` 用 `core.Get(name)` 查找，**无需改核心**。
- 文案更新：`internal/cmd/root.go:34`、`internal/lsp/config.go:43` 的 `(go, typescript)` → `(go, typescript, php)`；README 同步。
- **既有 bug（用户已确认顺带修复，独立于 PHP 实施）**：`internal/lsp/autoupdate.go:63` 用 `base.Language`（来自 `baseconfig.Load(nil)`，默认 "go"），而 `internal/lsp/monitor.go:69` 用 `s.cfg.Language`（已自动检测）。靠自动识别的语言（含 TS 与未来的 PHP）若不显式传 `--language`，auto-update 会以 `language="go"` 写入并与索引元数据冲突 → `verifyConfig` 拒绝更新。修复：统一为 `s.cfg.Language`（保留显式参数优先语义），并补单测验证 auto-update 与 monitor 的 Config 语言来源一致。独立提交，不依赖 PHP 插件。

### 2.5 `--precise` 降级

- `--precise` 是全局 flag，但唯一消费方是 TS 的 `typescript/precise.go`（tsserver 专有）。PHP 的 `Index` 不读 `req.Config["precise"]`，天然忽略即可，无需代码改动。
- 文档注明 `--precise` 仅对 TypeScript 生效。

### 2.6 测试与文档

- 单测模式沿用 TS：`t.TempDir()` + `writeFile` helper，直接调 `p.Index()` 断言符号/引用/Summary.Files。
- 重点测试：class/interface/trait/function/method/property 符号、method container 补全、const 补全、四种调用 query 的精准引用、`LooksLike(composer.json)`、`packageID` 与 `composerPackage` 镜像一致。
- 端到端：`testdata/phpfixture/`（composer.json + src/*.php）建索引 + 查询 + 增量修改。
- 文档：`README.md`（首段/自动识别规则/参数表/局限）、`docs/LIMITATIONS.md`（新增 PHP 节；顺带修正"第一期仅 Go"的过时表述）、`docs/TASKS.json`（追加 PHP phase）、`docs/THIRD_PARTY_NOTICES.md`（gotreesitter PHP grammar 许可证登记）、可选 `docs/PHP_PLAN.md`；`AGENTS.md` 当前"single Go plugin"表述已过时，宜同步修正。

## 三、风险清单

| 风险 | 等级 | 说明与缓解 |
|---|---|---|
| `ContainerPath` 被 gate 静默丢弃 | 高 | method/property 规则加容器字段后规则整体消失 → 符号丢失。缓解：只用基础规则抽符号，container 由独立 scoped query 在符号层补全；单测必须断言 method 的 ID 含 `Type.` 前缀。 |
| `packageID` 两侧漂移 | 高 | `php/id.go` 与 `incremental/packages.go:composerPackage` 是两份镜像代码，任一改错都会让增量更新静默失效。缓解：用一个共同的字符串规则约定 + 交叉测试（让增量算出的 pkg 必须能在插件的 groups 里匹配到）。 |
| monitor `relevant()` 漏掉 PHP | 高 | 不改则 PHP 自动增量形同虚设（TS 也受此影响）。缓解：改为从插件注册表收集扩展名，并加单测。 |
| 泛化引用 query 误报 | 中 | `(name) @id` 会把 namespace/参数/局部变量当引用。缓解：只用四种精准 call query；`scoped_call_expression` 捕获中过滤类名；保留 `--precise` 不可用的说明。 |
| 混合 HTML/PHP 文件 | 中 | 实测 grammar 返回的字节/行列已是整文件坐标（`<?php ?>` 前的 HTML 行也算在内），因此复用 `fullStarts`/`offset` 框架时 `offset=0` 即可。但 HTML 部分会被解析为 `(text)` / `(text_interpolation)` 节点：当前精准 call query 不会命中它们，若日后放宽为泛化 query（如 `(name) @id`），HTML 文本可能被误当标识符。实施时坚持 1.3 的精准 query，不为覆盖短标签/内联表达式而放宽。 |
| LSP auto-update 语言不一致 | ~~中~~ 已解决 | 自动识别的 PHP 项目被 verifyConfig 拒绝更新。已于调研阶段独立修复：`autoupdate.go` 改用 `s.cfg.Language`（与 `monitor.go` 一致），并补 `TestAutoUpdateConfigUsesResolvedLanguage`；该修复惠及现有 TypeScript 项目。PHP 实施时无需再处理。 |
| 动态特性覆盖不了 | 低（固有） | `__call`/`__get`、变量函数名、反射、`call_user_func` 静态分析不可见。缓解：写入 LIMITATIONS。 |

## 四、工作量估计（P0 范围）

| 阶段 | 内容 | 估计 |
|---|---|---|
| A | 插件骨架 + 自定义 declaration rules + 符号抽取（含 container/const 补充） | 0.5~1 天 |
| B | 引用 query + 候选边 + summary/methodsets + dedup | 0.5~1 天 |
| C | composer 项目发现 + id/packageID 镜像 + 增量层三处改动 + monitor relevant | 0.5~1 天 |
| D | 测试（插件/增量/端到端）+ 文档 + CI | 0.5 天 |
| **合计** | **P0 可用版本** | **约 2~3.5 天** |

不包含：`--precise` 对接 phpactor/intelephense（需新写通用 LSP 客户端，另立任务，估计 2~4 天）。

## 五、明确不做（P0）

- `--precise` 对 PHP 生效（需 phpactor / intelephense LSP + 通用 LSP 客户端）。
- PHP 动态特性（魔术方法、变量函数、反射）的精确引用。
- `.phtml` 之外的模板引擎（Blade/Twig/Smarty）——若需要应按 Vue 的分块思路另立任务。
- **继承关系与 `impls` 的完整语义**：PHP 的 `extends` / `implements` 分别落在 `base_clause` / `class_interface_clause` 节点（实测确认），本阶段不抽取这些关系。与 TypeScript 插件一致（`typescript/methodsets.go` 不建模继承、`IsInterface` 硬编码 `true`），PHP 的 `impls` **只能返回显式声明了对应方法的类型**，不能回答"某接口的所有实现类"这类问题。若后续需要 Laravel contracts 风格的接口→实现查询，需扩展 MethodSet 建模并另立任务。

## 六、验证清单

1. `gofmt -l .` 无输出；`go vet ./...`、`go build ./...`、`go test ./...` 全绿。
2. 插件单测：符号（含 method container/const）、四类调用引用、LooksLike、过滤规则。
3. 增量单测：`.php` new/modified/deleted、`composerPackage` 与 `packageID` 一致、composer.json 变更触发全量重建、monitor relevant 接受 `.php`。
4. 端到端：`testdata/phpfixture` 建索引 → `search`/`refs` 命中 → 修改后增量可查 → 新增 composer.json 触发全量重建。
5. LSP 通用回归（非 PHP 专项，见 2.4 与风险表：语言来源 bug 已独立修复）：靠自动识别语言的仓库启动后，auto-update 与 monitor 均能通过 verifyConfig 并更新索引；PHP 实施时直接复用该能力，无需为 PHP 单独改 LSP 语言逻辑。
6. 混合清单回归：根目录同时有 `composer.json` 与 `package.json` 时，自动识别选中 `typescript`（锁定 2.1 的冲突处理约定）。

## 七、关键文件清单

**PHP 实施时需改**：
`cmd/codemap/main.go`、`cmd/codemap-lsp/main.go`、`internal/incremental/packages.go`、`internal/incremental/detector.go`、`internal/monitor/monitor.go`、`internal/cmd/root.go`、`internal/lsp/config.go`、`README.md`、`docs/LIMITATIONS.md`、`docs/TASKS.json`、`docs/THIRD_PARTY_NOTICES.md`，以及新建 `internal/languages/php/*`、`testdata/phpfixture/`

**无需改**：`internal/core/{plugin,registry,detect}.go`、`internal/config/config.go`、`internal/analyze/orchestrator.go`（元数据字符串自然支持）、`internal/lsp/config.go:detectLanguageForRoot`（自动识别框架已泛化）
