# TrashCleanup 扩展扫描类型设计

- 日期：2026-11-10
- 状态：待确认
- 前置设计：`docs/superpowers/specs/2026-11-08-trash-cleanup-design.md`
- 范围：在现有垃圾清理能力上，同时扩充缓存规则库，并新增系统维护、启动项、注册表、文件整理四类扫描对象。

## 1. 背景与目标

现有版本已经具备：

- 规则驱动的系统 / 浏览器 / 应用缓存扫描与永久删除。
- 大文件扫描、重复文件检测、回收站清空。
- 路径安全策略、保护名单、删除前复核、日志、按需提权。
- 三分类固定 UI：系统垃圾、浏览器缓存、应用缓存。

本次扩展要解决两个问题：

1. 现有缓存规则覆盖面不够，很多常见浏览器、开发工具、游戏平台、通讯办公软件的缓存没有收录。
2. 现有引擎只能删除“某个目录里的文件”，无法处理 Windows.old、休眠文件、系统还原点、WinSxS、启动项、注册表残留、失效快捷方式等对象。

目标：

- 大幅扩充内置缓存规则，覆盖主流浏览器、开发工具、游戏平台、通讯办公软件和系统缓存。
- 新增独立的维护模块层，支持扫描、预览、执行、备份/恢复、管理员标记和风险分级。
- 新增“系统维护”“启动与配置”“文件整理”三个使用入口，并保持与现有垃圾清理一致的交互和安全标准。
- 所有高风险操作默认不勾选、执行前二次确认；注册表、启动项、计划任务执行前强制备份并可恢复；用户文件优先移入回收站。
- 保持 `internal/*` 不依赖 Wails/UI，可独立单测；新增模块尽量不修改现有 `cleaner` 规则引擎。

### 非目标

- 不清理聊天记录、文档、下载内容、浏览器历史、Cookie、密码、书签等个人数据。
- 不做注册表“深度清理”：不碰文件关联、COM CLSID、共享 DLL、驱动服务、系统组件注册。
- 不直接删除 WinSxS 目录内容；只通过 DISM 官方命令清理组件存储。
- 不做驱动仓库清理、页面文件删除、系统还原功能关闭、事件日志清空、搜索索引重建。
- 不做驱动/服务级别的启动项管理；计划任务只处理登录触发项。
- 不做定时自动清理、托盘常驻、云规则更新、文件粉碎、删除撤销。
- 不提供任意命令执行或任意注册表路径删除接口。

### 反目标

- 不能变成“一键优化”式工具：高风险项不默认勾选、不静默执行、不自动关闭进程。
- 不能因为扩展而绕过现有路径安全策略；新增模块的删除目标必须有明确的允许范围。
- 不能让注册表/启动项操作不可恢复；没有成功备份就不执行删除。

## 2. 方案选择

考虑过三种做法：

### A. 全部塞进现有规则引擎

给 `cleaner.Rule` 增加 `registry`、`startup`、`systemCommand` 等动作，让 `Scanner` / `Cleaner` 统一处理。

- 优点：只有一条扫描/清理链路，UI 改动小。
- 缺点：规则模型会变成“文件删除 + 注册表修改 + 系统命令”的联合体；JSON 校验、安全校验、管理员判断、备份恢复都会堆在同一个结构里；高风险动作和普通删缓存共用执行路径，后续很难保证安全边界。

### B. 完全独立的系统维护子系统

每种对象一个独立扫描器/执行器，和现有垃圾清理不共享任务、进度、结果模型。

- 优点：边界最清楚，互不影响。
- 缺点：会有两套任务管理、两套进度事件、两套结果 UI；后续每加一种对象都要重复搭页面和状态，维护成本高。

### C. 混合（已选择）

- 缓存类继续走现有 JSON 规则和 `cleaner` 引擎。
- 新增对象统一实现 `maintenance.Module` 接口，共用任务进度、结果模型、会话白名单、备份存储和通用 UI 框架。
- 每个模块独立负责自己的扫描、执行、备份/恢复和安全校验；模块之间互不影响。

选择 C 的原因：缓存规则扩充可以零架构成本完成；系统维护类对象各有完全不同的执行机制，必须独立；但它们的任务状态、确认流程、风险展示和备份管理可以共用。这样既能快速补规则，又能把高风险能力关进独立模块里。

## 3. 总体架构

```
┌─────────────────────────────────────────────────────────────┐
│ Vue 3 + TypeScript 前端                                      │
│ 概览 / 垃圾清理 / 系统维护 / 启动项 / 注册表 / 文件整理 / 设置 │
└───────────────▲──────────────────────────┬──────────────────┘
      Events    │                          │ Bindings
┌───────────────┴──────────────────────────▼──────────────────┐
│ Go 后端 (Wails)                                              │
│  app.go            对外 API、任务取消、进度节流、会话白名单     │
│  cleaner/          现有缓存规则扫描/清理（保持不变）           │
│  maintenance/      新维护框架：模块注册、会话、备份、命令执行   │
│    modules/        各维护模块实现                             │
│  safety/           现有路径安全策略 + 模块专用校验             │
│  winutil/          管理员、UAC、进程、回收站、命令运行器        │
│  largefiles/       现有大文件扫描                             │
│  duplicates/       现有重复文件检测                           │
│  config/           配置、日志、备份目录                       │
└─────────────────────────────────────────────────────────────┘
```

分层原则：

- `internal/cleaner` 不改造成万能引擎，只做缓存规则。
- `internal/maintenance` 定义模块契约和共享基础设施；具体模块放在 `internal/maintenance/modules/<name>`。
- 模块只能通过注入的 `Env` 访问文件系统、注册表、命令运行器、日志和备份存储，便于测试时替换。
- `app.go` 负责把 Wails 事件、管理员状态、配置和会话白名单接到维护框架上。
- 前端只通过 Wails 绑定与事件通信，不直接访问系统。

目录结构新增：

```
internal/
├─ maintenance/
│  ├─ models.go          # Meta / Item / ScanResult / Report / Progress
│  ├─ registry.go        # 模块注册表、元数据校验
│  ├─ session.go         # 扫描结果会话白名单
│  ├─ backup.go          # 备份存储、清单、恢复、清理
│  ├─ runner.go          # 命令运行器（无 shell、超时、输出解码）
│  ├─ env.go             # 依赖注入环境
│  ├─ modules/
│  │  ├─ windowsold/
│  │  ├─ hibernation/
│  │  ├─ restorepoints/
│  │  ├─ componentstore/
│  │  ├─ deliveryoptimization/
│  │  ├─ fontcache/
│  │  ├─ storecache/
│  │  ├─ upgradeleftovers/
│  │  ├─ startup/
│  │  ├─ registryresidue/
│  │  ├─ emptyfolders/
│  │  ├─ brokenshortcuts/
│  │  └─ oldinstallers/
│  └─ ...
winutil/
├─ recycle.go            # 移入回收站
└─ cmdjob_windows.go     # Job Object 进程树终止
```

## 4. 核心模型与接口

### 4.1 模块元数据

