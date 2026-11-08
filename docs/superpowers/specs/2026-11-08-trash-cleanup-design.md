# TrashCleanup 设计文档

- 日期：2026-11-08
- 状态：已确认
- 项目：Windows 垃圾清理软件（工作名 TrashCleanup）

## 1. 背景与目标

构建一款面向 Windows 10/11 的桌面垃圾清理软件，提供可视化扫描、分类预览与安全清理。

V1 目标：

- 清理系统临时文件、浏览器缓存、应用缓存。
- 提供大文件查找与重复文件检测。
- 默认普通权限运行，需要时按需提权。
- 内置规则 + 用户自定义目录/排除项。
- 删除操作安全、可审计。

### 非目标（V1 不做）

注册表清理、软件卸载、启动项管理、定时自动清理、托盘后台常驻、云规则更新、文件粉碎、删除撤销。缓存类垃圾为永久删除，操作写入日志。

## 2. 技术选型

| 项目 | 选择 | 理由 |
|------|------|------|
| 桌面框架 | Wails 2.x 稳定版 | 单个 exe、Go 直接访问 Windows API、前端用 Web 技术；实现时核实当前稳定版本，若已有稳定 v3 再评估，前后端绑定层设计保持不变 |
| 后端 | Go 1.23+ | 本机已安装；文件系统与 Windows API 支持好 |
| 前端 | Vue 3 + TypeScript + Vite | 开发效率高、生态成熟 |
| 状态/路由 | Pinia + Vue Router | 页面状态清晰，避免组件间耦合 |
| UI | 自建轻量 CSS 设计系统 + lucide-vue-next 图标 | 不引入重型 UI 库，控制体积与视觉一致性 |
| WebView | WebView2 运行时 | Win11 自带；Win10 缺失时提示安装 |
| 目标平台 | Windows 10 22H2+ / Windows 11，x64 | V1 仅支持 x64 |

## 3. 架构

```
┌───────────────────────────────────────────┐
│ Vue 3 + TypeScript 前端 (WebView2)         │
│ 概览 / 分类详情 / 大文件 / 重复文件 / 设置  │
└──────────▲──────────────┬─────────────────┘
   Events  │              │ Bindings（方法调用）
┌──────────┴──────────────▼─────────────────┐
│ Go 后端 (Wails)                            │
│  app.go        对外 API + 进度事件推送      │
│  cleaner/      规则加载·扫描·清理·报告      │
│  safety/       路径校验·危险目录防护        │
│  largefiles/   大文件扫描                   │
│  duplicates/   重复文件检测                 │
│  winutil/      管理员检测·UAC 提权·进程检测 │
│  config/       AppData 配置与日志           │
└───────────────────────────────────────────┘
```

设计原则：

- `internal/*` 不依赖 Wails/UI，可独立单测。
- 前后端只通过 Wails 绑定方法与事件通信。
- 扫描/清理全程使用 `context.Context` 支持取消。

### 目录结构

```
TrashCleanup/
├─ main.go
├─ app.go                  # Wails 应用与绑定方法
├─ wails.json
├─ internal/
│  ├─ cleaner/             # 规则、扫描、清理、报告
│  ├─ safety/              # 路径安全策略
│  ├─ largefiles/          # 大文件扫描
│  ├─ duplicates/          # 重复文件检测
│  ├─ winutil/             # 管理员检测、UAC、进程检测
│  └─ config/              # 配置与日志
├─ assets/rules/           # 内置规则 JSON（go:embed）
├─ frontend/               # Vue 3 应用
└─ build/                  # 图标、manifest 等
```

## 4. 前后端接口

Go 暴露给前端的方法：

