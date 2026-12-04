# Python 语言插件评估方案（P0 可行性 + 实施方案）

codemap 目前支持 Go、TypeScript/JavaScript（含 `.vue`）与 PHP。本文评估新增 Python 支持的复杂度与可行性，基于实际代码审查与 gotreesitter 源码级验证，给出**已验证的事实、分级实施方案、风险清单、工作量估计**，供决策是否开工。

## 一、实测结论（已验证，非推测）

### 1.1 grammar 与规则可用性（比 PHP 省事）

- gotreesitter v0.58.0 自带 Python grammar：独立子包 `grammars/python.Language()`（`python/python.go:21-22`，`init()` 注册 external scanner + blob）与 `grammars.PythonLanguage()` blob 入口（`embedded_grammars_gen.go:773`，**无构建标签，普通构建即可用**）。两者都可用，**推荐子包只是与 PHP 插件写法一致**（`php/grammar.go:5`）；注意子包自身有 `//go:build !grammar_subset || grammar_subset_python` 标签，若启用 `grammar_subset` 且非 `grammar_subset_python` 时子包不可用，此时应改用 blob 入口。
- 与 PHP 不同，**grammar 自带声明/签名/调用规则**：`grammars.DeclarationRules(entry)`、`grammars.SignatureRules(entry)`、`grammars.CallArgumentRules(entry)` 均有 python 条目（`fact_declarations.go:13-14,113,159`）。无需像 PHP 那样自定义 `DeclarationRule`。

### 1.2 顶层函数必须启用 FactSignatures（关键差异）

- `pythonDeclarationRules()`（`fact_python.go:23-49`）：仅覆盖
  - module 级 `assignment` → Kind `variable`（含解包、链式赋值）
  - `class_definition` → Kind `type`/Shape `class`（module 与 block 两种祖先）
  - **block 内** `function_definition` → Kind `method`（带 `ContainerPath`）
  - **没有 module 级 `function_definition` 规则**。
- `pythonSignatureRules()`（`fact_python.go:63-78`）：`row("function", nil, false)` 覆盖**顶层函数**；另有两条 `row("method", ..., true)` 覆盖 block/装饰器内方法。
- **关键机制：first-match-wins**。`Ancestors:nil` 的 `row("function")` 事实上匹配任意 `function_definition`（`MatchesAncestors` 对空 path 直接返回 true），但 `signatures.walk` 对每个节点在首条匹配规则后 `break`（`internal/syntaxfacts/signatures.go:310`）。因此类内方法由前面的 `row("method",...)` 优先命中、Container 正确；顶层函数仅由 `row("function", nil, false)` 命中。**不要向 `SignatureRules` 前面追加自定义兜底规则**，否则会抢先命中类内方法，产出无 Container 的 ID。
- 结论：**必须开 `FactDeclarations | FactSignatures`**。只开 `FactDeclarations` 会丢掉全部顶层 `def`。这是与 PHP（只用 `FactDeclarations`）最关键的区别。
- Container 由规则的 `ContainerPath` 自动填入**点分路径**（嵌套类 `Outer.Inner.method`），**不需要像 PHP 那样用 `Parent()` 上溯**。

### 1.3 其他实测事实

- `gotreesitter.ExtractImports(tree)` 支持 python（`imports.go:51-73,343-357`）：识别 `import_statement`/`import_from_statement`/`future_import_statement`，返回 `ImportRef{Path, From, Relative, Name, Alias, Wildcard, StartByte, EndByte}`。可直接复用做依赖 BFS，比 TS/PHP 自写 query 更准。
  - 注意：`from x import y` 时 `Path` 被拼为 `x.y`，包级解析应使用 `From`；`Relative>0` 是相对导入，需按当前文件目录解析。
  - 性能特征：`extractPythonImportNode`（`imports.go:343-357`）对每个 import 节点取 `n.Text(source)` 后**二次解析**（`extractPythonImportsFromSourceWithReport`）。大项目（site-packages 数千文件、每文件数十 import）下这部分开销需在实测中关注，必要时改为一次性对整文件调用 `ExtractImportsFromSource` 或对 BFS 种子只扫顶层文件。