```go
type Group string

const (
    GroupSystem   Group = "system"
    GroupStartup  Group = "startup"
    GroupRegistry Group = "registry"
    GroupFiles    Group = "files"
)

type Meta struct {
    ID             string       `json:"id"`
    Group          Group        `json:"group"`
    Name           string       `json:"name"`
    Description    string       `json:"description"`
    Risk           string       `json:"risk"`          // low / medium / high
    RequiresAdmin  bool         `json:"requiresAdmin"` // 整个模块必须提权
    DefaultScan    bool         `json:"defaultScan"`   // 快速扫描是否包含
    Actions        []ActionSpec `json:"actions"`
    SupportsBackup bool         `json:"supportsBackup"`
    Notice         string       `json:"notice"` // 确认框中的固定风险说明
}

type ActionSpec struct {
    Name    string       `json:"name"` // clean / disable / enable / delete / recycle
    Label   string       `json:"label"`
    Options []OptionSpec `json:"options,omitempty"`
}

type OptionSpec struct {
    Key      string `json:"key"`
    Label    string `json:"label"`
    Type     string `json:"type"` // bool / string / int
    Default  string `json:"default"`
    RiskNote string `json:"riskNote"`
}
```

模块必须满足：

- ID 全局唯一，使用 `<group>.<name>` 格式。
- Group 必须是四个已知值之一。
- Risk 必须是 `low / medium / high`。
- `Actions` 至少包含一个动作；每个动作必须有非空 Label。
- 动作选项只能来自 `Options` 声明；后端执行时拒绝未声明的选项键。
- 高风险或不可逆模块 `SupportsBackup` 可以为 false，但必须在 `Notice` 中说明不可恢复。

### 4.2 扫描条目

```go
type Item struct {
    ID                string            `json:"id"`                // 后端生成，前端只回传，不解析
    Name              string            `json:"name"`
    Detail            string            `json:"detail"`            // 展示用说明/证据
    Path              string            `json:"path"`              // 文件路径或注册表/任务显示路径
    Bytes             int64             `json:"bytes"`
    Risk              string            `json:"risk"`
    RequiresAdmin     bool              `json:"requiresAdmin"`
    State             string            `json:"state"`             // enabled / disabled / unknown / ready
    SelectedByDefault bool              `json:"selectedByDefault"`
    Meta              map[string]string `json:"meta,omitempty"`    // 仅展示，不用于执行
}
```

`Item.ID` 是不透明标识，由模块根据稳定描述生成（例如 `sha256(group|hive|view|key|value)` 截断）。前端不能提交任意路径或注册表键；执行时后端只接受当前扫描会话中存在的 ID。

### 4.3 扫描结果与执行报告

```go
type ModuleResult struct {
    ModuleID          string   `json:"moduleId"`
    Meta              Meta     `json:"meta"`
    Available         bool     `json:"available"`
    UnavailableReason string   `json:"unavailableReason"`
    Bytes             int64    `json:"bytes"`
    ItemCount         int64    `json:"itemCount"`
    Items             []Item   `json:"items"`
    Warnings          []string `json:"warnings"`
    Errors            []string `json:"errors"`
    DurationMS        int64    `json:"durationMs"`
}

type ScanResult struct {
    TaskID        string         `json:"taskId"`
    Modules       []ModuleResult `json:"modules"`
    TotalBytes    int64          `json:"totalBytes"`
    TotalItems    int64          `json:"totalItems"`
    AdminRequired bool           `json:"adminRequired"`
    Warnings      []string       `json:"warnings"`
    Errors        []string       `json:"errors"`
    Canceled      bool           `json:"canceled"`
    DurationMS    int64          `json:"durationMs"`
}

type ExecuteRequest struct {
    ModuleID string            `json:"moduleId"`
    ItemIDs  []string          `json:"itemIds"`
    Action   string            `json:"action"`
    Options  map[string]string `json:"options"` // 仅限模块声明的选项，如 resetBase
}

type MaintenanceScanRequest struct {
    Modules []string            `json:"modules"` // 空数组表示 DefaultScan 模块
    Roots   []string            `json:"roots"`   // 仅文件整理模块；空表示使用配置/模块默认
    Options map[string]string   `json:"options"` // 如 olderThanDays
}

type ScanOptions struct {
    IsAdmin               bool
    Exclusions            []string
    Roots                 []string
    OlderThanDays         int
    IncludeMicrosoftTasks bool
}

type Report struct {
    TaskID         string        `json:"taskId"`
    ModuleID       string        `json:"moduleId"`
    Action         string        `json:"action"`
    FreedBytes     int64         `json:"freedBytes"`
    Affected       int64         `json:"affected"`
    Warnings       []string      `json:"warnings"`
    Skipped        []SkippedItem `json:"skipped"`
    Errors         []string      `json:"errors"`
    BackupID       string        `json:"backupId"`
    RestoreHint    string        `json:"restoreHint"`
    RebootRequired bool          `json:"rebootRequired"`
    Canceled       bool          `json:"canceled"`
    DurationMS     int64         `json:"durationMs"`
}

type Progress struct {
    TaskID       string `json:"taskId"`
    ModuleID     string `json:"moduleId"`
    Phase        string `json:"phase"` // scan / execute
    ScannedItems int64  `json:"scannedItems"`
    ScannedBytes int64  `json:"scannedBytes"`
    CurrentItem  string `json:"currentItem"`
    Message      string `json:"message"`
    Indeterminate bool  `json:"indeterminate"` // DISM 等无法精确进度的命令
}
```

实现差异（2026-11-12 集成）：

- `Report` 增加了 `Warnings []string`，用于记录“命令成功但结果需要提示”的情况（例如休眠文件已关闭命令执行完成但 `hiberfil.sys` 仍在、文件整理跳过了某些目录）。它不替代 `Errors`：`Errors` 表示失败，`Warnings` 表示非致命提示。
- 后端已填充并聚合该字段，但前端仍有渲染缺口：`SystemMaintenanceView` 只渲染 `ModuleResult.Warnings`（模块卡片内）和模块级扫描结果，**未渲染执行结果 `lastReport.warnings`**；`BackupsPanel.vue` 的恢复结果同样**未渲染 `lastRestore.warnings`**。这是已知的 UI 后续项，不影响执行结果与日志；修复方式是在两处结果卡片中分别按 `lastReport.warnings` / `lastRestore.warnings` 追加提示列表。

### 4.4 模块接口

```go
type Module interface {
    Meta() Meta
    Scan(ctx context.Context, env *Env, opts ScanOptions, progress func(Progress)) (ModuleResult, error)
    Execute(ctx context.Context, env *Env, req ExecuteRequest, progress func(Progress)) (Report, error)
    Preview(ctx context.Context, env *Env, req ExecuteRequest) (string, error)
}

type BackupRestorer interface {
    Restore(ctx context.Context, env *Env, backup Backup, manifest Manifest) (Report, error)
}
```

- `Preview` 返回确认框展示的具体动作/命令文本，由后端生成，前端不硬编码命令，避免前后端文案漂移。
- `Preview` 不执行任何系统操作，只根据模块、动作、选中条目和选项生成文本；也要重新校验会话白名单。

`Env` 注入：

```go
type Env struct {
    Policy    *safety.Policy
    Logger    *config.Logger
    Runner    CommandRunner
    Registry  RegistryAccess
    Paths     PathResolver
    Backups   BackupStore
    Now       func() time.Time
    IsAdmin   bool
}
```