| 方法 | 说明 |
|------|------|
| `ScanJunk(categories []string) (ScanResult, error)` | 扫描指定类别的垃圾 |
| `CleanJunk(req CleanRequest) (CleanReport, error)` | 清理选中的规则/分类 |
| `CancelScan() error` | 取消当前扫描 |
| `ScanLargeFiles(req LargeFilesRequest) (LargeFilesResult, error)` | 大文件扫描 |
| `ScanDuplicates(req DuplicatesRequest) (DuplicatesResult, error)` | 重复文件扫描 |
| `DeleteFiles(paths []string) (CleanReport, error)` | 删除大文件/重复文件中用户选中的文件 |
| `GetConfig() (Config, error)` / `SaveConfig(cfg Config) error` | 读取/保存配置 |
| `GetAdminStatus() bool` | 当前是否管理员 |
| `RelaunchElevated() error` | 通过 UAC 重启提权 |
| `OpenInExplorer(path string) error` | 在资源管理器中定位 |
| `OpenLogFolder() error` | 打开日志目录 |

事件：

- `scan:progress`：`{ taskId, category, scannedFiles, scannedBytes, currentPath }`，节流约 10 次/秒。
- `scan:done`：任务结束（正常完成或取消）。

返回结构中包含成功、跳过、失败明细及原因；前端不依赖异常做常规流程控制。

## 5. 规则模型

内置规则以 JSON 形式通过 `go:embed` 打包，分为 `system / browser / app` 三类。

```json
{
  "id": "system.temp.user",
  "category": "system",
  "name": "用户临时文件",
  "description": "当前用户的临时目录",
  "action": "delete",
  "paths": ["%TEMP%"],
  "include": ["**/*"],
  "exclude": [],
  "deleteMode": "contents",
  "requiresAdmin": false,
  "risk": "low",
  "enabledByDefault": true
}
```

字段说明：

- `action`：`delete`（路径删除）或 `emptyRecycleBin`（清空回收站）。
- `paths`：支持环境变量、`*` 通配（用于浏览器多 Profile）。
- `deleteMode`：`contents` 仅删除目录内容、保留规则根目录；`files` 删除匹配文件（用于文件级规则）。
- `risk`：`low / medium / high`；中高风险规则默认关闭并在界面提示。
- 用户可禁用内置规则、添加自定义清理目录（生成 `user.*` 规则）、添加全局或单规则排除项。

### 内置规则范围

系统（`system`）：

- 用户临时文件 `%TEMP%`（低风险）。
- Windows 临时文件 `%WINDIR%\Temp`（需管理员）。
- 缩略图缓存（低风险，跳过被资源管理器占用的文件）。
- Windows 错误报告 `%LOCALAPPDATA%\Microsoft\Windows\WER\*`、`%ProgramData%\Microsoft\Windows\WER\*`（后者需管理员）。
- Windows 更新下载缓存 `%WINDIR%\SoftwareDistribution\Download`（需管理员，中风险，默认关闭）。
- Windows 日志 `%WINDIR%\Logs`（需管理员，中风险，默认关闭）。
- 内存转储 `%WINDIR%\Minidump`、`%WINDIR%\MEMORY.DMP`（需管理员，中风险，默认关闭）。
- 清空回收站（特殊动作 `emptyRecycleBin`，确认提示不可恢复）。

浏览器（`browser`）：

- Chrome / Edge：各 Profile 下 `Cache`、`Code Cache`、`GPUCache`、`ShaderCache`、`DawnCache`、`GrShaderCache`。
- Firefox：`cache2`、`startupCache`、`shader-cache`、`thumbnails`。
- 明确不动书签、历史记录、Cookie、密码等数据。

应用（`app`）：

- Discord：`Cache`、`Code Cache`、`GPUCache`。
- VS Code：`Cache`、`CachedData`、`Code Cache`、`GPUCache`、`logs`。
- npm 缓存 `%LOCALAPPDATA%\npm-cache`、Go 构建缓存 `%LOCALAPPDATA%\go-build`、pip 缓存 `%LOCALAPPDATA%\pip\Cache`。
- 微信/QQ 等含聊天媒体数据的目录 V1 不收录，避免误删用户文件；用户确有需要可通过自定义目录添加。
- 用户自定义目录默认启用，风险标记为 `medium` 并在添加时明确提示。

## 6. 安全策略

安全是本项目的核心约束，所有删除路径必须经过 `internal/safety` 校验。

### 路径校验