- 调用节点是 **`call`**（不是 TS 的 `call_expression`），引用 query 不能照搬 TS。
- Python 无 const：模块级赋值产出 Kind `variable`；`obj.attr=1`、`lst[0]=2` 不产出声明（规则要求 `NameNodeType: identifier`）。
- `.pyi`（类型存根）与 `.py` 使用同一套 python grammar（gotreesitter 的 `linguist_gen.go:1154` 也有该映射，但**项目不使用 linguist 自动选 grammar**——扩展名由各插件自己的 `filter.go` 声明、grammar 由插件显式传入）。Python 插件需在 `codeExtensions` 显式加 `.pyi` 并用 `python.Language()` 解析；同名 `.py`/`.pyi` 会产生**符号 ID 冲突**，需定义优先级。
- `grammars.DeclarationRules/SignatureRules` 的 gate 校验：用 `entry.Name` 查表（必须精确为 `"python"`，`strings.TrimSpace` 后匹配），`entry.Language` 必须非 nil 且与规则表格对应的 grammar 一致（gate 用 `factGrammar(lang)` 校验每个规则的 symbol/field，不匹配则逐条丢弃；并不要求与传给 `NewFactProgramWithOptions` 的是同一实例，但用同一实例最稳妥）。**Name 错或 Language 不对会静默返回空规则 → 0 符号且无报错**，是最致命的失败模式。

## 二、实施方案（推荐路径）

### 2.1 新建插件 `internal/languages/python`

文件结构对齐 PHP/TS 插件（同构，但有 Python 特化）：

| 文件 | 职责（可复用模板） |
|---|---|
| `plugin.go` | `init(){core.Register(&Plugin{})}`，四方法 + `LooksLike`，`Index`/`StreamIndexPaths`/`StreamIndex`/`buildGroups`/`discoverCodeFiles`/`indexPackage`（两遍扫描，依赖包单遍只抽符号）。模板：`php/plugin.go` |
| `grammar.go` | `language() = python.Language()`；`newFactProgram()` 用 `FactDeclarations\|FactSignatures` + `WithDeclarationRules(grammars.DeclarationRules(entry))` + `WithSignatureRules(grammars.SignatureRules(entry))`。`entry := grammars.LangEntry{Name:"python", Language: func(){return lang}}`。模板：`typescript/grammar.go` |
| `symbols.go` | 合并 `facts.Declarations` + `facts.Signatures` → `core.Symbol`；按 ID 去重并"签名富化优先"；顶层函数来自 Signatures。模板：`typescript/symbols.go` |
| `id.go` | `python:<pkg>#<Name>` / `python:<pkg>#<Type>.<Member>`；`packageID`：`pyproject.toml` → `pyproject` / `pyproject:<rel>`；`kindOf`。模板：`php/id.go` |
| `refs.go` | `(call function: (identifier) @id)` 与 `(call function: (attribute attribute: (identifier) @id))` 精准 query + 包级符号表名字匹配 + `enclosingSymbol`。模板：`php/refs.go` |
| `discover.go` | `pyproject.toml` 主锚点（回退 `setup.py`/`setup.cfg`），`configForFile`、`relativeTo`。模板：`typescript/discover.go` |
| `deps.go` | `site-packages`/`venv` 包锚点发现（`*.dist-info/METADATA`、`*.egg-info/PKG-INFO`、顶层单文件模块）、模块名解析（点分/相对/src layout）、BFS、`wantsIndexDeps/depDepthLimit`。模板：`typescript/deps.go` + `php/deps.go` |
| `filter.go` | `.py`/`.pyi`；`isCodeFile` 排除 `__pycache__`/`.git`/`venv` 等；`.py/.pyi` 同 stem 去重（`.py` 优先）。模板：`typescript/filter.go` |
| `summary.go` | **必须用 TS 版签名** `buildSummary(pkgPath, files, parts, imports, illTyped)`——PHP 版硬编码 `Imports: []string{}`，会破坏增量传播。模板：`typescript/summary.go`。**注意**：TS 的 `summaryParts` 只含 `d.Name+" "+d.Kind+" "+d.Shape`（`typescript/plugin.go:288`），不含签名；Python 必须在此基础上把 `SignatureFact` 的签名文本也加入 parts（如 `s.Name+" "+s.Kind+" "+s.Signature`），否则修改函数参数不会改变 ExportHash、增量剪枝会跳过 importer（PHP 审查修复 #2 同类问题）。 |
| `methodsets.go` | 从 Facts 的 `type`/`method`/`field` 按 Container 建 MethodSet；不建模继承，`IsInterface=true`。模板：`typescript/methodsets.go` |
| `position.go` / `warn.go` | 逐字复制 PHP 版 |
| `plugin_test.go` / `plugin_deps_test.go` | fixture 测试，见 2.6 |

