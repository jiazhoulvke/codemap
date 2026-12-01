# codemap-lsp 编辑器接入

同一 `codemap-lsp` 二进制可服务所有支持 LSP 的编辑器；差异只在"如何启动这个进程"。本节汇总各编辑器的兼容性与配置方式（详见 `docs/CODEMAP_LSP_PLAN.md` §3.7、§3.8、§13）。

## 兼容性矩阵

| 编辑器 | 内置 LSP | 纯配置接入 | 配置方式 |
|---|---|---|---|
| Helix | 是 | 能 | `languages.toml` → `languages.example.toml` |
| Neovim | 是（0.5+） | 能 | `vim.lsp.config/enable` → `init.example.lua` |
| VS Code | 否 | 不能（需扩展） | `vscode/` 薄扩展 |
| Vim（原版） | 否 | 能（装插件后） | `vimrc.example.vim` |
| Emacs | 是（eglot 29+） | 能 | `init.example.el` |
| Sublime Text | 插件 | 能 | `LSP.sublime-settings` |

## 关键约束

- **stdio 纯净**：stdout 只输出 LSP 帧；日志走 stderr / `window/logMessage`。
- **索引路径**：所有示例用绝对路径；先运行 `codemap index` 生成索引。
- **不实时**：`didChange`/`didSave` 通知被忽略，查询基于磁盘已索引源码。
- **编码协商**：按客户端 `general.positionEncodings` 选择 utf-8（Helix/Neovim 首选）或 utf-16（兼容 vim-lsp/coc.nvim）。

## 各编辑器说明

### Helix

复制 `helix/languages.example.toml` 到 `~/.config/helix/languages.toml`，改绝对路径。`only-features` 让 codemap 只处理浏览类请求，gopls 保留补全/诊断。

### Neovim

复制 `neovim/init.example.lua` 内容到 `init.lua`（0.11+）。文件内含 0.10 及更早版本的备用写法。

### VS Code

在扩展开发宿主中打开 `vscode/`：`npm install` 后 `code --extensionDevelopmentPath=. <project>`。工作区设置 `codemap.languageServer.path` 填绝对路径。

### Vim

Vim 无内置 LSP。示例用 vim-lsp（Vim 8.0+）；若用 yegappan/lsp（Vim 9.0.1629+，支持 utf-8）见文件内注释。注意 vim-lsp 按 UTF-32 码点发位置，CJK/emoji 行可能错位。

### Emacs / Sublime

见对应示例文件，均为最小可用配置。