- 删除前对路径做规范化（`filepath.Clean` + 解析为绝对路径），目标必须位于规则根目录内。
- 拒绝驱动器根目录作为规则根。
- 遍历与删除时检测并跳过符号链接、Windows 重解析点（junction），通过 `golang.org/x/sys/windows` 检查 `FILE_ATTRIBUTE_REPARSE_POINT`，防止越界删除。
- 删除前再次校验每个目标路径，不信任扫描阶段的结果。

### 保护名单

用户自定义规则不得以以下位置作为根目录：

- 任意驱动器根目录（`X:\`）。
- `%WINDIR%`、`%ProgramFiles%`、`%ProgramFiles(x86)%`、`%ProgramData%`。
- 用户主目录本身，以及 Desktop、Documents、Downloads、Pictures、Videos、Music 的顶层目录（允许其子目录）。
- `%APPDATA%`、`%LOCALAPPDATA%` 根目录本身（允许其子目录）。

所有规则（含内置）都禁止删除以下关键路径：`System32`、`WinSxS`、`System32\config`、`System32\drivers` 等。内置规则仅指向明确的缓存子目录。

### 其他约束

- 默认不强制关闭任何进程。检测到浏览器/应用运行时给出提示，被占用文件跳过并记录原因。
- 每次清理前二次确认，显示分类明细与总大小。
- 操作日志记录路径、大小、结果，便于事后审计。
- 排除项在扫描与删除两个阶段都生效。
- 大文件/重复文件的 `DeleteFiles` 仅接受本次扫描会话返回过的文件路径；后端维护会话白名单，不接受前端提交的任意路径。

## 7. 扫描与清理流程

扫描：

1. 前端调用 `ScanJunk(categories)`。
2. 后端加载启用规则，按规则并发遍历；统计大小、文件数。
3. 通过 `scan:progress` 推送进度；支持取消。
4. 返回聚合结果：分类 → 规则 → 明细条目（顶层目录/文件及大小）。扫描错误继续执行并汇总。

清理：

1. 用户勾选分类/规则，前端调用 `CleanJunk`。
2. 后端对每个目标路径做安全复核。
3. 永久删除：`os.RemoveAll` 仅用于规则根目录内容；锁定/无权限项跳过并记录，不重试、不中断。
4. 返回报告：释放空间、成功/跳过数量及原因。
5. 写入清理日志。

结果页展示释放空间和失败/跳过明细。

## 8. 大文件扫描

- 扫描范围：默认系统盘，可在页面选择其他固定磁盘或目录。
- 阈值默认 100MB，可配置。
- 列出最大的 500 个文件，按大小排序，可筛选扩展名。
- 默认排除系统目录与规则中保护目录。
- 支持"打开所在文件夹"；删除通过 `DeleteFiles` 并经过安全校验与二次确认。
- 扫描支持进度与取消。

## 9. 重复文件检测

- 用户选择扫描范围（目录或磁盘），最小文件大小默认 1MB。
- 三段式检测：按大小分组 → 首 64KB 哈希 → 全文 SHA-256。
- 按组展示文件与大小，用户手动勾选要删除的副本；不做"自动每组保留一个"的默认勾选。
- 删除前确认，删除走统一安全校验与日志。
- 默认排除系统目录；全盘扫描较慢，提供进度与取消。

## 10. 权限与提权

- 默认普通权限运行；通过 `x/sys/windows` 检查当前进程 Token 是否为管理员组成员。
- 需要管理员的规则在非管理员状态下不参与扫描，标记为"需管理员"并在界面提示；避免因无权限读取而给出不完整的大小统计。
- 用户点击"以管理员身份重启"时，通过 `ShellExecuteW`（`runas`）重启自身；提权重启后重新扫描。
- 配置持久化在 AppData，提权后不丢失。

## 11. 界面设计

中文界面，左侧导航 + 右侧内容区。

页面：

- **概览**：大环形图显示可清理总量，主"扫描"按钮；分类卡片（系统垃圾/浏览器缓存/应用缓存）显示大小、文件数、风险标记；本次会话最近一次清理结果。
- **分类详情**：规则/目录列表，按大小排序，可展开查看条目；底部操作栏显示已选总量与"清理"按钮。
- **大文件**：范围选择、阈值设置、结果表格、删除/定位操作。
- **重复文件**：范围选择、分组结果、手动勾选、删除确认。
- **设置**：自定义清理目录、排除项、内置规则开关、主题、大文件阈值、重复文件最小大小、日志入口。

交互：

- 扫描中显示进度与取消按钮；结果为空时展示空状态说明。
- 清理前弹出确认对话框，列出分类明细与总大小。
- 浅色/深色主题跟随系统，主色青蓝色；界面清爽、信息密度适中。
- 无托盘常驻、无开机自启。

## 12. 配置与日志

配置路径：`%AppData%\TrashCleanup\config.json`。示例：

```json
{
  "version": 1,
  "theme": "system",
  "disabledRules": ["system.windowsUpdate"],
  "customRules": [
    {
      "id": "user.1",
      "name": "自定义缓存目录",
      "paths": ["D:\\Cache\\Temp"],
      "exclude": [],
      "deleteMode": "contents",
      "risk": "medium",
      "enabled": true
    }
  ],
  "exclusions": ["%USERPROFILE%\\Downloads\\keep"],
  "largeFileThresholdMB": 100,
  "duplicateMinSizeMB": 1,
  "logRetentionDays": 7
}
```

- 配置采用原子写入（临时文件 + 重命名）。
- 配置损坏时备份原文件为 `config.broken-<timestamp>.json` 并重置为默认值，不阻塞启动。
- 日志目录：`%AppData%\TrashCleanup\logs\`，按天分文件，保留 7 天（可配置）；记录清理条目、大小、结果与错误原因。

## 13. 错误处理

- 扫描中单个路径错误不中断整体任务，汇总错误数量与典型原因。
- 清理按条目独立处理，失败不中断后续条目。
- 后端 goroutine 增加 panic 恢复并记录日志，避免整个应用崩溃。
- 前端对每个长任务显示进度、可取消，失败时给出可理解的中文提示。

## 14. 测试策略

- Go 单元测试：
  - 规则加载、环境变量/通配符展开、排除项匹配。
  - 路径安全：junction/符号链接越界、`..` 路径、保护目录、驱动器根。
  - 扫描大小/文件数汇总；取消行为。
  - 清理行为：仅删除目标内容、跳过锁定文件、错误聚合。
  - 重复文件：大小分组、首块/全文哈希、误报与大小写路径。
  - 配置读写、损坏恢复。
- 集成测试：在临时目录构造假缓存树 → 扫描 → 清理 → 断言只删除预期文件。
- Windows 特性测试：打开文件句柄模拟占用，断言跳过并记录。
- UI 以手动走查为主，开发期使用 `wails dev` 验证；关键交互（确认框、取消、提权提示）列入走查清单。
- 采用 TDD：先写失败测试，再实现功能。

## 15. 打包与发布

- `wails build` 产出便携版单 exe，附带图标与版本信息。
- 运行环境检测：WebView2 缺失时提示安装（Win10）。
- V1 不做代码签名，SmartScreen 首次运行可能提示，文档中说明。
- NSIS 安装包列为后续可选事项。

## 16. 里程碑

| 阶段 | 内容 |
|------|------|
| M1 | Wails 脚手架、`safety` 与 `cleaner` 核心、系统规则、概览/详情页、扫描-清理链路 |
| M2 | 浏览器/应用规则、自定义目录与排除项、设置页 |
| M3 | 大文件扫描与重复文件检测页面 |
| M4 | 权限提权、日志与错误处理完善、测试补齐、打包 |

## 17. 风险与缓解

| 风险 | 缓解 |
|------|------|
| 误删用户文件 | 安全策略 + 保护名单 + 删除前复核 + 二次确认 + 日志 + 对抗性测试 |
| 大文件/重复文件全盘扫描慢 | 并发扫描、范围选择、进度与取消、分阶段哈希 |
| 浏览器/应用运行导致文件被占用 | 清理前提示、跳过锁定文件并报告 |
| 未签名 exe 被杀软/SmartScreen 误报 | 文档说明；后续可增加签名 |
| WebView2 缺失导致无法启动 | 启动检测并引导安装 |
| 内置规则随软件更新失效（路径变化） | 规则数据化，便于更新；提供自定义目录兜底 |