### 2.2 包边界与依赖策略

- **工作区锚点**：`pyproject.toml`（PEP 621 `[project].name`，含 src layout 配置）为主；无 pyproject 时回退 `setup.py`/`setup.cfg`。`requirements.txt` 只作依赖声明/manifest 信号，**不作包边界**。无锚点的 `.py` 进 `syntactic` 兜底包。
- **依赖目录**：`venv`/`.venv`/`site-packages` 参考 TS `node_modules`、PHP `vendor` 做 BFS 深度限制。**Python P0 依赖默认深度 2**（插件内 `min(depDepthLimit(req), 2)`，不改全局 `config.DefaultDepDepth`），避免 venv 递归爆炸。
- **模块名解析**：`ImportRef.Path`/`From` 取首段（点分 `pkg.sub` → `pkg`），归一化 `lower()` + `[-_.]+` → `-`（PEP 503）；`Relative>0` 视为工作区内相对导入，不打 dep 边。发行包名与顶层模块名可能不一致（如 PyYAML→yaml），P0 用包目录名 + 顶层 `.py` 文件名作模块候选名集合。
- **`.py/.pyi` 优先级**：同目录同 stem 时索引 `.py` 跳过 `.pyi`；仅存在 `.pyi` 时索引它。避免同名符号 ID 冲突与 `WritePackages` 互相覆盖。

### 2.3 注册链路（必改）

- `cmd/codemap/main.go`、`cmd/codemap-lsp/main.go` 各加一行 blank import `internal/languages/python`（字典序插在 php 与 typescript 之间）。
- `internal/cmd/root.go:34`、`internal/lsp/config.go:43` 文案 `(go, typescript, php)` → `(go, typescript, php, python)`。
- `internal/incremental/detector_test.go`、`internal/monitor/monitor_test.go`、`internal/lsp/config_test.go` 的 blank import 补 python（否则测试环境不注册，自动识别/扩展名断言失效）。
- **不要**改 `internal/core/detect_test.go` 的 import（它依赖"未注册语言包"的假设）。
- `LooksLike` 让位策略：`core.DetectLanguage` 除 go 优先外按名字典序（`php` < `python` < `typescript`）。Python `LooksLike` 检查 `pyproject.toml`/`setup.py`/`setup.cfg`；发现 `go.mod`/`package.json`/`tsconfig.json`/`jsconfig.json`/`composer.json` 时返回 false（让位更老牌插件），无清单但有 `.py` 不做源码兜底；混合项目须显式 `--language python`。

### 2.4 增量层（最易漏的隐藏依赖）

- `internal/incremental/packages.go`：
  - `RecordManifests`、`IsManifestChange` 加 `pyproject.toml`/`setup.py`/`setup.cfg`/`requirements.txt`。
  - `AffectedPackages` 新增 `isPython(c.Path)` 分支 + `pyprojectPackage(root, rel)`（与插件 `packageID` 逐字符镜像），避免 `.py` 落到 `packages.Load` 得空 pkg。
  - 新增 `isPython`（`.py`/`.pyi`）、`pyprojectPackage`（site-packages 内 → `dep:<name>`；否则向上找锚点 → `pyproject`/`pyproject:<rel>`；无 → `syntactic`）。