- `CommandRunner` / `RegistryAccess` / `PathResolver` 都是接口，测试时可用假实现。
- 模块不得直接调用 `os/exec`、不得直接拼 PowerShell 字符串；所有命令通过 `Runner` 的固定 `Command{Exe, Args}` 执行。
- 模块不得自行读取全局环境变量决定目标路径；路径通过 `PathResolver` 获取，便于测试。

### 4.5 模块注册表与会话

- `maintenance.Registry` 在启动时注册所有模块，校验 ID、Group、Risk、Actions 唯一性。
- `maintenance.Session` 保存“最近一次扫描”的条目：
  - `map[moduleID]map[itemID]Item`
  - 每个模块独立；扫描新结果会替换旧结果。
  - TTL 1 小时；执行时同时检查 TTL 和管理员状态。
  - 执行请求中任何不在会话中的 ID 都跳过并记录“条目不在本次扫描结果中”。
- 会话白名单是新增能力的核心安全边界：前端无法构造任意文件路径、注册表键或任务名来执行。
- 模块扫描可以包含“由本应用备份的已禁用条目”（启动项需要这样展示），这些条目同样写入会话；它们的执行只允许走对应模块的恢复/启用逻辑。

## 5. 模块清单

### 5.1 缓存规则扩充（JSON，无新代码）

新增规则放入 `assets/rules/browser.json`、`app.json`、`system.json`，沿用现有 `Rule` 模型。所有规则必须：

- `deleteMode: contents` 或 `files`。
- 只指向明确的缓存/日志目录，不碰用户数据目录。
- 中高风险规则 `enabledByDefault: false`。
- 需要管理员的规则 `requiresAdmin: true`。

建议新增规则（路径为常见默认位置；非默认安装由用户自定义目录兜底）：

| 规则 ID | 名称 | 主要路径 | 风险 | 管理员 | 默认 |
|---|---|---|---|---|---|
| `browser.brave` | Brave 缓存 | `%LOCALAPPDATA%\BraveSoftware\Brave-Browser\User Data\*\Cache` 等 6 个缓存目录 | low | 否 | 开 |
| `browser.opera` | Opera / Opera GX 缓存 | `%LOCALAPPDATA%\Opera Software\Opera*Stable\Cache` 等 | low | 否 | 开 |
| `browser.vivaldi` | Vivaldi 缓存 | `%LOCALAPPDATA%\Vivaldi\User Data\*\Cache` 等 | low | 否 | 开 |
| `browser.chromium` | Chromium 缓存 | `%LOCALAPPDATA%\Chromium\User Data\*\Cache` 等 | low | 否 | 开 |
| `browser.librewolf` | LibreWolf 缓存 | `%LOCALAPPDATA%\LibreWolf\Profiles\*\cache2` 等 | low | 否 | 开 |
| `browser.waterfox` | Waterfox 缓存 | `%LOCALAPPDATA%\Waterfox\Profiles\*\cache2` 等 | low | 否 | 开 |
| `browser.edge.channels` | Edge Beta/Dev/Canary 缓存 | `%LOCALAPPDATA%\Microsoft\Edge *\User Data\*\Cache` 等 | low | 否 | 开 |
| `browser.chrome.channels` | Chrome Beta/Dev/Canary 缓存 | `%LOCALAPPDATA%\Google\Chrome *\User Data\*\Cache` 等 | low | 否 | 开 |
| `app.slack` | Slack 缓存 | `%APPDATA%\Slack\Cache`、`Code Cache`、`GPUCache`、`logs` | low | 否 | 开 |
| `app.teams.classic` | Teams（经典版）缓存 | `%APPDATA%\Microsoft\Teams\Cache`、`Code Cache`、`GPUCache`、`logs` | low | 否 | 开 |
| `app.zoom` | Zoom 日志 | `%APPDATA%\Zoom\logs` | low | 否 | 开 |
| `app.spotify` | Spotify 缓存 | `%LOCALAPPDATA%\Spotify\Storage`、`Browser` | low | 否 | 开 |
| `app.notion` | Notion 缓存 | `%APPDATA%\Notion\Cache`、`Code Cache`、`GPUCache` | low | 否 | 开 |
| `app.obsidian` | Obsidian 缓存 | `%APPDATA%\obsidian\Cache`、`Code Cache`、`GPUCache` | low | 否 | 开 |
| `app.adobe.media` | Adobe 媒体缓存 | `%LOCALAPPDATA%\Adobe\Common\Media Cache`、`Media Cache Files` | low | 否 | 开 |
| `app.office.filecache` | Office 文件缓存 | `%LOCALAPPDATA%\Microsoft\Office\16.0\OfficeFileCache` | medium | 否 | 关 |
| `app.onedrive.logs` | OneDrive 日志 | `%LOCALAPPDATA%\Microsoft\OneDrive\logs` | low | 否 | 开 |
| `app.dropbox.cache` | Dropbox 缓存 | `%LOCALAPPDATA%\Dropbox\cache` | low | 否 | 开 |
| `app.jetbrains` | JetBrains 缓存 | `%LOCALAPPDATA%\JetBrains\*\caches`、`log`、`tmp` | low | 否 | 开 |
| `app.vs.componentcache` | Visual Studio 组件缓存 | `%LOCALAPPDATA%\Microsoft\VisualStudio\*\ComponentModelCache` | low | 否 | 开 |
| `app.docker.logs` | Docker Desktop 日志 | `%LOCALAPPDATA%\Docker\log` | low | 否 | 开 |
| `app.yarn` | Yarn 缓存 | `%LOCALAPPDATA%\Yarn\Cache` | low | 否 | 开 |
| `app.cargo` | Cargo 下载缓存 | `%USERPROFILE%\.cargo\registry\cache` | low | 否 | 开 |
| `app.conda` | Conda 包缓存 | `%USERPROFILE%\.conda\pkgs`、`%LOCALAPPDATA%\conda\conda\pkgs` | low | 否 | 开 |
| `app.nuget` | NuGet 全局包 | `%USERPROFILE%\.nuget\packages` | medium | 否 | 关 |
| `app.gradle` | Gradle 缓存 | `%USERPROFILE%\.gradle\caches` | medium | 否 | 关 |
| `app.maven` | Maven 本地仓库 | `%USERPROFILE%\.m2\repository` | medium | 否 | 关 |
| `app.go-mod` | Go 模块缓存 | `%USERPROFILE%\go\pkg\mod` | medium | 否 | 关 |
| `app.pnpm` | pnpm store | `%LOCALAPPDATA%\pnpm\store` | high | 否 | 关 |
| `app.steam` | Steam 缓存 | `%ProgramFiles(x86)%\Steam\appcache`、`htmlcache`、`logs`、`steamapps\shadercache` | medium | 否 | 关 |
| `app.epic` | Epic 启动器缓存 | `%LOCALAPPDATA%\EpicGamesLauncher\Saved\webcache`、`Logs` | low | 否 | 开 |
| `app.battlenet` | 战网缓存 | `%ProgramData%\Blizzard Entertainment\Battle.net\Cache`、`%LOCALAPPDATA%\Blizzard Entertainment\Battle.net\Cache` | low | 否 | 开 |
| `app.gog` | GOG Galaxy 缓存 | `%LOCALAPPDATA%\GOG.com\Galaxy\webcache`、`logs` | low | 否 | 开 |
| `app.ea` | EA App 缓存 | `%LOCALAPPDATA%\Electronic Arts\EA Desktop\Logs`、`Cache` | low | 否 | 开 |
| `system.shader.directx` | DirectX 着色器缓存 | `%LOCALAPPDATA%\D3DSCache` | low | 否 | 开 |
| `system.shader.nvidia` | NVIDIA 着色器缓存 | `%LOCALAPPDATA%\NVIDIA\DXCache`、`GLCache`、`%ProgramData%\NVIDIA Corporation\NV_Cache` | low | 否 | 开 |
| `system.shader.amd` | AMD 着色器缓存 | `%LOCALAPPDATA%\AMD\DxCache`、`GLCache` | low | 否 | 开 |
| `system.shader.intel` | Intel 着色器缓存 | `%LOCALAPPDATA%\Intel\ShaderCache` | low | 否 | 开 |
| `system.crashdumps.user` | 用户崩溃转储 | `%LOCALAPPDATA%\CrashDumps` | low | 否 | 开 |
| `system.inetcache` | 旧版 Internet 缓存 | `%LOCALAPPDATA%\Microsoft\Windows\INetCache` | low | 否 | 开 |
| `system.downloadedinstallations` | 已下载安装包缓存 | `%LOCALAPPDATA%\Downloaded Installations` | low | 否 | 开 |
| `system.prefetch` | 预读取文件 | `%WINDIR%\Prefetch\*.pf` | medium | 是 | 关 |
| `system.livekernel` | 内核实时报告 | `%WINDIR%\LiveKernelReports` | medium | 是 | 关 |
| `system.logs.cbs` | CBS/DISM/Windows Update 日志 | `%WINDIR%\Logs\CBS`、`Logs\DISM`、`Logs\WindowsUpdate` | medium | 是 | 关 |

