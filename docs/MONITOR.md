# codemap-monitor 设计

## 背景与目标

codemap 的索引默认是"手动调用 `codemap index`"生成的。开发者写代码时希望索引能自动保持最新，不必每次手动重建。`codemap-monitor` 是一个常驻进程：监听代码库文件变更，自动触发增量索引更新。

## Windows 文件变更监听机制调研

### NTFS 提供的两种能力

**1. ReadDirectoryChangesW（选中）**

Win32 API，监听**单个目录**的变更：

```cpp
BOOL ReadDirectoryChangesW(
  HANDLE hDirectory,        // CreateFile 打开的目录句柄（FILE_LIST_DIRECTORY 权限）
  LPVOID lpBuffer,          // FILE_NOTIFY_INFORMATION 数组
  DWORD nBufferLength,
  BOOL bWatchSubtree,       // TRUE = 递归监听整棵子树
  DWORD dwNotifyFilter,     // FILE_NOTIFY_CHANGE_FILE_NAME | LAST_WRITE | ...
  LPDWORD lpBytesReturned,
  LPOVERLAPPED lpOverlapped,
  ...
);
```

- `bWatchSubtree=TRUE` 时一个目录句柄即可覆盖整棵目录树，无需为每个子目录开句柄
- 事件：`FILE_ACTION_ADDED / REMOVED / MODIFIED / RENAMED_OLD_NAME / RENAMED_NEW_NAME`
- **不需要管理员权限**
- Windows XP / Server 2003 起支持；SMB3/ReFS 也支持
- **关键限制**：缓冲区溢出（短时间内变更太多）时函数仍返回成功但 `lpBytesReturned=0`，所有事件被丢弃 → 必须回退到"全量枚举目录"重新计算变更；官方文档明确要求此时 "compute the changes by enumerating the directory or subtree"
- 网络共享上 buffer 超过 64KB 会 `ERROR_INVALID_PARAMETER`

**2. NTFS USN Change Journal（未选中）**

NTFS 卷级持久变更日志，记录整个分区的文件创建/删除/重命名/写入，每条记录带递增 USN 号。**Everything** 的核心机制：

- 启动时读 MFT 建全盘索引，之后通过 `DeviceIoControl(FSCTL_READ_USN_JOURNAL)` 增量读取新记录
- 记录持久保存，重启后从上次 USN 继续追，不丢变更
- Everything 以 SYSTEM 权限的 Windows 服务运行

为何不选：
- **需要管理员/SYSTEM 权限**（读取 USN Journal 必须提权）
- **只能整卷监听**，无法按目录过滤（codemap 只需关心一个仓库）
- 需裸写 `DeviceIoControl` + `USN_RECORD` 解析（注：后来离线 `--usn` 借鉴 `github.com/jimbertools/volmgmt/usn` 的实现自己做，但常驻 monitor 仍不用 USN）
- 对"单个代码库增量索引"是过度设计

结论：**用 ReadDirectoryChangesW（通过 fsnotify）**。

### fsnotify 的 Windows 实现

项目已通过 viper 间接依赖 `github.com/fsnotify/fsnotify v1.9.0`。其 Windows 后端：
- 基于 `ReadDirectoryChangesW()` + I/O 完成端口
- 递归监听用**一个 root 目录句柄 + `bWatchSubtree=true`**，不是每目录一个句柄
- 缓冲区可配（`WithBufferSize`，最小 4096 字节）
- 溢出通过 `fsnotify.ErrEventOverflow` 或 `ERROR_MORE_DATA` 报告为 **error**（不是普通 event）
- 目录被删除/重命名会发出 `Remove`/`Rename` 事件

## codemap-monitor 设计

```
文件变更 → fsnotify event → 过滤（.go/go.mod/go.sum/go.work，排除 .codemap/.git/vendor/.worktrees）
        → 3 秒防抖窗口合并 → analyze.RunIndex（增量）→ 完成
                                  └→ 收到 ErrEventOverflow → cfg.Full=true 强制全量重建
```

### 关键决策

| 项 | 决定 | 理由 |
|---|---|---|
| 监听 API | fsnotify（Windows=ReadDirectoryChangesW） | 跨平台、无管理员权限、单句柄递归 |
| 触发策略 | 3 秒防抖 + 增量 | 用户指定 3 秒；合并保存时的多次写入，避免重复索引 |
| 监听范围 | 整个项目树递归，但只处理代码相关文件 | 事件量最小；`.go`/`.mod`/`.sum`/`.work` 之外忽略 |
| 溢出处理 | 强制全量重建（`cfg.Full=true`） | 事件丢失后增量数据不可信，必须全量对账 |
| 更新执行 | 复用 `analyze.RunIndex` | 与手动 `codemap index` 完全同一条路径，语义一致 |
| 优雅关闭 | SIGINT/SIGTERM → cancel ctx → 停止 watcher + 等待在途索引完成 | 不留半写入的库 |

### 跨平台行为

- **Windows**：ReadDirectoryChangesW，`bWatchSubtree=true`
- **Linux**：inotify（递归需逐目录注册，新子目录需动态 Add）
- **macOS**：kqueue / FSEvents

fsnotify 抽象了这些差异；codemap-monitor 逻辑与平台无关。

### 已知限制

- 非 NTFS 卷（FAT/exFAT、网络共享）事件可靠性降低；溢出回退机制兜底
- 监控进程必须常驻；退出期间的变更由下次启动时的 `codemap index` 常规检测器发现
- 3 秒防抖意味着索引最多滞后 3 秒


## `--usn`：离线增量变更检测（可选）

`codemap index --usn` 改用 NTFS USN Change Journal 检测变更，替代 `filepath.Walk`。与 `codemap monitor` 的 fsnotify 常驻监听互斥——`--usn` 用于"下次启动时离线检测"，monitor 用于"实时监听"。

- 仅 Windows NTFS；需管理员权限终端（`--usn` 即表示你已了解此要求，权限不足时报错退出）。
- Journal 记录被覆盖（`FirstUsn > 游标`）时报错，需 `--full` 重建。
- 删除检测：USN 记录含 `USN_REASON_DELETE`，能直接发现已删文件（这是相对 es/Everything 的优势）。
- 首次使用 `--usn` 前建议先跑一次 `--full`，它会在索引完成时埋下 USN 游标；否则首次 `--usn` 会从 Journal 最旧记录开始，跳过大量失效 FileRef（功能正常但慢）。

### 实现

- **读 Journal**：进程内 `DeviceIoControl(FSCTL_QUERY_USN_JOURNAL / FSCTL_READ_USN_JOURNAL)`，直接解析 `USN_RECORD_V2/V3` 二进制结构（格式与 `github.com/jimbertools/volmgmt/usn` 一致，代码已借鉴入本项目，见 `docs/THIRD_PARTY_NOTICES.md`）。无外部依赖、无子进程开销。
- **FileRef → 路径**：`fsutil file queryFileNameById`（仅对预过滤后的少量相关文件调用；库的 MFT 遍历路径解析有 `$RmMetadata` bug，故不用）。
- 预过滤：Journal 中大量系统噪声（杀毒软件 DB、临时文件）在解析路径前按文件名过滤，避免大量 fsutil 进程调用。

在 174 个 Go 文件的真实仓库副本上，增量耗时实测（管理员终端）：Walk 653ms / fsutil 603ms / 库读 Journal + fsutil 解析 541ms，三者均正确检出新增与修改。借鉴库代码后本项目采用第三种实现。

调试环境变量：`CODEMAP_USN_DEBUG=1` 打印每条 fsutil 调用与候选记录。