- `internal/incremental/detector.go:199` 的 manifest switch 同步（三处必须完全一致，漏一处则变更检测失效）。
- `internal/monitor/monitor.go:71-73` manifest 白名单同步；扩展名部分已通过 `core.All()` 自动覆盖，无需改代码。
- `isNonIndexedTest`（`detector.go:103-116`）**不改**：P0 索引所有 `.py`（含 `test_*.py`），与 PHP 决策一致。

### 2.5 `--precise` 与 LSP

- `--precise` 是全局 flag，唯一消费方是 TS 的 tsserver（`typescript/precise.go`）。Python 的 `Index` 不读 `req.Config["precise"]`，天然忽略；文档注明仅 TypeScript 生效。
- LSP auto-update 语言一致性已由 PHP 实施时的独立修复（`autoupdate.go` 用 `s.cfg.Language`）覆盖，Python 无需改逻辑；测试加一条"自动识别为 python 的 workspace 启动 LSP 后 auto-update 不被 verifyConfig 拒绝"。

### 2.6 测试与文档

- fixture `testdata/pythonfixture/`：`pyproject.toml` + `src/demo/{__init__,core,widgets,widgets.pyi}.py` + `tests/test_core.py` + `venv/Lib/site-packages/{requests-2.0.dist-info/METADATA,requests/__init__.py,yaml.py}` + `requirements.txt`。
- 关键断言：顶层函数存在（`python:pyproject#helper`，来自 Signatures）、method container 点分路径、嵌套类 ID、签名文本非空且随参数变化改变 ExportHash、`caller()` 调用产生 `ToSymbolID=helper` 的边、`import` 不产生边、`.py/.pyi` 同 stem 只一个符号、MethodSet 不含继承方法、`LooksLike` 让位、deps 深度与 `Summary.Imports`。
- 文档：`README.md`（自动识别规则/参数表/局限）、`docs/LIMITATIONS.md`（Python 节）、`docs/TASKS.json`（追加 phase）、`docs/THIRD_PARTY_NOTICES.md`（gotreesitter 已登记，补一句 Python grammar 说明）、`AGENTS.md`（three plugins → four plugins）。

## 三、风险清单

| 风险 | 等级 | 说明与缓解 |
|---|---|---|
| grammar gate 静默丢弃规则 | 高 | `LangEntry.Name` 必须精确 `"python"` 且 `Language` 返回同一实例，否则 `DeclarationRules/SignatureRules` 返回空 → 0 符号无报错。缓解：严格按模板构造 + 单测断言符号数 ≥ N |
| 只开 FactDeclarations 丢顶层函数 | 高 | 顶层 `def` 仅由 SignatureRules 覆盖。缓解：两个位都开 + 单测断言顶层 `helper` 存在 |
| 规则顺序被破坏导致 ID 退化 | 中 | `Ancestors:nil` 的顶层函数规则会匹配任意 `function_definition`；gotreesitter 的 first-match-wins（`signatures.go:310` 的 `break`）使类内方法被前面的 `row("method")` 正确命中。缓解：不要向 `SignatureRules` 前面追加自定义兜底规则；直接用 Fact 的 `Container`，不要用 `Parent()` 手拼 |
| `packageID` 与 `pyprojectPackage` 漂移 | 高 | 增量更新静默失效。缓解：共同规则约定 + 交叉测试 |
| manifest 三处不同步 | 高 | 变更检测失效、幽灵包残留。缓解：三处同批修改 + 单测 |
| 检测顺序 `php < python < typescript` | 中 | 混合项目误判。缓解：Python LooksLike 主动让位 + 显式 `--language python` |
| `.py/.pyi` 双写 | 中 | 符号 ID 冲突、`WritePackages` 覆盖。缓解：discover 阶段去重（`.py` 优先）+ 单测 |
| venv 递归爆炸 | 中 | 索引时间/内存失控。缓解：依赖深度上限 2 + dist-info 只取顶层 |
| 被装饰的顶层函数漏抽 | 中 | `row("function", nil, false)` 的 `Ancestors:nil` 是否覆盖 `decorated_definition` 未实测。缓解：fixture 加 `@decorator def top()`，若不命中则补规则/query 兜底 |
| 测试二进制 blank import 遗漏 | 低 | 自动识别/扩展名测试假绿。缓解：三个测试文件补 import |