说明：

- 浏览器只加缓存目录，不加 `Local Storage`、`IndexedDB`、`Session Storage`、`Cookies`、`History`、`Bookmarks`、`Login Data`。
- Electron 应用只加 `Cache`、`Code Cache`、`GPUCache`、`DawnCache`、`GrShaderCache`、`ShaderCache`、`logs`，不加 Service Worker 缓存和本地存储。
- 非默认安装路径（Steam、JetBrains Toolbox 等）由用户自定义规则兜底；后续可增加“从注册表发现安装路径”的模块，不纳入本次范围。

### 5.2 系统维护模块

| 模块 ID | 名称 | 扫描方式 | 执行方式 | 管理员 | 风险 | 默认扫描 | 备份 |
|---|---|---|---|---|---|---|---|
| `system.windowsold` | 旧 Windows 安装 | 检测 `%SystemDrive%\Windows.old`、`$Windows.~BT`、`$Windows.~WS`，统计大小 | 通过 `cleanmgr` 的 VolumeCaches 处理器清理“以前的 Windows 安装”和临时安装文件；失败时引导打开磁盘清理 | 是 | high | 否 | 否 |
| `system.hibernation` | 休眠文件 | `os.Stat(%SystemDrive%\hiberfil.sys)` | `powercfg /hibernate off` | 是 | medium | 是 | 否 |
| `system.restorepoints` | 系统还原点 | PowerShell/CIM `root/default:SystemRestore` 枚举，JSON 输出 | `srclient.dll!SRRemoveRestorePoint(sequence)` | 是 | high | 否 | 否 |
| `system.componentstore` | 组件存储（WinSxS） | `Dism /Online /Cleanup-Image /AnalyzeComponentStore /English` 解析 | `Dism /Online /Cleanup-Image /StartComponentCleanup /English`；可选 `/ResetBase` | 是 | medium / high | 否 | 否 |
| `system.deliveryoptimization` | 传递优化缓存 | 统计 `%ProgramData%\Microsoft\Windows\DeliveryOptimization\Cache` | `Delete-DeliveryOptimizationCache -Force` | 是 | low | 是 | 否 |
| `system.fontcache` | 字体缓存 | 统计 `%WINDIR%\ServiceProfiles\LocalService\AppData\Local\FontCache` | 停止 `FontCache` 服务 → 删除缓存 → 启动服务 | 是 | medium | 是 | 否 |
| `system.storecache` | Microsoft Store 缓存 | 检测 Store 包是否存在 | `wsreset.exe` | 否 | low | 是 | 否 |
| `system.upgradeleftovers` | 升级残留与安装日志 | 统计 `$Windows.~BT`、`$Windows.~WS`、`%WINDIR%\Panther`、`%WINDIR%\Setup\Logs` | 通过 `cleanmgr` 的“临时安装文件 / 安装日志 / Windows 升级日志”处理器清理 | 是 | medium | 是 | 否 |

`DefaultScan` 只决定“快速扫描”是否包含该模块，不代表会自动执行；执行始终需要用户勾选条目并二次确认。Windows.old、还原点、组件存储因为扫描慢或风险高，不进入快速扫描。

关键决策：

- **Windows.old / 升级残留**：优先调用 Windows 自带的磁盘清理处理器，而不是自行 takeown + 删除。`cleanmgr` 使用独立的 sageset ID（如 4242），执行前枚举并保存各 VolumeCaches 子键原有的 `StateFlags4242`，只对目标处理器设为 2，执行 `/sagerun:4242`，结束后恢复原值。若 `cleanmgr` 不存在或失败，报告失败并引导用户打开磁盘清理，不做强制删除。
- **休眠文件**：只支持“关闭休眠”，不提供“缩小休眠文件”选项。关闭后快速启动和混合睡眠会失效，确认框必须说明，并提示可通过 `powercfg /hibernate on` 恢复。
- **系统还原点**：枚举走 CIM/PowerShell（属性名稳定、与语言无关），删除走 `SRRemoveRestorePoint`。默认不勾选任何项，由用户手动选择要删除的项；当前未提供“保留最新一个”快捷选择（后续可加）。系统保护关闭时模块标记为不可用。
- **组件存储**：只使用 DISM 官方命令，不直接删除 WinSxS。扫描不可取消；执行耗时可能超过 20 分钟，执行期间禁止关闭应用，界面显示不确定进度。`/ResetBase` 作为高级选项，默认关闭，确认框说明“之后无法卸载已安装的更新”。
- **传递优化 / Store / 字体缓存**：使用官方命令或服务操作；失败只报告，不绕过服务保护强删。

### 5.3 启动与配置模块

#### `startup.items` 启动项

来源：

- `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` / `RunOnce`
- `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run` / `RunOnce`
- `HKLM\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Run` / `RunOnce`
- 用户启动文件夹：`%APPDATA%\Microsoft\Windows\Start Menu\Programs\Startup`
- 公共启动文件夹：`%ProgramData%\Microsoft\Windows\Start Menu\Programs\Startup`
- 登录触发的计划任务（可选，默认不显示 Microsoft 任务）

展示字段：名称、命令、来源、范围（用户/系统）、条目是否存在、当前状态、发布者（可选，读取 exe 版本信息）。其中“条目是否存在”只根据启动项与备份记录推导，不检测目标可执行文件是否仍然存在。

扫描结果 = 活跃条目 + 本应用备份中仍可恢复的禁用条目：

