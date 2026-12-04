# 已知局限与边界

本文件汇总 codemap 第一期（Go）的静态分析局限。设计依据见 `DEV_PLAN.md` §3.3、§8.4、§8.6、§13。

## 调用关系（callers）

`callers` 给出的是**静态可直接解析的调用点**，不是运行时全量调用图：

- **接口动态分派**：对接口方法的调用，调用点解析到接口方法，不会计入具体实现的 `callers`。
- **函数值调用**：`f := obj.M; f()` 这类通过函数变量的调用解析到变量，不计入目标方法。
- **反射 / unsafe**：反射调用与 `unsafe` 间接调用不可见。

## 实现关系（impls）

- 默认仅支持**工作区内定义的接口**。外部接口（如 `io.Writer`）的方法集不在库中，需使用 `--index-deps` 建立依赖方法集后才能查询。
- 不索引函数内的局部类型、匿名接口类型。
- 泛型接口（`tricky`）采用保守的指纹字符串相等判定，可能漏判需要类型统一的场景。
- implements 结果与 gopls 一致是**非对称**的（判定方向单一）。

## 索引范围

- 默认不索引标准库与第三方依赖源码（仅 `--index-deps` 提取依赖的导出接口方法集）。
- `Tests=false`：`_test.go` 不参与索引，`callers` 不含测试中的调用。
- 不索引局部变量与 `_`、`init` 符号。
- 一个数据库只对应一份构建配置（`build_tags`/Go 版本/工具版本/插件集合）；切换配置会整体失效并全量重建。

## 增量与变更检测

- `packages.Load` 以包为粒度：包内任一文件变更即重索引整包，无法只类型检查单文件。
- 变更检测采用 mtime+size 哨兵 + 内容 SHA-256 确认；高水位取索引开始墙钟，可抵御 racy-git 场景。
- Linux ext4 的 mtime 约 4ms 粒度来自**文献**（未本机实测），因此不以 mtime 相等作为"未变"依据。
- 分支切换导致 `go.mod`/`go.work` 摘要变化时，会触发全量路径核对并清除幽灵条目。

## 符号搜索

- trigram 子串查询要求 ≥3 字符；1-2 字符查询走 unicode61 辅助表的词前缀匹配。
- trigram 大小写不敏感；`--case-sensitive` 在 Go 侧对召回结果后过滤。
- `--fuzzy` 与 `--regex` 不依赖 FTS：前者遍历符号表打分，后者全表正则扫描；大结果集建议配合 `--kind`/`--limit`。

## 通用性

- 第一期仅实现 Go 插件。新增语言需添加插件并 blank import，核心层无需改动，但当前尚未有第二种语言验证该契约的跨语言普适性。
- 符号 ID 的 `name` 型方案保证 Go 内唯一（同类型内字段名与方法名不可重名）；其他语言接入时需自行保证 ID 唯一性。

## JS/TS 插件（实验性）

- `impls` 仅覆盖显式 `implements`/`extends`/`override` 声明；TypeScript 的结构化类型、交叉/联合/mapped types 使"某接口的所有实现"不可穷举，LSP 实测对接口返回 0 条。
- 默认引用边是语法层的**名称匹配候选边**，可能包含同名但不同实体的误报；`--precise` 用 tsserver `definition` 按文件过滤，可消除大部分跨文件误报，但对函数值回调、动态分派、反射式调用仍不完整。
- 不索引 `node_modules`、`*.d.ts` 与 `dist/.next/build` 等构建产物；外部依赖符号查询不可用（与 Go 插件默认完整索引依赖的策略不同）。
- 每个 `tsconfig.json` 被视为一个逻辑包；无 tsconfig 的项目只做纯语法索引并标记 `IllTyped`，没有语义保证。
- 仅支持 TypeScript ≤ 6 的 tsserver 精确化；TS7 的 `tsc --lsp` 后端尚未实现。

### .vue 单文件组件

- 仅索引 `<script>` / `<script setup>` 块内的符号与引用；`<template>` 插值、指令表达式中的引用暂不解析。
- `--precise` 不对 `.vue` 生效：tsserver 不认识 `.vue`，需要 Volar 的虚拟文件位置映射；`.vue` 的引用保留语法层候选边。
- 无 `<script>` 块的 `.vue` 文件会被跟踪（进入 files 表），但不产生符号。

### PHP 插件（实验性）

- 符号与候选引用基于语法层解析，不做类型推断；`--precise`（tsserver）仅对 TypeScript 生效，对 PHP 无影响。
- `impls` 只返回显式声明了对应方法的类型，不建模 `extends`/`implements` 继承，无法回答"某接口的所有实现类"。
- 魔术方法（`__call`/`__get`）、变量函数名、反射、`call_user_func` 等动态调用静态分析不可见。
- 每个 `composer.json` 为一个逻辑包；没有 `composer.json` 的脚本目录需显式 `--language php`，不自动识别。
- 同时有 `composer.json` 与 JS/TS 清单的项目默认按 TypeScript 识别；索引 PHP 需显式 `--language php` 并单独建库。

### JS/TS 与 PHP 依赖索引

- JS/TS 默认索引 `node_modules`，PHP 默认索引 `vendor`；依赖包各自成为独立逻辑包（`dep:<name>` / `vendor:<vendor>/<pkg>`）。
- 依赖包只抽取符号（供 `search`/`definition` 使用），**不建立依赖内部的候选引用图**；工作区包保留完整引用。
- `--dep-depth` 按导入图层数裁剪：工作区为第 0 层，直接依赖为第 1 层，超过上限的依赖不再索引也不再向下遍历。
- TS 在依赖树内索引 `.d.ts`（npm 类型主要在其中），工作区内仍排除；PHP 只索引 composer.json `autoload` 声明的源码，`autoload-dev` 的测试代码不索引。
- 依赖的解析基于语法层 import/use 语句；动态 `require`、Composer 类名自动加载的复杂映射可能漏边。`--precise` 对依赖文件不生效。

### Python 插件（实验性）

- 符号与候选引用基于语法层解析；顶层函数依赖 gotreesitter 的 SignatureRules，类/方法/变量依赖 DeclarationRules。
- 不建模类型推断、继承关系与动态分派（`getattr`/`__getattr__`/装饰器运行时替换）；`impls` 与 TS/PHP 一致只返回显式声明同名方法的类型。
- 不做跨包/跨模块引用解析：依赖包只索引符号供搜索，不建引用边；`--precise` 对 Python 无效。
- 依赖目录（`venv`/`site-packages`）默认按 BFS 深度 2 索引，不会递归展开整个虚拟环境；依赖符号来自 dist-info/egg-info 锚定包与顶层单文件模块。
- 同名 `.py`/`.pyi` 仅索引 `.py`（实现优先）；仅存在 `.pyi` 时才索引存根。
- 混合项目（同时有 JS/TS 或 PHP 清单）自动识别会让位给那些插件，索引 Python 需显式 `--language python`。