## 四、工作量估计（P0 范围）

| 阶段 | 内容 | 估计 |
|---|---|---|
| A | 插件骨架 + grammar 最小链路（先验证能抽出顶层函数） | 0.5 天 |
| B | symbols + summary + methodsets + `.py/.pyi` 去重 | 0.5 天 |
| C | refs（精准 call query + 符号表匹配） | 0.5 天 |
| D | discover + deps（dist-info 锚点 + BFS + src layout） | 1 天 |
| E | 隐藏依赖同步（增量/manifest/monitor/检测/文案/文档） | 0.5 天 |
| F | 测试（fixture + 单测 + 端到端 + CI） | 1 天 |
| **合计** | **P0 可用版本** | **约 4 天** |

## 五、明确不做（P0）

- 类型推断 / PEP 484 注解驱动的精确引用；`--precise` 对 Python 无效。
- 动态分派：`getattr`/`__getattr__`/`callable()`/函数值调用/装饰器运行时替换。
- 继承与完整 `impls`：`class Child(Base)` 的 extends 不抽取（与 TS/PHP 一致，`IsInterface=true`，MethodSet 只含显式方法）。
- 跨包/跨模块引用解析：依赖只索引符号供搜索，不建跨包 ref 边。
- 虚拟环境全量递归索引：只索引可达深度 ≤ 2 的锚定包 + 顶层单文件模块；venv 内 tests/examples 不索引。
- Jupyter notebook（`.ipynb`）：可后续按 Vue 分块思路另立任务。
- `requirements.txt` 版本约束语义 / lockfile 解析：只作 manifest 变更信号与可选 BFS 种子。
- PEP 562 `__getattr__`、metaclass、descriptor 协议。

## 六、验证清单

1. `gofmt -l .` 无输出；`go vet ./...`、`go build ./...`、`go test ./...` 全绿。
2. 插件单测：顶层函数/类/方法/嵌套类符号、method container 点分路径、签名与 ExportHash、引用 query、`.py/.pyi` 去重、MethodSet、`LooksLike` 让位。
3. 依赖单测：dist-info/单文件模块发现、模块名解析（点分/相对）、BFS 深度、`Summary.Imports`、`dep:` 包只产符号不产 refs。
4. 增量单测：`.py` new/modified/deleted、`pyprojectPackage` 与 `packageID` 一致、manifest 变更触发全量重建、monitor `relevant` 接受 `.py`/`pyproject.toml`。
5. 端到端：`testdata/pythonfixture` 建索引 → `search helper` → `refs helper` → 修改后增量 → 删除 pyproject.toml 触发全量重建 → LSP 自动识别 python 后 auto-update 可用。
6. 关键陷阱 #1/#2/#7（grammar gate、FactSignatures、.py/.pyi 去重）的单测必须通过。

## 七、关键文件清单

**Python 实施时需改**：`cmd/codemap/main.go`、`cmd/codemap-lsp/main.go`、`internal/incremental/{packages,detector}.go`、`internal/monitor/monitor.go`、`internal/cmd/root.go`、`internal/lsp/config.go`、`README.md`、`docs/{LIMITATIONS,TASKS,THIRD_PARTY_NOTICES}.md`、`AGENTS.md`，以及新建 `internal/languages/python/*`、`testdata/pythonfixture/`

**无需改**：`internal/core/{plugin,registry,detect}.go`、`internal/config/config.go`、`internal/analyze/orchestrator.go`（元数据字符串自然支持）、`internal/lsp/config.go:detectLanguageForRoot`（自动识别框架已泛化）

---

> 注：本方案基于 gotreesitter v0.58.0 与项目当前代码（2026-12-04）的源码级验证。实施时若依赖版本升级，需重新核对 grammar 规则与节点名。