- 禁用条目 `state=disabled`，`Detail` 显示“由 TrashCleanup 于 <时间> 禁用”，`Item.ID` 保持稳定，因此启动项页始终能看到并一键恢复，不需要去设置里的备份页找回。
- 备份记录缺失或损坏时 `state=unknown`，只展示，不提供启用操作。
- 活跃条目和备份条目使用同一个稳定 ID 规则（来源 + 键/文件夹 + 值名/文件名），保证禁用/启用前后是同一行。

状态：

- 读取 `StartupApproved\Run`、`StartupApproved\StartupFolder` 的二进制值，首字节 `2`/`6` 视为启用，`3` 视为禁用；无法解析时标记 `unknown`，仅展示不操作。
- 计划任务状态来自 `Get-ScheduledTask` / schtasks 查询结果。

执行：

- `disable`：
  - Run/RunOnce：把值名、类型、数据、所在键和 `StartupApproved` 原始字节写入备份清单，然后删除 Run 值。
  - 启动文件夹：把 `.lnk` 移动到备份目录。
  - 计划任务：记录原始状态后 `Disable-ScheduledTask`。
- `enable`：按备份清单恢复 Run 值 / `.lnk` / 原状态；恢复后条目仍在列表中，状态变回 `enabled`。
- `delete`：注销/删除选中的启动项，使其不再自启；确认框明确说明不可恢复。普通 Run/RunOnce 值和启动文件夹快捷方式会先写入备份再删除，随后立即删除该备份；计划任务会先备份，再通过 `Unregister-ScheduledTask` 注销，注销成功后删除备份。默认不提供“删除”，只提供“禁用”；高级操作里才显示删除。
- 管理员：HKLM/公共启动文件夹/系统计划任务需要管理员；HKCU/用户启动文件夹不需要。模块整体 `RequiresAdmin=false`，条目级标记。

#### `registry.residue` 注册表残留

只做高置信度、可解释的两类：

1. **失效卸载项**（`Uninstall`）
   - 枚举 `HKLM\Software\Microsoft\Windows\CurrentVersion\Uninstall`、`HKLM\Software\WOW6432Node\...\Uninstall`、`HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall`。
   - 跳过 `SystemComponent=1`、`ParentKeyName`、`ReleaseType=Update` 且无独立卸载信息的条目。
   - `WindowsInstaller=1` 且含 ProductCode：调用 `msi.dll!MsiQueryProductStateW`，产品不存在时标记。
   - 其他条目：解析 `UninstallString` 的绝对 exe 路径；若 exe 不存在且 `InstallLocation` 为空/不存在，标记为失效。只标记、不自动选择。
2. **失效 App Paths**
   - 枚举 `HKLM\Software\Microsoft\Windows\CurrentVersion\App Paths`、`WOW6432Node`、`HKCU`。
   - 默认值或 `Path` 指向的 exe 不存在时标记。
   - 支持环境变量展开；无法解析的条目跳过并记录。

不做：文件关联、COM CLSID、共享 DLL、服务、驱动、Winsock、MUI Cache、Installer 缓存。

执行：

- 备份使用自有 JSON 格式，不调用 `reg.exe import`：
  - 键删除：递归读取子键的 values/subkeys，写成 `registry-key.json`（含 hive、view、key、values、subkeys）。
  - 值删除：写 `registry-value.json`（含 hive、view、key、value、type、data）。
- 备份写入成功后才删除；备份失败则跳过该条目并记录，不删除。
- 删除通过 `golang.org/x/sys/windows/registry`，按 32/64 位视图打开，只删除扫描会话中确认的键/值。
- 恢复：只接受本模块生成的 JSON 备份，逐项验证 hive/view/key 仍在模块允许范围内（Uninstall / App Paths），再通过 registry API 重建；不接受 `.reg` 文件或任意键路径。恢复前在确认框展示将要恢复的键/值。
- 风险 high，默认不勾选；HKLM 条目需要管理员，HKCU 不需要。建议执行前创建系统还原点（界面提供按钮，不强制）。

### 5.4 文件整理模块

| 模块 ID | 名称 | 扫描范围 | 执行 | 风险 | 默认 |
|---|---|---|---|---|---|
| `files.emptyfolders` | 空文件夹 | 默认用户桌面、文档、下载、图片、视频、音乐；可添加目录 | 再次确认仍为空后移入回收站；根目录和排除项不动 | low | 否 |
| `files.brokenshortcuts` | 失效快捷方式 | 默认用户桌面、用户开始菜单、快速启动；可选公共桌面/开始菜单 | 解析 `.lnk` 目标，不存在则移入回收站 | low | 否 |
| `files.oldinstallers` | 旧安装包 | 默认下载目录；`.exe/.msi/.msix/.appx/.zip/.7z/.rar/.iso`，超过 N 天（默认 90） | 移入回收站 | medium | 否 |

说明：

- 用户文件默认移入回收站。五个用户文件类型都走回收站；其中空文件夹、失效快捷方式、旧安装包始终只能移入回收站，不提供永久删除。只有现有大文件/重复文件页面提供“永久删除（不进入回收站）”选项，默认不勾选；系统缓存/日志才默认永久删除。
- 扫描范围按模块独立配置：`ModuleRoots[moduleID]` 保存默认目录；用户可在卡片上修改并持久化。`ScanMaintenance` 请求可以传一次性 `Roots` 覆盖；后端用 `safety.CanonicalPath` + 保护名单校验每个根，拒绝驱动器根、系统保护目录和重解析点。用户新增目录与默认目录的关系在 UI 中明确显示（追加或替换）。
- 扫描时排除系统保护目录、重解析点、排除项；执行时重新检查路径和会话白名单。
- 空文件夹只处理“叶子空目录”，不删除扫描根；默认不扫描 `AppData`，避免破坏应用预期目录。
- 失效快捷方式使用 COM `IShellLink` 解析；无法解析的 `.lnk` 标记为“未知”但不默认勾选。
- 旧安装包只按扩展名 + 修改时间判断，不做内容识别；用户必须手动勾选。

### 5.5 大文件 / 重复文件

- 现有页面保留，归入“文件整理”导航组。
- 大文件页面增加筛选：按扩展名、按修改时间（如“超过 180 天未修改”）。
- `DeleteFiles` 默认改为移入回收站；确认框提供“永久删除（不进入回收站）”选项，默认不勾选。
- 后端接口改为 `DeleteFiles(req FileDeleteRequest)`，`FileDeleteRequest{Paths []string, Permanent bool}`；两种删除方式都走现有安全校验、排除项和会话白名单，回收站走 `winutil.RecyclePaths`。
- 重复文件保持手动勾选，不自动每组保留一个。

## 6. 备份与恢复

