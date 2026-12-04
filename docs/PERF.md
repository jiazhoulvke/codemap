# 性能基线

测试环境：Windows 10，Go 1.27.4，modernc.org/sqlite v1.58.0（纯 Go）。合成仓库 500 个包，每包 1 个 Go 文件（含 1 个导出函数）。测试脚本逻辑见任务 P4-01 记录。

| 场景 | 耗时 | 说明 |
|---|---|---|
| 冷启动全量索引（500 包合成仓库） | 约 13.5 s（历史数据） | 每包 1 文件、无外部依赖；该数据来自早期 P4 基线，非当前默认（含依赖）配置 |
| 冷启动全量索引（真实库 58 包，Go 构建缓存冷） | 约 8.3 min | 首次 `go list` 需编译 aws-sdk/gorm 等依赖的 export data，属 Go 工具链一次性成本，与后续 P4 加载优化无关 |
| 全量索引（真实库 58 包，缓存热） | 约 6.0 s | 仅索引工作区 58 包（当时默认不含依赖，等价于现在的 `--no-index-deps`）；含依赖闭包的默认配置见第 16 行起 |
| 增量重建（仅源码改动） | 约 16 s → 数秒 | 仅重索引受影响包 |
| 单叶子包函数体改动增量 | 约 0.4 s | 仅重索引 1 个包（导出摘要未变，importer 全部剪枝） |
| 二次无变更增量 | < 0.1 s | 变更检测为空，仅提交水位（`--no-index-deps`） |

## 默认索引依赖后的基线（2026-11-30）

默认行为改为索引完整依赖闭包（标准库 + 三方模块），可用 `--no-index-deps` 关闭。在 `dpo-one-backend` 副本（工作区 58 包 → 依赖闭包 615 包）实测：

| 场景 | 耗时 | 规模 |
|---|---|---|
| 全量索引，含依赖（缓存热） | 约 390–420 s | 169708 符号 / 934331 引用 / 3120 文件 |
| 增量重跑（含依赖，无源码变更） | 约 0.2 s | 依赖完整保留，包数稳定 615 |
| 单文件真实内容变更增量 | 约 3.3 s | 仅重索引受影响包 |
| 全量索引，`--no-index-deps` | 约 6 s | 合成 fixture：126 符号 / 31 包；dpo-one-backend 真实库：58 个工作区包 |

在 615 包依赖闭包上，`NeedDeps` 使 `packages.Load` 从约 1.5 s 增至 41.5 s（对比第 35 行 58 包工作区的 9.63→1.54 s，规模不同）；其余时间用于抽取与写库（17 万符号 / 93 万引用）。

早期增量重跑曾达 38–61 s，根因有两部分：
1. 增量路径重复抽取未变化的依赖闭包 —— 通过 `skip_deps=true` 解决。
2. `Detector.Scan` 把 `*_test.go` 和 build-tag 文件（索引以 `Tests:false` 构建，这些文件不在 `files` 表）误判为"新文件"，导致每次都对 16 个包做 `packages.Load("file=...")` 并重索引 —— 现在 `Detector.Scan` 跳过这两类文件。修复后无变更增量约 0.2 s，单文件真实变更约 3.3 s。

## 关键优化（P4-后续）

对 `dpo-one-backend` 副本（58 包，依赖 aws-sdk / gorm 等）实测定位并修复：

1. **移除 `NeedDeps`（历史优化，后被默认索引依赖的决策反转）**：当时默认不索引依赖，移除后 `Load ./...` 从 9.63 s 降到 1.54 s，方法集 0 差异、初始包 Syntax 58/58 保留（依赖类型信息仍从 export data 获得）。注意：2026-11-30 起默认改为 `index_deps=true`（DEPS-01/02），`loadMode(true)` **重新启用 `NeedDeps`** 以完整索引依赖的符号/引用/方法集——所以当前默认路径仍含 `NeedDeps`，这正是后续 GOMEM 内存 profile 的根源。本节数据仅描述当时的优化，不代表当前默认行为。
2. **单次 `packages.Load`**：原实现先 `NeedName` 列包再分 6 批加载，共 7 次 `go list`；改为一次调用，消除重复 `go list`。
3. **`--jobs` 改控并行抽取**：并行 `go list` 会争抢构建缓存（实测 jobs=8 比自动慢 3 倍）；改为在单次加载后并行抽取符号/引用/方法集，`maxAutoWorkers=4`。

优化后真实库全量索引：8.3 min（冷缓存）/ 12 s（热缓存优化前）→ **6.0 s**（热缓存优化后），查询结果与 gopls 仍完全一致（references 6/6、impls 2/16/1）。

验证结果：

- 冷启动后 `status`：`symbols=500 refs=500 packages=500 files=500`。
- 改动单个叶子包函数体后，重索引包数 = 1（符合导出摘要剪枝预期）。

## 观察与调优建议