备份根目录：`%AppData%\TrashCleanup\backups\`

```
backups/
├─ registry/
│  └─ 20261110-153000-1/
│     ├─ manifest.json
│     └─ item-0001.json
├─ startup/
│  └─ 20261110-153500-2/
│     ├─ manifest.json
│     └─ value-0001.json / shortcut-0001.lnk
├─ tasks/
│  └─ 20261110-154000-3/
│     └─ manifest.json
└─ index.json
```

备份清单字段：

```json
{
  "version": 1,
  "id": "20261110-153000-1",
  "moduleId": "registry.residue",
  "createdAt": "2026-11-10T15:30:00+08:00",
  "description": "注册表残留清理，删除 3 项",
  "items": [
    {
      "kind": "registryKey",
      "hive": "HKLM",
      "view": 64,
      "key": "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\Example",
      "file": "item-0001.json",
      "sha256": "..."
    }
  ]
}
```

规则：

- 先写备份，成功后再执行删除/修改。
- 备份存储不可写、磁盘满或清单无法落盘：整批中止。
- 单个条目的备份写入/导出失败：跳过该条目并继续处理其他条目，报告中列出原因。
- 备份保留天数默认 30 天，可配置；启动时清理过期备份。
- 备份是本地用户可写的数据，恢复时按不可信输入处理：
  - 校验清单格式、sha256、文件存在、文件位于备份目录内。
  - 逐项验证目标仍在模块允许范围内（例如注册表只能恢复到 Uninstall / App Paths 根下，启动项只能恢复到 Run / Startup 文件夹）。
  - 不使用 `reg import` 或任意命令执行备份内容。
  - 恢复前在确认框展示将要恢复的目标；任何一项校验失败则拒绝恢复该项。
- 恢复也是写操作，必须二次确认并写日志。
- 系统命令类模块无法备份（Windows.old、休眠文件、还原点、WinSxS），确认框必须明示“不可恢复”。

备份存储接口（实现）：

```go
type BackupStore interface {
    Create(moduleID, description string, files map[string][]byte, items []ManifestItem) (Backup, error)
    List() ([]Backup, error)
    Load(id string) (Backup, Manifest, error)
    LoadFile(backupID, name string) ([]byte, error)
    Remove(id string) error
    Prune(now time.Time, retentionDays int) error
}
```

`Remove(id string) error` 为设置页“删除备份”提供支持：只允许删除备份根目录内、ID 合法的备份；删除前校验目录边界，拒绝路径穿越。备份保留仍由 `Prune` 按 `BackupRetentionDays` 处理。

## 7. 安全设计

### 7.1 执行边界

- 前端只能提交 `moduleID + itemIDs + action + options`，不能提交路径、注册表键、任务名或命令。
- 所有 itemID 必须在当前扫描会话中；默认 TTL 1 小时；扫描新结果会替换旧会话。
- 模块执行前重新校验目标：
  - 文件路径：规范化、排除项、重解析点、系统保护目录、会话白名单。
  - 注册表：hive/view/key 必须与扫描时记录一致；只允许删除清单中的键/值。
  - 启动项：来源、键、值名、任务路径必须与扫描时一致。
  - 系统命令：目标路径必须是模块固定的已知路径，拒绝用户输入拼接。
- 管理员检查在扫描和执行两个阶段都做；非管理员不能执行需要管理员的条目。
- `RestoreBackup` 把备份当不可信输入：重新校验清单、sha256、目标允许范围；不接受 `.reg` 导入、任意脚本或任意注册表键。恢复确认框展示实际目标。

### 7.2 命令执行

- 只使用 `exec.Command`，不使用 `cmd /c` 拼接用户输入。
- 固定可执行文件和参数数组；路径作为独立参数传入。
- 设置 `CREATE_NO_WINDOW`，避免黑框。
- 使用 Job Object 管理进程树；超时或取消时终止整个进程树。
- 超时：扫描默认 10 分钟；普通执行 15 分钟；DISM 执行 60 分钟；系统还原点枚举 5 分钟。
- 捕获 stdout/stderr，输出解码支持 UTF-16LE（BOM/NUL 模式）、UTF-8 和 OEM 代码页；错误信息只取末尾若干行，避免 UI 爆炸。
- DISM 使用 `/English` 强制英文输出，避免中文系统解析失败；仍保留解析失败时的降级提示。

### 7.3 系统对象专用校验

- `system.windowsold`：只允许 `%SystemDrive%\Windows.old`、`$Windows.~BT`、`$Windows.~WS`；必须存在、不能是重解析点；执行通过 cleanmgr 处理器，不直接 `RemoveAll`。
- `system.hibernation`：只允许 `%SystemDrive%\hiberfil.sys`；执行只调用 `powercfg`。
- `system.restorepoints`：只能删除 CIM 枚举出的 sequence number；不删除卷影副本；执行前再次确认系统保护仍开启。
- `system.componentstore`：只调用 DISM；不提供任意参数；`/ResetBase` 必须显式勾选。
- `system.fontcache`：只操作 FontCache 服务与已知缓存目录；服务停止失败则中止。
- `system.deliveryoptimization` / `system.storecache`：只调用官方 cmdlet / 固定 exe。

### 7.4 日志

扩展现有日志：

- 复用 `clean-YYYY-MM-DD.log` 格式，`ruleID` 字段写模块 ID，`path` 写目标路径/注册表键/任务名。
- 备份日志 `backup-YYYY-MM-DD.log`：`config.Logger.LogBackup` 已实现且有单测，但当前没有生产调用方，实际不会生成该文件；该能力保留待后续接入（备份创建/恢复/删除仍会写主清理日志与备份清单）。
- 每条执行/跳过/失败都写日志，包含原因。
- 日志保留沿用现有配置；备份保留单独配置。

## 8. 前后端接口

在 `app.go` 新增：

| 方法 | 说明 |
|---|---|
| `GetMaintenanceModules() ([]maintenance.Meta, error)` | 返回所有模块元数据 |
| `ScanMaintenance(req maintenance.MaintenanceScanRequest) (maintenance.ScanResult, error)` | 扫描指定模块；`Modules` 为空表示 `DefaultScan` 模块；`Roots` 用于文件整理模块 |
| `CancelMaintenance() error` | 取消当前维护扫描 |
| `PreviewMaintenance(req maintenance.ExecuteRequest) (string, error)` | 返回确认框展示的具体动作/命令文本，不执行 |
| `ExecuteMaintenance(req maintenance.ExecuteRequest) (maintenance.Report, error)` | 执行单个模块的选中条目 |
| `ListBackups() ([]maintenance.Backup, error)` | 列出备份 |
| `RestoreBackup(id string) (maintenance.Report, error)` | 恢复备份 |
| `DeleteBackup(id string) error` | 删除指定备份及其文件；校验备份 ID 与目录边界 |

事件：

- `maintenance:progress`：`maintenance.Progress`，节流约 10 次/秒。
- `maintenance:done`：`{ taskId }`。
- 执行阶段也使用 `maintenance:progress`，`phase` 为 `execute`；DISM 等设置 `indeterminate=true`。

现有 `ScanJunk` / `CleanJunk` / `ScanLargeFiles` / `ScanDuplicates` 保持不变。`DeleteFiles(paths []string)` 改为 `DeleteFiles(req FileDeleteRequest)`：

```go
type FileDeleteRequest struct {
    Paths     []string `json:"paths"`
    Permanent bool     `json:"permanent"` // false = 移到回收站（默认）
}
```

前端确认框默认 `Permanent=false`；永久删除选项必须显式勾选。

## 9. 界面设计

### 9.1 导航

左侧导航调整为：

- **清理**：概览、系统垃圾、浏览器缓存、应用缓存
- **系统**：系统维护、启动项、注册表
- **文件**：文件整理（入口页）、大文件、重复文件
- **设置**

概览页保持现有垃圾清理布局；增加一个“系统维护”提示卡，说明系统维护是独立扫描，不自动包含在垃圾扫描中（避免默认扫描触发 DISM 等慢任务）。

### 9.2 系统维护页

- 顶部两个扫描入口：“快速扫描”（`DefaultScan` 模块）和“全部扫描”（当前页全部模块，包含 Windows.old/还原点/DISM 等慢速项，点击前提示耗时）。扫描中显示“取消扫描”。
- 模块卡片列表：名称、说明、风险徽章、需管理员徽章、预估大小/条目数。
- 扫描完成后展开条目列表，显示路径/大小/状态；高风险条目默认不勾选。
- 每个模块卡片独立选择和执行，底部操作栏只针对当前展开模块；不做跨模块批量执行，避免一次确认里混入多个不同风险的动作。
- 确认框显示：
  - 模块名称与动作（清理 / 关闭休眠 / 删除还原点 / 清理组件存储）。
  - 后端 `PreviewMaintenance` 返回的具体动作/命令文本（只读展示，便于透明）。
  - 风险说明、是否需要管理员、是否可恢复。
  - 高风险操作要求勾选“我已了解此操作不可撤销/会禁用快速启动”等确认项。
- DISM 执行时显示不确定进度和“请勿关闭应用”提示，不提供取消按钮。

### 9.3 启动项页

- 顶部筛选：全部 / 用户 / 系统 / 启动文件夹 / 计划任务；是否包含 Microsoft 任务。
- 表格列：名称、命令、来源、范围、条目是否存在、状态、操作。“条目是否存在”表示启动项/备份记录是否仍在，不表示可执行文件目标存在。
- 状态开关：启用/禁用；已禁用的条目仍留在列表中，显示“由 TrashCleanup 禁用”，可以直接重新启用。删除放在“更多”菜单，二次确认。
- 顶部提示“禁用会先备份，可在本页直接重新启用，也可在设置 → 备份与恢复中还原”。
- 非管理员时系统级条目显示“需管理员”，提供提权按钮。

### 9.4 注册表页

- 先扫描，再按“失效卸载项 / 失效 App Paths”分组。
- 每行显示：名称、注册表路径、问题原因（如“卸载程序不存在”）、风险、需管理员。
- 默认不勾选；支持全选当前分组（仍然默认高风险确认）。
- 底部“备份并修复”按钮；确认框说明备份位置和恢复入口。
- 扫描结果为空时显示“未发现高置信度残留”，不要用“注册表已优化”等误导文案。

### 9.5 文件整理页

- 三个卡片：空文件夹、失效快捷方式、旧安装包。
- 每个卡片可配置扫描范围（目录选择）和参数（旧安装包天数）。
- 结果列表支持勾选、定位文件、移到回收站。
- 确认框只提供“移到回收站”，不提供永久删除选项。
- 操作成功显示“已移入回收站”，并提供打开回收站按钮。

### 9.6 备份与恢复

设置页新增区块：

- 备份列表：时间、模块、条目数、说明。
- 操作：恢复、打开备份目录、删除备份。
- 配置：备份保留天数（默认 30）、旧安装包天数（默认 90）、是否在注册表修复前提示创建还原点。

## 10. 配置变更

`config.Config` 新增字段（保持向后兼容）：

```go
type Config struct {
    // 现有字段...
    Version                    int                 `json:"version"`                    // 升级为 2
    MaintenanceDisabled        []string            `json:"maintenanceDisabled"`        // 禁用的模块 ID
    BackupRetentionDays        int                 `json:"backupRetentionDays"`        // 默认 30
    OldInstallerDays           int                 `json:"oldInstallerDays"`           // 默认 90
    ModuleRoots                map[string][]string `json:"moduleRoots"`                // 文件整理模块 -> 默认扫描根
    FileDeleteMode             string              `json:"fileDeleteMode"`             // recycle（默认）/ permanent
    IncludeMicrosoftTasks      bool                `json:"includeMicrosoftTasks"`      // 默认 false
    RegistryRestorePointPrompt bool                `json:"registryRestorePointPrompt"` // 默认 true
}
```

- `Normalize` 为新增字段填默认值；旧版本配置直接加载，不重置。
- `Version` 从 1 升到 2；保存时写新版本，加载时不因版本差异报错。
- `MaintenanceDisabled` 与现有 `DisabledRules` 分开，避免规则 ID 和模块 ID 冲突。
- `ModuleRoots` 为空表示各模块使用内置默认目录；值为空数组表示“只扫描默认目录”，非空表示覆盖默认目录。
- `FileDeleteMode` 默认 `recycle`；前端确认框可以单次覆盖为永久删除。
- 设置页保存配置后，维护模块列表和默认扫描范围即时生效。

## 11. 性能与并发

- 维护扫描默认一次只跑一个模块，避免 DISM、还原点枚举、文件遍历互相抢占磁盘/CPU。
- 用户可选择多个轻量模块并行；实现上先串行，后续按需增加受限并发（最多 2 个）。
- 每个模块必须响应 `context.Context`；文件遍历和注册表枚举定期检查取消。
- 进度事件节流 100ms；DISM 等外部命令用 `indeterminate`，避免假进度。
- 扫描结果条目上限：每个模块默认 2000 条，超出截断并提示“仅显示前 2000 项”；注册表和启动项通常远低于此。
- 大文件/重复文件保持现有并发策略，不与维护扫描同时运行；App 层用一个全局维护任务锁。

## 12. 测试策略

### 单元测试

- `maintenance` 框架：
  - 模块注册：重复 ID、未知 Group、未知 Risk、空 Actions、未声明选项报错。
  - 会话白名单：只允许当前扫描条目、TTL 过期、模块隔离、重复扫描替换。
  - 备份存储：创建、读取、恢复校验、sha256 校验、目标允许范围校验、过期清理、损坏清单报错。
  - 命令运行器：参数不经过 shell、超时终止进程树、UTF-16LE/UTF-8/OEM 输出解码。
  - `Preview`：只生成文本、不执行；未扫描 ID 被拒绝。
- 各模块：
  - `windowsold`：假路径解析 + 假命令运行器，验证 cleanmgr 参数、sageset 原值恢复、失败不删除。
  - `hibernation`：假 `hiberfil.sys` 路径 + 假 `powercfg` 调用，验证非管理员拒绝、命令参数。
  - `restorepoints`：假 CIM JSON、假 `SRRemoveRestorePoint`，验证 sequence 过滤、只删除选中项、系统保护关闭提示。
  - `componentstore`：样本英文输出解析、`/ResetBase` 选项、超时、失败输出截断。
  - `deliveryoptimization` / `fontcache` / `storecache`：假命令运行器，验证固定参数和服务操作顺序。
  - `startup`：HKCU 临时键 + 临时启动文件夹 + 假计划任务接口；验证禁用/启用/删除、禁用后仍出现在扫描结果中、稳定 ID、备份清单、`StartupApproved` 字节保留、管理员条目过滤。
  - `registryresidue`：HKCU 临时键；验证 MSI 产品状态、卸载 exe 存在性、App Paths、32/64 视图、备份失败跳过条目、JSON 备份恢复、越界恢复被拒绝。
  - `emptyfolders`：临时目录树；验证叶子空目录、排除项、根目录不删、执行前复查。
  - `brokenshortcuts`：假 `.lnk` 解析器；验证目标存在/不存在、未知不默认勾选、回收站调用。
  - `oldinstallers`：临时文件 + 修改时间；验证扩展名、天数、范围。
- `app_test.go`：
  - `ScanMaintenance` 会话写入、`ExecuteMaintenance` 拒绝未扫描 ID、`PreviewMaintenance` 不执行。
  - 非管理员执行管理员条目被拒绝。
  - 配置版本升级和新增字段默认值。
  - `DeleteFiles` 默认调用回收站，`Permanent=true` 才永久删除；两者都走会话白名单。
- `winutil/recycle`：
  - 参数构造、空列表、失败返回；真实回收站操作放手动测试。

### 集成与手动测试

- 在 Windows 10 22H2 / Windows 11 虚拟机快照中测试，避免在宿主机执行高风险操作。
- 手动清单：
  - 普通权限扫描 → 提权 → 重新扫描 → 执行管理员模块。
  - Windows.old 清理：确认 cleanmgr 处理器可用，执行后目录消失，失败时有引导。
  - 休眠文件：关闭后 `hiberfil.sys` 消失，快速启动状态变化提示正确；重新开启恢复。
  - 系统还原点：枚举、手动选择删除、系统保护关闭时的提示。
  - 组件存储：分析、清理、`/ResetBase` 二次确认、执行期间 UI 状态。
  - 启动项：禁用/启用/删除、重启后状态、备份恢复、任务管理器状态一致性。
  - 注册表：JSON 备份可恢复、恢复后键/值回来、越界备份被拒绝、MSI 条目误报检查。
  - 文件整理：空文件夹、快捷方式、旧安装包移入回收站并可还原。
- 前端：`npm run build`、`wails build`、手动走查确认框/取消/提权/空状态/错误状态。

## 13. 实施阶段

| 阶段 | 内容 |
|---|---|
| P0 | 维护框架：models、registry、session、backup、runner、Env、App API 骨架、通用维护页面 |
| P1 | 缓存规则扩充（JSON + 测试）；系统维护低风险模块（传递优化、Store、字体缓存、升级日志规则） |
| P2 | 系统高风险模块（Windows.old、休眠、还原点、组件存储） |
| P3 | 启动项模块 + 备份/恢复 UI |
| P4 | 注册表残留模块 + 备份/恢复 |
| P5 | 文件整理模块（空文件夹、失效快捷方式、旧安装包）+ 回收站辅助 |
| P6 | 导航/概览整合、设置页、日志、测试补齐、打包验证 |

每个阶段独立可运行、可测试、可提交；不要求一次性交付全部模块才可用。

## 14. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 注册表误删导致软件异常 | 只做高置信度两类；默认不勾选；删除前强制写入 JSON 备份；删除后可在设置中恢复 |
| 启动项误禁用导致软件不自启 | 默认只禁用不删除；备份原值/快捷方式/任务状态；禁用后仍留在列表中可一键恢复；界面明确提示 |
| Windows.old 清理失败或破坏回滚 | 使用 cleanmgr 官方处理器；不自行 takeown 强删；失败引导磁盘清理；高风险确认 |
| 休眠文件关闭影响快速启动 | 确认框明确说明；可重新开启；不默认勾选 |
| 还原点删除不可恢复 | 默认不勾选；由用户手动选择要删除的项（暂无“保留最新一个”快捷选择）；删除前二次确认；只删选中的 sequence |
| DISM 耗时长/失败 | 使用 `/English` 解析；执行期间禁止关闭；60 分钟超时；失败保留输出末尾；`/ResetBase` 默认关闭 |
| 外部命令输出乱码 | UTF-16LE/UTF-8/OEM 解码；DISM 强制英文；解析失败降级为提示 |
| 命令注入 | 固定命令模板、参数数组、无 shell；前端只传 itemID |
| 备份文件被篡改导致提权或误恢复 | 备份按不可信输入校验；恢复只允许模块范围内的目标；不使用 `reg import` 或任意命令 |
| 用户文件误删 | 大文件/重复文件默认移入回收站，永久删除需显式勾选；空文件夹/快捷方式/旧安装包只能移入回收站；系统缓存才默认永久删除；执行前复查 |
| 回收站空间不足导致移动失败 | 报告失败并保留原文件；提示用户清理回收站或检查磁盘空间（大文件/重复文件可选择永久删除） |
| 扫描过慢 | 模块串行、可取消、条目上限、进度节流；DISM 单独提示 |
| 备份占空间 | 默认保留 30 天，启动时清理；设置页可手动删除 |
| 配置升级破坏旧配置 | 新增字段全部有默认值；旧配置直接加载；损坏时沿用现有备份/重置逻辑 |

## 15. 决策记录

- **为什么缓存规则不改成模块**：规则是纯路径匹配，现有引擎已经稳定；改成模块只会增加重复代码。
- **为什么新对象用独立模块**：注册表、启动项、DISM、还原点、回收站的文件操作机制完全不同，无法用统一 `delete` 动作安全表达。
- **为什么用户文件默认进回收站**：系统缓存可以重建，用户文件不能假设可重建；大文件、重复文件、空文件夹、失效快捷方式、旧安装包统一默认移入回收站。大文件/重复文件在确认框保留显式永久删除选项；空文件夹、失效快捷方式、旧安装包不提供永久删除。
- **为什么启动项禁用后仍显示**：备份记录合并进扫描结果，用户可以在原页面直接重新启用，不必去备份页找回；ID 保持稳定。
- **为什么执行按模块进行**：不同模块的风险、备份方式、管理员要求差异大；一次确认只处理一个模块，避免批量操作里混入高风险动作。
- **为什么注册表备份不用 `reg import`**：备份文件是用户可写数据，恢复时按不可信输入处理；自有 JSON + 目标允许范围校验可以避免任意注册表键注入。
- **为什么注册表只做两类**：注册表“深度清理”误报率高、收益低，不符合本项目的安全定位；高置信度残留可以解释、可以备份、可以恢复。
- **为什么 Windows.old 用 cleanmgr**：避免自行改 ACL 和强删系统目录；使用 Windows 自带清理处理器，失败时明确引导，不冒险。
- **为什么计划任务默认排除 Microsoft 任务**：系统任务数量多、误操作影响大；用户可在筛选里显式包含。
- **为什么高风险模块默认不勾选**：与现有 `risk` 规则策略一致；扫描可以展示，但执行必须用户主动选择。

## 16. 留给实现者的决定

- 缓存规则的具体路径以目标 Windows 版本实际存在为准；不存在的路径扫描时自然跳过，不需要额外兼容代码。
- 各模块的具体 UI 文案可在实现时调整，但风险说明和不可恢复提示必须保留。
- 备份清单的具体 JSON 字段可在实现时微调，但必须包含恢复所需的全部信息。
- 模块内部是否拆分文件、是否复用 helper，由实现者按代码规模决定。
- 计划任务和 UWP 启动项的覆盖深度可在实现时按 API 可用性调整；最低要求是 Run/RunOnce + 启动文件夹 + 登录触发计划任务。