- 冷启动主要成本在 `go/packages` 的类型检查与依赖加载，写库为分批事务。
- 增量路径对单文件改动为亚秒级；大仓实际收益取决于变更包数与依赖图的扇出。
- `packages.Load` 以包为粒度，无法只类型检查单文件；增量采用定向包加载（非 `./...`）。
- 进一步优化方向：持久化 export data 缓存、在保持依赖符号完整的前提下减少 `NeedDeps` 范围（见下方 GOMEM 决策：分批 `packages.Load` 与并行 `go list` 均已评估并否决）。

> 注：以上为本机合成仓数据，真实仓库因依赖规模、类型复杂度与磁盘 IO 会有差异。

## Go 索引内存 profile 与优化决策（2026-12-04）

三种语言默认索引（含依赖）的实测峰值内存（**项目规模不同，仅供量级参考，不可直接横向比较**）：Go **2.7 GB**（codemap 自身，约 346 包依赖闭包）、TypeScript **668 MB**（dpo-one-frontend，2 万+ 依赖文件）、PHP <50 MB（50 文件合成 vendor fixture）。对 Go 做了 heap profile（`CODEMAP_MEMPROFILE` 临时探针，验证后已移除），关键数据：

| 阶段 | HeapAlloc | Sys | 说明 |
|---|---|---|---|
| `packages.Load` 返回后 | 1.28 GB | 1.62 GB | AST + TypesInfo 已全部常驻 |
| 抽取 119 包（约 1/3） | 1.57 GB | 2.22 GB | 抽取产物开始累积 |
| 抽取 239 包（约 2/3，优化前） | 2.09 GB | 2.72 GB | 整张 import 图仍可达，GC 无法回收已抽取包 |

注：以上 profile 在 **codemap 自身仓库**（默认含依赖闭包，实测约 346 个包）上采集，非 615 包的 dpo-one-backend 副本；"119/239"是抽取进度，分母约为 346。`HeapAlloc` 是 Go 堆上存活对象，`Sys` 是进程从 OS 申请的内存（含未归还的 `HeapSys`），二者不可直接比较。

`go tool pprof -top` 显示大头是 `go/types.(*Checker).recordTypeAndValue`（232→425 MB）与 parser 相关分配，即 `pkg.TypesInfo` 与 AST；项目自身的 `refExtractor.add` 仅 ~32 MB。

**结论与决策**：
- 内存主因是 `packages.Load` 在 `NeedDeps` 下一次加载全部依赖的 AST/TypesInfo，这是 `x/tools` 的固有行为。
- 曾评估"分批 `packages.Load`"方案，但**驳回**：历史实测 7 次 `go list` 慢 3×（见上文），且 export data 闭包无法按批切分、watermark 中间提交有静默数据丢失风险。
- 采用低风险优化：`StreamIndex` 在每包抽取并 emit 后立即把 `targets[i]` 置 nil，使 GC 可逐个回收已处理包的 AST/TypesInfo。实测抽取 239 包时 **HeapAlloc** 从 2.09 GB 降到 **886 MB（-58%）**；进程 **RSS（WorkingSet）** 峰值从 2.72 GB 降到约 2.50 GB（采样期间后段一度回落到约 1.2 GB，但该次运行被提前终止，非完整结束值）。
- 剩余的常驻内存主要是 `Load` 阶段一次性分配的 `HeapSys`（Go runtime 不归还 OS）与共享 Fset（profile 中 `Sys` 在 Load 后即 1.62 GB），属于 `x/tools` 加载方式的固有成本，不引入多次 Load 的前提下无法进一步压缩。

### ParseFile 轻量解析（2026-12-04，后续无损优化）

在 `baseConfig` 注入自定义 `ParseFile`：`parser.AllErrors | parser.SkipObjectResolution`，去掉默认自带的 `ParseComments`。安全性已核实：项目不读取注释，`go/types` 与本项目均不依赖 `ast.Ident.Obj`（`go/types` 用自己的 `Info.Defs/Uses`）。

- 正确性：在 **codemap 自身仓库** 用 `--no-index-deps` 全量索引前后对比，包数 16、符号数 597、方法集 53 完全一致；refs 与当前基线一致（4977，另一次旧二进制的 4971 差异源于构建版本不同，非本次优化）。重复运行输出完全一致。（此处的 16 包是 codemap 自身的工作区包，与上文 dpo-one-backend 的 58 包不同。）
- 内存：codemap 自身默认索引（含依赖）RSS 峰值从 **2722 MB 降到 2354 MB（-13.5%）**（采样期间后段一度约 1.7 GB，但该次运行被提前终止，非完整结束值）。收益来自省去 `ast.Object` 图与注释节点的分配。
- 结论：零语义变化、可保留。更大的内存下降需改用 export data 加载依赖（会丢失依赖的未导出符号/位置/引用，用户已明确否决）。
