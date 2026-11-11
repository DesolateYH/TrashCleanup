# TrashCleanup 扩展扫描类型实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在现有垃圾清理软件上增加维护模块框架，扩充缓存规则，并实现系统维护、启动项、注册表残留、文件整理四类扫描与清理能力。

**Architecture:** 缓存规则继续走 `internal/cleaner` 的 JSON 规则引擎；新增对象走 `internal/maintenance` 的模块注册表、会话白名单、备份存储和命令运行器，每个对象一个独立模块。`app.go` 只做 Wails 绑定、任务取消和进度节流；前端新增维护页、启动项页、注册表页和文件整理页，并复用现有确认/报告组件。

**Tech Stack:** Go 1.23.5 · Wails v2.8.2 · Vue 3 · TypeScript · Vite · Pinia · Vue Router · lucide-vue-next · WebView2 · `golang.org/x/sys/windows` · `github.com/go-ole/go-ole`（已是间接依赖，提升为直接依赖）

**Spec:** `docs/superpowers/specs/2026-11-10-expanded-scan-types-design.md`

## Global Constraints

- 仅支持 Windows 10 22H2+ / Windows 11，x64；不写跨平台分支。
- Go module 路径为 `trashcleanup`；内部包导入使用 `trashcleanup/internal/...`。
- `golang.org/x/sys` 固定为 `v0.30.0`；不要升级到要求更高 Go 版本的版本。
- UI 全部使用简体中文；不引入重型 UI 组件库。
- 默认普通权限运行，不申请管理员；需要管理员的模块/条目在非管理员下标记为不可用，由用户主动触发 UAC 提权。
- 系统缓存/日志默认永久删除；用户文件（大文件、重复文件、空文件夹、失效快捷方式、旧安装包）默认移入回收站，永久删除必须显式勾选。
- 所有删除/修改目标必须经过 `internal/safety` 或模块专用校验；前端不能提交任意路径、注册表键、任务名或命令。
- 注册表、启动项、计划任务执行前必须成功写备份；备份失败不得执行对应条目。
- 高风险或不可逆操作默认不勾选，执行前二次确认。
- Go 采用 TDD：先写失败测试，再实现，再跑测试；每个任务结束提交一次。
- 每个任务结束运行 `go test ./...`；前端任务额外运行 `npm run build`；最终运行 `wails build`。
- 不使用占位实现、TODO、mock UI 数据；前端调用真实 Wails 绑定。
- 提交信息末尾追加：`Co-Authored-By: Claude Code <noreply@anthropic.com>`。

## Review Focus

这些是规格隐含、但没有单个任务能自然覆盖的失败模式；每个任务必须在自己的测试里钉住对应行为。

1. **普通权限扫描的 HKLM 条目，提权后执行**：会话里的条目仍标记 `RequiresAdmin`，执行时必须重新检查管理员状态；非管理员执行必须拒绝并报告 `requires_admin`。→ Task 7、Task 17、Task 19。
2. **被篡改的备份清单/.lnk/JSON**：恢复时不能信任备份目录内容；目标必须在模块允许范围内，哈希不符或越界必须拒绝。→ Task 5、Task 19。
3. **启动项被禁用后重新扫描**：条目必须仍出现在列表中、状态为 disabled、可以直接启用；不能从列表消失。→ Task 17、Task 23。
4. **回收站不可用或空间不足**：大文件/重复文件/文件整理模块默认移入回收站；移动失败必须保留原文件并报告，不能静默删除。→ Task 6、Task 25。
5. **本地化命令行输出**：`powercfg`/`vssadmin`/PowerShell 输出可能是 UTF-16LE 或 OEM 代码页；DISM 必须用 `/English`，解析失败要降级为可读错误而不是误报。→ Task 4、Task 16。
6. **文件整理根目录下的 junction/符号链接**：空文件夹、旧安装包、失效快捷方式扫描必须跳过重解析点，不能跟随到保护目录。→ Task 20、Task 21、Task 22。
7. **Windows.old/升级残留 cleanmgr 失败**：必须恢复 sageset 注册表原值并报告失败，不能回退到 takeown 强删。→ Task 11、Task 12、Task 13。

---

## 文件结构

```
TrashCleanup/
├─ app.go                                   # 修改：维护 API、DeleteFiles 请求、任务取消
├─ app_test.go                              # 修改：维护 API/回收站测试
├─ maintenance_modules.go                   # 新增：注册所有维护模块
├─ internal/
│  ├─ config/
│  │  ├─ config.go                          # 修改：v2 配置字段
│  │  ├─ logger.go                          # 修改：备份日志
│  │  └─ config_test.go                     # 修改：默认值/迁移测试
│  ├─ maintenance/
│  │  ├─ models.go                          # 新增：Meta/Item/结果/进度
│  │  ├─ registry.go                        # 新增：模块注册表
│  │  ├─ session.go                         # 新增：扫描会话白名单
│  │  ├─ service.go                         # 新增：扫描/预览/执行/恢复编排
│  │  ├─ env.go                             # 新增：依赖注入环境 + Paths
│  │  ├─ backup.go                          # 新增：备份存储/校验
│  │  ├─ runner.go                          # 新增：无 shell 命令运行器
│  │  ├─ output.go                          # 新增：Windows 输出解码
│  │  ├─ testhelpers_test.go                # 新增：fakeRunner
│  │  ├─ registry_access.go                 # 新增：注册表访问接口与 Windows 实现
│  │  ├─ cleanmgr.go                        # 新增：VolumeCaches sageset 清理助手
│  │  ├─ registrytest/fake.go               # 新增：测试用内存注册表
│  │  ├─ models_test.go
│  │  ├─ registry_test.go
│  │  ├─ session_test.go
│  │  ├─ service_test.go
│  │  ├─ backup_test.go
│  │  ├─ runner_test.go
│  │  ├─ output_test.go
│  │  ├─ registry_access_test.go
│  │  ├─ cleanmgr_test.go
│  │  └─ modules/
│  │     ├─ deliveryoptimization/{module.go,module_test.go}
│  │     ├─ storecache/{module.go,module_test.go}
│  │     ├─ fontcache/{module.go,module_test.go}
│  │     ├─ windowsold/{module.go,module_test.go}
│  │     ├─ upgradeleftovers/{module.go,module_test.go}
│  │     ├─ hibernation/{module.go,module_test.go}
│  │     ├─ restorepoints/{module.go,module_test.go}
│  │     ├─ componentstore/{module.go,module_test.go}
│  │     ├─ startup/{module.go,scan.go,execute.go,restore.go,module_test.go}
│  │     ├─ registryresidue/{module.go,scan.go,execute.go,restore.go,module_test.go}
│  │     ├─ emptyfolders/{module.go,module_test.go}
│  │     ├─ brokenshortcuts/{module.go,module_test.go}
│  │     └─ oldinstallers/{module.go,module_test.go}
│  ├─ winutil/
│  │  ├─ recycle.go                         # 新增：移入回收站
│  │  ├─ recycle_test.go
│  │  ├─ shortcut_windows.go                # 新增：解析 .lnk
│  │  ├─ shortcut_test.go
│  │  ├─ restorepoint_windows.go            # 新增：SRRemoveRestorePoint
│  │  ├─ restorepoint_test.go
│  │  ├─ msi_windows.go                     # 新增：MsiQueryProductStateW
│  │  ├─ msi_test.go
│  │  └─ cmdjob_windows.go                  # 新增：Job Object 进程树终止
│  └─ cleaner/builtin_rules_test.go         # 修改：规则扩充断言
├─ assets/rules/{system,browser,app}.json   # 修改：新增规则
├─ frontend/src/
│  ├─ router.ts                             # 修改：新增页面路由
│  ├─ stores/maintenance.ts                 # 新增：维护状态
│  ├─ components/AppSidebar.vue             # 修改：导航分组
│  ├─ components/MaintenanceModuleCard.vue  # 新增
│  ├─ components/BackupsPanel.vue           # 新增
│  ├─ views/SystemMaintenanceView.vue       # 新增
│  ├─ views/StartupView.vue                 # 新增
│  ├─ views/RegistryView.vue                # 新增
│  ├─ views/FileOrganizerView.vue           # 新增
│  ├─ views/LargeFilesView.vue              # 修改：回收站/永久删除
│  ├─ views/DuplicatesView.vue              # 修改：回收站/永久删除
│  └─ views/SettingsView.vue                # 修改：备份与维护设置
└─ frontend/wailsjs/                        # wails build 自动重新生成
```

---

### Task 1: 配置 v2 字段与默认值

**Files:**
- Modify: `internal/config/config.go`
- Test: `internal/config/config_test.go`

**Interfaces:**
- Produces: `Config` 新增 `MaintenanceDisabled []string`、`BackupRetentionDays int`、`OldInstallerDays int`、`ModuleRoots map[string][]string`、`FileDeleteMode string`、`IncludeMicrosoftTasks bool`、`RegistryRestorePointPrompt bool`；常量 `FileDeleteRecycle = "recycle"`、`FileDeletePermanent = "permanent"`。
- Produces: `Normalize` 在 `Version < 2` 时把 `RegistryRestorePointPrompt` 设为 true，之后保留显式值；`Version` 统一写为 2。

- [ ] **Step 1: 写失败测试**

```go
func TestNormalizeMaintenanceDefaults(t *testing.T) {
    cfg := Normalize(Config{})
    if cfg.Version != 2 || cfg.BackupRetentionDays != 30 || cfg.OldInstallerDays != 90 {
        t.Fatalf("unexpected defaults: %+v", cfg)
    }
    if cfg.FileDeleteMode != FileDeleteRecycle || !cfg.RegistryRestorePointPrompt {
        t.Fatalf("unexpected maintenance defaults: %+v", cfg)
    }
    if cfg.ModuleRoots == nil {
        t.Fatal("module roots must be initialized")
    }
}

func TestNormalizePreservesExplicitMaintenanceChoices(t *testing.T) {
    cfg := Normalize(Config{Version: 2, RegistryRestorePointPrompt: false, FileDeleteMode: FileDeletePermanent})
    if cfg.RegistryRestorePointPrompt {
        t.Fatal("explicit false must be preserved")
    }
    if cfg.FileDeleteMode != FileDeletePermanent {
        t.Fatal("explicit delete mode must be preserved")
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/config -run 'TestNormalizeMaintenance|TestNormalizePreserves' -v`
Expected: FAIL，字段/常量未定义。

- [ ] **Step 3: 实现字段、常量和 Normalize 默认值**

在 `internal/config/config.go` 增加字段与常量。`Normalize` 中：`if cfg.Version < 2 { cfg.RegistryRestorePointPrompt = true }`，随后 `cfg.Version = 2`；`BackupRetentionDays <= 0` 设 30；`OldInstallerDays <= 0` 设 90；`FileDeleteMode` 为空设 `recycle`；`ModuleRoots == nil` 设空 map；`MaintenanceDisabled == nil` 设空切片。同步更新 `Default()`：`Version: 2`、`BackupRetentionDays: 30`、`OldInstallerDays: 90`、`FileDeleteMode: FileDeleteRecycle`、`ModuleRoots: map[string][]string{}`、`RegistryRestorePointPrompt: true`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/config -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/config/config.go internal/config/config_test.go
git commit -m "feat(config): add maintenance settings and v2 defaults" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 2: 维护模型、共享契约、模块注册表与稳定 ID

**Files:**
- Create: `internal/maintenance/models.go`, `internal/maintenance/env.go`, `internal/maintenance/registry.go`
- Test: `internal/maintenance/registry_test.go`, `internal/maintenance/models_test.go`, `internal/maintenance/env_test.go`

**Interfaces:**
- Produces: `Group`、`ActionSpec`、`OptionSpec`、`Meta`、`Item`、`ModuleResult`、`ScanResult`、`MaintenanceScanRequest`、`ScanOptions`、`ExecuteRequest`、`Report`、`Progress`、`Module` 接口（含 `Meta() Meta`、`Scan(ctx, *Env, ScanOptions, func(Progress)) (ModuleResult, error)`、`Execute(ctx, *Env, ExecuteRequest, func(Progress)) (Report, error)`、`Preview(ctx, *Env, ExecuteRequest) (string, error)`）。
- Produces: `Command{Exe string; Args []string; Timeout time.Duration}`、`CommandOutput{Stdout, Stderr string; ExitCode int}`、`CommandRunner` 接口、`Backup{ID, ModuleID, Description string; CreatedAt time.Time; Items int; Dir string}`、`Manifest`、`ManifestItem`、`BackupStore` 接口、`RegistryAccess` 接口、`RegValue`、`VolumeCacheStore` 接口、`Paths`。
- Produces: `RegistryAccess` 接口方法：`CreateKey(hive Hive, view uint32, path string) error`、`GetString(hive Hive, view uint32, path, name string) (string, error)`、`SetString(hive Hive, view uint32, path, name, value string) error`、`GetBinary(hive Hive, view uint32, path, name string) ([]byte, error)`、`SetBinary(hive Hive, view uint32, path, name string, value []byte) error`、`DeleteValue(hive Hive, view uint32, path, name string) error`、`DeleteKey(hive Hive, view uint32, path string) error`、`SubKeys(hive Hive, view uint32, path string) ([]string, error)`、`Values(hive Hive, view uint32, path string) ([]RegValue, error)`；`Hive` 常量 `HiveCurrentUser`、`HiveLocalMachine`；`RegValue{Name string; Type uint32; String string; MultiString []string; DWORD uint32; QWORD uint64; Binary []byte}`。
- Produces: `BackupRestorer` 接口 `Restore(ctx context.Context, env *Env, backup Backup, manifest Manifest) (Report, error)`。
- Produces: `Env{Policy *safety.Policy; Logger *config.Logger; Runner CommandRunner; Backups BackupStore; Registry RegistryAccess; VolumeCaches VolumeCacheStore; Paths Paths; Now func() time.Time; IsAdmin bool}`、`NewEnv(policy *safety.Policy, logger *config.Logger, runner CommandRunner, backups BackupStore, paths Paths, isAdmin bool) *Env`、`DefaultPaths() Paths`；`Paths{UserProfile, AppData, LocalAppData, ProgramData, WindowsDir, SystemDrive string}`。
- Produces: `StableID(parts ...string) string`（SHA-256 前 16 字节 hex）。
- Produces: `NewRegistry(modules ...Module) (*Registry, error)`、`(*Registry).List() []Meta`、`(*Registry).Get(id string) (Module, bool)`。

- [ ] **Step 1: 写失败测试**

```go
type stubModule struct{ meta Meta }

func (s stubModule) Meta() Meta { return s.meta }
func (s stubModule) Scan(context.Context, *Env, ScanOptions, func(Progress)) (ModuleResult, error) {
    return ModuleResult{}, nil
}
func (s stubModule) Execute(context.Context, *Env, ExecuteRequest, func(Progress)) (Report, error) {
    return Report{}, nil
}
func (s stubModule) Preview(context.Context, *Env, ExecuteRequest) (string, error) { return "", nil }

func TestRegistryRejectsDuplicateIDs(t *testing.T) {
    meta := Meta{ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low",
        Actions: []ActionSpec{{Name: "clean", Label: "清理"}}}
    if _, err := NewRegistry(stubModule{meta}, stubModule{meta}); err == nil {
        t.Fatal("duplicate module ID must fail")
    }
}

func TestStableIDIsStableAndDistinct(t *testing.T) {
    if StableID("a", "b") != StableID("a", "b") {
        t.Fatal("stable ID must be deterministic")
    }
    if StableID("a", "b") == StableID("a", "c") {
        t.Fatal("different parts must produce different IDs")
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance -run 'TestRegistry|TestStableID' -v`
Expected: FAIL，类型未定义。

- [ ] **Step 3: 实现模型、契约与注册表**

按 `docs/superpowers/specs/2026-11-10-expanded-scan-types-design.md` §4.1–4.4 定义结构。`models.go` 同时定义 `Command`/`CommandOutput`/`CommandRunner`、`Backup`/`Manifest`/`ManifestItem`/`BackupStore`、`RegistryAccess`/`RegValue`、`VolumeCacheStore`，供后续任务实现；`env.go` 定义 `Paths`、`DefaultPaths`（从 `os.UserHomeDir`/环境变量填充）、`Env`、`NewEnv`。注册表校验：ID 非空且以 `<group>.` 开头、Group 属于四个已知值、Risk 为 low/medium/high、Actions 非空且每项 Label 非空、Options Type 为 bool/string/int。`List` 按注册顺序返回。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/models.go internal/maintenance/env.go internal/maintenance/registry.go internal/maintenance/models_test.go internal/maintenance/env_test.go internal/maintenance/registry_test.go
git commit -m "feat(maintenance): add module models, contracts and registry" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 3: 扫描会话白名单

**Files:**
- Create: `internal/maintenance/session.go`
- Test: `internal/maintenance/session_test.go`

**Interfaces:**
- Produces: `NewSession(ttl time.Duration, now func() time.Time) *Session`、`Put(moduleID string, items []Item)`、`Get(moduleID, itemID string) (Item, bool)`、`Allows(moduleID, itemID string, now time.Time) bool`、`Clear(moduleID string)`。

- [ ] **Step 1: 写失败测试**

```go
func TestSessionAllowsOnlyScannedItem(t *testing.T) {
    now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
    s := NewSession(time.Hour, func() time.Time { return now })
    s.Put("m", []Item{{ID: "a"}, {ID: "b"}})
    if !s.Allows("m", "a", now) {
        t.Fatal("scanned item must be allowed")
    }
    if s.Allows("m", "c", now) {
        t.Fatal("unknown item must be rejected")
    }
    if s.Allows("other", "a", now) {
        t.Fatal("module isolation must be enforced")
    }
    if s.Allows("m", "a", now.Add(2*time.Hour)) {
        t.Fatal("expired item must be rejected")
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance -run TestSession -v`
Expected: FAIL，`NewSession` 未定义。

- [ ] **Step 3: 实现 Session**

使用 `map[string]map[string]Item` + 过期时间；`Put` 替换该模块旧结果；`Allows` 同时检查存在和 TTL；加 `sync.Mutex`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance -run TestSession -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/session.go internal/maintenance/session_test.go
git commit -m "feat(maintenance): add scan session allowlist" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 4: 命令运行器、输出解码与进程树终止

**Files:**
- Create: `internal/maintenance/runner.go`, `internal/maintenance/output.go`, `internal/maintenance/testhelpers_test.go`, `internal/winutil/cmdjob_windows.go`
- Test: `internal/maintenance/runner_test.go`, `internal/maintenance/output_test.go`

**Interfaces:**
- Consumes: `Command`、`CommandOutput`、`CommandRunner`（Task 2 已定义）。
- Produces: `NewExecRunner() *ExecRunner`，实现 `CommandRunner`。
- Produces: `DecodeOutput(data []byte) string`。
- Produces: `fakeRunner` 测试助手：记录最后一次 `Command`，可配置 `CommandOutput`/`error`，并在每次运行前调用可选 `onRun func()`。
- Produces: `winutil.RunInJob(ctx context.Context, cmd *exec.Cmd) error`（内部使用；无 shell、CREATE_NO_WINDOW、超时终止整棵进程树）。

- [ ] **Step 1: 写失败测试**

```go
func TestDecodeOutputUTF16LE(t *testing.T) {
    data := []byte{0xFF, 0xFE, 'O', 0, 'K', 0, '\r', 0, '\n', 0}
    if got := DecodeOutput(data); got != "OK\r\n" {
        t.Fatalf("got %q", got)
    }
}

func TestDecodeOutputUTF8(t *testing.T) {
    if got := DecodeOutput([]byte("中文")); got != "中文" {
        t.Fatalf("got %q", got)
    }
}

func TestDecodeOutputOEM(t *testing.T) {
    if windows.GetOEMCP() != 936 {
        t.Skip("OEM code page is not 936")
    }
    data := []byte{0xD6, 0xD0, 0xCE, 0xC4} // “中文” in GBK
    if got := DecodeOutput(data); got != "中文" {
        t.Fatalf("got %q", got)
    }
}

func TestRunnerTimeout(t *testing.T) {
    runner := NewExecRunner()
    _, err := runner.Run(context.Background(), Command{
        Exe: "ping.exe", Args: []string{"-n", "10", "127.0.0.1"}, Timeout: 100 * time.Millisecond,
    })
    if err == nil {
        t.Fatal("timeout must return an error")
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance -run 'TestDecode|TestRunnerTimeout' -v`
Expected: FAIL，函数未定义。

- [ ] **Step 3: 实现解码与运行器**

`DecodeOutput`：检测 UTF-16LE BOM 或奇数位 NUL 模式 → `unicode/utf16` 解码；否则先尝试 UTF-8（`utf8.Valid`），失败则用 `windows.MultiByteToWideChar(windows.CP_OEMCP, ...)` 解码。`ExecRunner.Run`：`exec.CommandContext`，`SysProcAttr{HideWindow:true, CreationFlags: windows.CREATE_NO_WINDOW}`，Job Object 绑定，超时/取消时终止 Job；返回 `CommandOutput` 和退出码错误。`Preview`/模块不得直接调用 `os/exec`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance -run 'TestDecode|TestRunnerTimeout' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/runner.go internal/maintenance/output.go internal/maintenance/testhelpers_test.go internal/winutil/cmdjob_windows.go internal/maintenance/runner_test.go internal/maintenance/output_test.go
git commit -m "feat(maintenance): add command runner and output decoding" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 5: 备份存储与完整性校验

**Files:**
- Create: `internal/maintenance/backup.go`
- Modify: `internal/config/logger.go`, `internal/config/logger_test.go`
- Test: `internal/maintenance/backup_test.go`

**Interfaces:**
- Consumes: `Backup`、`Manifest`、`ManifestItem`、`BackupStore`（Task 2 已定义）。
- Produces: `NewFileBackupStore(root string) (*FileBackupStore, error)`、`HashBytes(data []byte) string`；`*FileBackupStore` 实现 `BackupStore`。
- Produces: `(*config.Logger).LogBackup(moduleID, backupID, action, detail string)`，写入 `backup-YYYY-MM-DD.log`。

- [ ] **Step 1: 写失败测试**

```go
func TestBackupStoreVerifiesTamperedFile(t *testing.T) {
    store, err := NewFileBackupStore(t.TempDir())
    if err != nil { t.Fatal(err) }
    data := []byte("{}")
    b, err := store.Create("registry.residue", "test", map[string][]byte{"item-0001.json": data},
        []ManifestItem{{Kind: "registryValue", File: "item-0001.json", SHA256: HashBytes(data)}})
    if err != nil { t.Fatal(err) }
    if err := os.WriteFile(filepath.Join(b.Dir, "item-0001.json"), []byte("tampered"), 0o644); err != nil {
        t.Fatal(err)
    }
    if _, _, err := store.Load(b.ID); err == nil {
        t.Fatal("tampered backup must fail to load")
    }
}

func TestBackupStoreRejectsPathTraversal(t *testing.T) {
    store, err := NewFileBackupStore(t.TempDir())
    if err != nil { t.Fatal(err) }
    if _, err := store.Create("m", "d", map[string][]byte{"../evil": []byte("x")}, nil); err == nil {
        t.Fatal("path traversal file name must be rejected")
    }
}

func TestLoggerWritesBackupLine(t *testing.T) {
    dir := t.TempDir()
    logger, err := NewLogger(dir, 7)
    if err != nil { t.Fatal(err) }
    logger.LogBackup("registry.residue", "b1", "created", "3 items")
    data, err := os.ReadFile(filepath.Join(dir, "logs", "backup-"+time.Now().Format("2006-01-02")+".log"))
    if err != nil { t.Fatal(err) }
    if !strings.Contains(string(data), "registry.residue") {
        t.Fatalf("backup log missing module: %q", string(data))
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance ./internal/config -run 'TestBackup|TestLoggerWritesBackup' -v`
Expected: FAIL，类型未定义。

- [ ] **Step 3: 实现备份存储与备份日志**

ID 使用 `20060102-150405` + 进程内序号；目录 `<root>/<id>/`；`Create` 先写临时目录，再 `manifest.json`（含每个文件的 SHA256），最后原子重命名；任何文件名含路径分隔符或 `..` 拒绝。`Load` 重算每个文件 SHA256，不匹配即报错。`Prune` 按 `CreatedAt` 删除过期目录。`LoadFile` 只允许备份目录内的文件名。`Logger.LogBackup` 追加到 `backup-YYYY-MM-DD.log`，格式与现有 `LogClean` 一致（时间、模块、备份 ID、动作、详情）。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance ./internal/config -run 'TestBackup|TestLoggerWritesBackup' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/backup.go internal/maintenance/backup_test.go internal/config/logger.go internal/config/logger_test.go
git commit -m "feat(maintenance): add verified backup store and backup log" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 6: 回收站助手与 `DeleteFiles` 请求

**Files:**
- Create: `internal/winutil/recycle.go`, `internal/winutil/recycle_test.go`
- Modify: `app.go`, `app_test.go`, `internal/maintenance/env.go`

**Interfaces:**
- Produces: `winutil.RecycleResult{Recycled int; Skipped []string; Errors []string}`、`RecyclePaths(paths []string) (RecycleResult, error)`。
- Produces: `Env.Recycle func([]string) (int, error)`；`NewEnv` 默认包装 `winutil.RecyclePaths`（只返回成功数量，错误由调用方报告）。
- Produces: `FileDeleteRequest{Paths []string; Permanent bool}`；`App.DeleteFiles(req FileDeleteRequest) (cleaner.CleanReport, error)`。
- Produces: `App.recycleFn func([]string) (winutil.RecycleResult, error)` 测试注入点，`NewApp` 默认 `winutil.RecyclePaths`。

- [ ] **Step 1: 写失败测试**

```go
func TestDeleteFilesDefaultsToRecycle(t *testing.T) {
    app := newDeleteTestApp(t)
    path := filepath.Join(t.TempDir(), "scanned.tmp")
    writeTestFile(t, path)
    app.addSessionPaths([]string{path})
    called := false
    app.recycleFn = func(paths []string) (winutil.RecycleResult, error) {
        called = true
        return winutil.RecycleResult{Recycled: len(paths)}, nil
    }
    report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}})
    if err != nil { t.Fatal(err) }
    if !called || report.DeletedFiles != 1 {
        t.Fatalf("default delete must recycle: %+v", report)
    }
    if _, err := os.Stat(path); err != nil {
        t.Fatal("fake recycle must not remove the file")
    }
}

func TestRecyclePathsRejectsEmptyPath(t *testing.T) {
    if _, err := winutil.RecyclePaths([]string{""}); err == nil {
        t.Fatal("empty path must be rejected")
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./... -run 'TestDeleteFilesDefaultsToRecycle|TestRecyclePathsRejects' -v`
Expected: FAIL，`FileDeleteRequest`/`RecyclePaths` 未定义。

- [ ] **Step 3: 实现回收站与 App 变更**

`RecyclePaths` 使用 `SHFileOperationW`（`FOF_ALLOWUNDO|FOF_NOCONFIRMATION|FOF_SILENT|FOF_NOERRORUI`），路径列表双 NUL 结尾；空路径/驱动器根拒绝。若回收站被禁用或 `SHFileOperationW` 返回失败，返回错误且不执行永久删除兜底。`App.DeleteFiles`：先做现有的规范化、排除项、会话白名单、`ValidateStandaloneFile`；`Permanent=true` 走 `os.Remove`；否则逐路径调用 `a.recycleFn`，成功计入 `DeletedFiles`/`FreedBytes`，失败写入 `Skipped`/`Errors`。保留日志。更新现有 `app_test.go` 中期望永久删除的测试，显式传 `Permanent:true`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./... -run 'TestDeleteFiles|TestRecyclePaths' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/winutil/recycle.go internal/winutil/recycle_test.go internal/maintenance/env.go app.go app_test.go
git commit -m "feat: recycle user files by default" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 7: 维护 Service 与 App API

**Files:**
- Create: `internal/maintenance/service.go`, `internal/maintenance/service_test.go`, `maintenance_modules.go`
- Modify: `app.go`, `app_test.go`, `internal/maintenance/env.go`（补充可选依赖字段）

**Interfaces:**
- Consumes: `Env` / `NewEnv` / `DefaultPaths`（Task 2 已定义）；`CommandRunner`、`BackupStore`、`RegistryAccess`、`VolumeCacheStore` 接口（Task 2 已定义）。`Env` 在本任务补充 `ResolveShortcut func(string) (string, error)`、`MsiProductState func(string) (bool, error)`、`RemoveRestorePoint func(uint32) error` 的零值字段，后续任务按需赋值。
- Produces: `Service`：`NewService(env *Env, modules ...Module) (*Service, error)`、`Modules() []Meta`、`Scan(ctx, MaintenanceScanRequest, func(Progress)) (ScanResult, error)`、`Preview(ctx, ExecuteRequest) (string, error)`、`Execute(ctx, ExecuteRequest, func(Progress)) (Report, error)`、`Backups() ([]Backup, error)`、`RestoreBackup(ctx, id string) (Report, error)`。
- Produces: `App.GetMaintenanceModules() ([]maintenance.Meta, error)`、`ScanMaintenance(req maintenance.MaintenanceScanRequest) (maintenance.ScanResult, error)`、`CancelMaintenance() error`、`PreviewMaintenance(req maintenance.ExecuteRequest) (string, error)`、`ExecuteMaintenance(req maintenance.ExecuteRequest) (maintenance.Report, error)`、`ListBackups() ([]maintenance.Backup, error)`、`RestoreBackup(id string) (maintenance.Report, error)`。
- Produces: `registerMaintenanceModules(env *maintenance.Env) []maintenance.Module`（本任务返回空切片，后续任务逐个追加）。

- [ ] **Step 1: 写失败测试**

```go
func TestServiceRejectsUnscannedExecution(t *testing.T) {
    env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
    svc, err := NewService(env, stubModule{meta: Meta{
        ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low",
        Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
    }})
    if err != nil { t.Fatal(err) }
    report, err := svc.Execute(context.Background(), ExecuteRequest{ModuleID: "system.a", ItemIDs: []string{"missing"}, Action: "clean"}, nil)
    if err != nil { t.Fatal(err) }
    if report.Affected != 0 || len(report.Errors) == 0 {
        t.Fatalf("unscanned ID must be skipped: %+v", report)
    }
}

func TestServiceRejectsAdminItemForNonAdmin(t *testing.T) {
    env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
    svc, _ := NewService(env, stubModule{meta: Meta{
        ID: "system.a", Group: GroupSystem, Name: "A", Risk: "high",
        Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
    }})
    svc.session.Put("system.a", []Item{{ID: "i", RequiresAdmin: true}})
    report, _ := svc.Execute(context.Background(), ExecuteRequest{ModuleID: "system.a", ItemIDs: []string{"i"}, Action: "clean"}, nil)
    if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != "requires_admin" {
        t.Fatalf("admin item must be skipped: %+v", report)
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance -run TestService -v`
Expected: FAIL，`Service` 未定义。

- [ ] **Step 3: 实现 Service、Env 与 App API**

Service.Scan：空 `Modules` 选 `DefaultScan`；按注册顺序串行扫描；`ScanOptions` 填 `IsAdmin`、`Exclusions`、`Roots`、`OlderThanDays`（从 `req.Options["olderThanDays"]` 解析，默认 90）、`IncludeMicrosoftTasks`（`req.Options["includeMicrosoftTasks"]=="true"`）；填充每个模块结果的 `Meta`、`TaskID`；写入 session；进度回调补 `ModuleID`/`Phase:"scan"`。Service.Execute：校验模块/动作/选项；逐项查 session；`RequiresAdmin && !env.IsAdmin` 记 `requires_admin`；调用模块 Execute；进度补 `Phase:"execute"`。Service.Preview：同样校验后调用模块 Preview。RestoreBackup：`Backups.Load` 得到 `Backup, Manifest` → 找到模块 → 断言 `BackupRestorer` → 调用 `Restore(ctx, env, backup, manifest)`。App 负责 context 取消、任务 ID、事件节流和 `winutil.IsAdmin()`；`startup` 中用 `config.Dir()` 下的 `backups` 目录创建 `FileBackupStore`，构造 `Env` 和 `Service`，并调用 `registerMaintenanceModules`。`maintenance_modules.go` 提供空注册函数。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./... -v`
Expected: PASS（现有测试如因 `DeleteFiles` 签名变化失败，按 Task 6 的方式更新）。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/service.go internal/maintenance/env.go internal/maintenance/service_test.go maintenance_modules.go app.go app_test.go
git commit -m "feat(maintenance): add service and app bindings" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 8: 前端维护 Store 与系统维护页

**Files:**
- Create: `frontend/src/stores/maintenance.ts`, `frontend/src/components/MaintenanceModuleCard.vue`, `frontend/src/views/SystemMaintenanceView.vue`
- Modify: `frontend/src/router.ts`, `frontend/src/components/AppSidebar.vue`

**Interfaces:**
- Consumes: Wails bindings `GetMaintenanceModules`、`ScanMaintenance`、`CancelMaintenance`、`PreviewMaintenance`、`ExecuteMaintenance`、`ListBackups`、`RestoreBackup`，以及 `maintenance:progress`/`maintenance:done` 事件。
- Produces: Pinia store `useMaintenanceStore()`，state `modules`、`results`、`scanning`、`progress`、`lastReport`、`error`；actions `init()`、`scan(modules, roots, options)`、`cancel()`、`preview(req)`、`execute(req)`、`refreshBackups()`。

- [ ] **Step 1: 写失败测试（构建期验证）**

在 `SystemMaintenanceView.vue` 先引用 `useMaintenanceStore` 并渲染模块卡片；此时 store 不存在。

- [ ] **Step 2: 生成绑定并运行构建确认失败**

Run: `wails build`
Expected: Go 编译通过并生成 `frontend/wailsjs` 新绑定；前端可能因缺少新页面而失败，这是预期。若绑定未生成，先修复 Go 编译错误。
Run: `cd frontend; npm run build`
Expected: FAIL，找不到 `../stores/maintenance`。

- [ ] **Step 3: 实现 store、卡片与页面**

Store 调用真实绑定；`init()` 加载模块并监听事件；`scan` 默认 `modules=[]` 表示快速扫描，全部扫描传所有模块 ID；`execute` 先调用 `PreviewMaintenance`，再把预览文本交给确认框。页面顶部“快速扫描/全部扫描/取消”；模块卡片显示风险、管理员、大小/条目；每个模块独立勾选和执行；确认框显示后端预览、风险说明、不可恢复提示。侧边栏增加“系统维护”，路由 `/maintenance`。`maintenance.Progress` 只作为事件 payload，Wails 可能不生成到 `models.ts`；在 store 中手写同形接口（参考现有 `ScanProgress`）。

- [ ] **Step 4: 运行构建确认通过**

Run: `cd frontend; npm run build`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/src/stores/maintenance.ts frontend/src/components/MaintenanceModuleCard.vue frontend/src/views/SystemMaintenanceView.vue frontend/src/router.ts frontend/src/components/AppSidebar.vue
git commit -m "feat(ui): add maintenance store and system maintenance page" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 9: 缓存规则扩充

**Files:**
- Modify: `assets/rules/browser.json`, `assets/rules/app.json`, `assets/rules/system.json`
- Test: `internal/cleaner/builtin_rules_test.go`

**Interfaces:**
- Consumes: 现有 `Rule` / `LoadBuiltinRules` / `ApplyConfig`。
- Produces: 规格 §5.1 表中的全部规则 ID；中高风险默认关闭；需要管理员的规则 `requiresAdmin: true`。

- [ ] **Step 1: 写失败测试**

```go
func TestExpandedBuiltinRulesExist(t *testing.T) {
    rules, err := LoadBuiltinRules(assets.Rules)
    if err != nil { t.Fatal(err) }
    byID := map[string]Rule{}
    for _, rule := range rules { byID[rule.ID] = rule }
    expected := []string{
        "browser.brave", "browser.opera", "browser.vivaldi", "browser.chromium",
        "browser.librewolf", "browser.waterfox", "app.slack", "app.jetbrains",
        "app.npm", "app.yarn", "app.cargo", "app.conda", "app.nuget",
        "app.gradle", "app.maven", "app.go-mod", "app.pnpm", "app.steam",
        "system.shader.directx", "system.shader.nvidia", "system.crashdumps.user",
        "system.prefetch", "system.livekernel", "system.logs.cbs",
    }
    for _, id := range expected {
        if _, ok := byID[id]; !ok { t.Fatalf("missing rule %s", id) }
    }
}

func TestExpandedHighRiskRulesAreDefaultOff(t *testing.T) {
    rules, err := LoadBuiltinRules(assets.Rules)
    if err != nil { t.Fatal(err) }
    for _, rule := range rules {
        if rule.Risk != RiskLow && rule.EnabledByDefault {
            if rule.ID == "system.prefetch" || rule.ID == "app.nuget" || rule.ID == "app.gradle" ||
                rule.ID == "app.maven" || rule.ID == "app.go-mod" || rule.ID == "app.pnpm" ||
                rule.ID == "app.steam" {
                t.Fatalf("high/medium rule %s must be default-off", rule.ID)
            }
        }
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/cleaner -run TestExpanded -v`
Expected: FAIL，规则缺失。

- [ ] **Step 3: 添加 JSON 规则**

按规格 §5.1 表把规则写入对应文件；路径、风险、`requiresAdmin`、`enabledByDefault`、`deleteMode` 必须与表一致。只使用明确的缓存/日志子目录；不要加 `Cookies`、`History`、`Local Storage`、`IndexedDB`、`Session Storage`、`Login Data`、`Bookmarks`。`app.npm`、`app.go-build`、`app.pip` 已存在，不要重复。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/cleaner -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add assets/rules/*.json internal/cleaner/builtin_rules_test.go
git commit -m "feat(rules): expand browser, app and system cache coverage" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 10: 轻量系统模块（传递优化 / Store / 字体缓存）

**Files:**
- Create: `internal/maintenance/modules/deliveryoptimization/module.go`, `module_test.go`
- Create: `internal/maintenance/modules/storecache/module.go`, `module_test.go`
- Create: `internal/maintenance/modules/fontcache/module.go`, `module_test.go`
- Modify: `maintenance_modules.go`

**Interfaces:**
- Produces: 三个包各 `func New() maintenance.Module`；模块 ID `system.deliveryoptimization`、`system.storecache`、`system.fontcache`；动作 `clean`。
- Consumes: `Env.Runner`、`Env.Paths`、`Env.IsAdmin`、`Env.Logger`。

- [ ] **Step 1: 写失败测试**

```go
func TestDeliveryOptimizationUsesOfficialCmdlet(t *testing.T) {
    runner := &fakeRunner{}
    env := testEnv(t, runner)
    mod := deliveryoptimization.New()
    result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
    if err != nil { t.Fatal(err) }
    if len(result.Items) != 1 { t.Fatalf("expected one item, got %+v", result) }
    report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
        ModuleID: "system.deliveryoptimization", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
    }, nil)
    if err != nil { t.Fatal(err) }
    if runner.last.Exe != "powershell.exe" || !strings.Contains(strings.Join(runner.last.Args, " "), "Delete-DeliveryOptimizationCache") {
        t.Fatalf("unexpected command: %+v", runner.last)
    }
    if report.Affected != 1 { t.Fatalf("unexpected report: %+v", report) }
}
```

（`fakeRunner`/`testEnv`/`newFakeVolumeStore` 放在 `internal/maintenance/modules/testutil_test.go`，供所有模块测试共用：`fakeRunner` 记录最后一次 `maintenance.Command` 并返回可配置的 `Output`/`Err`；`testEnv` 使用 `t.TempDir()` 构造 `Paths`，`IsAdmin=true`，`Backups` 用 `NewFileBackupStore`，`VolumeCaches` 用 `newFakeVolumeStore()`，`Recycle` 默认返回 `(len(paths), nil)` 并记录调用；`newFakeVolumeStore` 实现 `maintenance.VolumeCacheStore` 的内存版本。）

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/... -run TestDelivery -v`
Expected: FAIL，包/函数未定义。

- [ ] **Step 3: 实现三个模块**

- `deliveryoptimization`：扫描 `%ProgramData%\Microsoft\Windows\DeliveryOptimization\Cache` 大小；执行 `powershell.exe -NoProfile -NonInteractive -Command "Delete-DeliveryOptimizationCache -Force"`；`RequiresAdmin=true`、`DefaultScan=true`、risk low。
- `storecache`：扫描 `%LOCALAPPDATA%\Packages\Microsoft.WindowsStore_8wekyb3d8bbwe` 是否存在；执行 `wsreset.exe`；risk low、无需管理员、`DefaultScan=true`。
- `fontcache`：扫描 `%WINDIR%\ServiceProfiles\LocalService\AppData\Local\FontCache` 大小；执行顺序 `sc.exe stop FontCache` → 删除该目录内容（仅该固定路径）→ `sc.exe start FontCache`；停止失败则中止；risk medium、`RequiresAdmin=true`、`DefaultScan=true`。
- 三者都实现 `Preview`，返回将执行的命令/动作文本；`Execute` 只接受会话中存在的 item ID（Service 会校验，模块内再校验一次路径/固定目标）。
- 在 `maintenance_modules.go` 追加 `deliveryoptimization.New()` 等。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/... -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/deliveryoptimization internal/maintenance/modules/storecache internal/maintenance/modules/fontcache internal/maintenance/modules/testutil_test.go maintenance_modules.go
git commit -m "feat(maintenance): add delivery optimization, store and font cache modules" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 11: cleanmgr VolumeCaches 助手

**Files:**
- Create: `internal/maintenance/cleanmgr.go`
- Modify: `internal/maintenance/env.go`（`NewEnv` 默认设置 `VolumeCaches: NewWindowsVolumeCacheStore()`）
- Test: `internal/maintenance/cleanmgr_test.go`

**Interfaces:**
- Consumes: `VolumeCacheStore` 接口（Task 2 已定义：`Keys() ([]string, error)`、`Get(key string) (uint32, bool, error)`、`Set(key string, value uint32) error`、`Delete(key string) error`）。
- Produces: `CleanmgrHandler` 常量：`HandlerPreviousInstallations`、`HandlerTemporarySetupFiles`、`HandlerSetupLogFiles`、`HandlerWindowsUpgradeLogFiles`。
- Produces: `RunVolumeCleanup(ctx context.Context, runner CommandRunner, store VolumeCacheStore, sagesetID uint32, handlers []CleanmgrHandler) error`。
- Produces: `NewWindowsVolumeCacheStore() VolumeCacheStore`（HKLM `SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\VolumeCaches`）。
- Produces: `newMemoryVolumeStore` 测试助手（在 `cleanmgr_test.go` 中定义）。

- [ ] **Step 1: 写失败测试**

```go
func TestRunVolumeCleanupRestoresStateFlags(t *testing.T) {
    store := newMemoryVolumeStore(map[string]uint32{
        "Previous Installations": 0,
        "Temporary Setup Files": 2,
        "Other Handler": 2,
    })
    during := uint32(99)
    runner := &fakeRunner{onRun: func() {
        during, _, _ = store.Get("Other Handler")
    }}
    err := RunVolumeCleanup(context.Background(), runner, store, 4242, []CleanmgrHandler{HandlerPreviousInstallations})
    if err != nil { t.Fatal(err) }
    if !strings.Contains(strings.Join(runner.last.Args, " "), "/sagerun:4242") {
        t.Fatalf("unexpected command: %+v", runner.last)
    }
    if during != 0 {
        t.Fatalf("non-target flag must be cleared during run: %d", during)
    }
    if got, _, _ := store.Get("Previous Installations"); got != 0 {
        t.Fatalf("original flag not restored: %d", got)
    }
    if got, _, _ := store.Get("Temporary Setup Files"); got != 2 {
        t.Fatalf("unrelated flag must be restored: %d", got)
    }
    if got, _, _ := store.Get("Other Handler"); got != 2 {
        t.Fatalf("non-target flag must be restored after run: %d", got)
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance -run TestRunVolumeCleanup -v`
Expected: FAIL，类型未定义。

- [ ] **Step 3: 实现助手**

枚举所有 handler 的 `StateFlags<sagesetID>`（DWORD，缺失视为 0）；保存原值；目标 handler 设 2，其余设 0；执行 `cleanmgr.exe /sagerun:<id>`（超时 30 分钟）；无论成功失败都在 `defer` 中恢复原值（原缺失则删除）；返回命令错误和恢复错误合并。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance -run TestRunVolumeCleanup -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/cleanmgr.go internal/maintenance/env.go internal/maintenance/cleanmgr_test.go
git commit -m "feat(maintenance): add cleanmgr volume cache helper" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 12: Windows.old 模块

**Files:**
- Create: `internal/maintenance/modules/windowsold/module.go`, `module_test.go`
- Modify: `maintenance_modules.go`

**Interfaces:**
- Produces: `func New() maintenance.Module`；ID `system.windowsold`；动作 `clean`；risk high、`RequiresAdmin=true`、`DefaultScan=false`、`SupportsBackup=false`。
- Consumes: `Env.Paths.SystemDrive`、`Env.Runner`、`Env.VolumeCaches`、`RunVolumeCleanup`。

- [ ] **Step 1: 写失败测试**

```go
func TestWindowsOldScanFindsKnownFolders(t *testing.T) {
    env := testEnv(t, &fakeRunner{})
    env.Paths.SystemDrive = t.TempDir()
    for _, name := range []string{"Windows.old", "$Windows.~BT"} {
        if err := os.MkdirAll(filepath.Join(env.Paths.SystemDrive, name), 0o755); err != nil { t.Fatal(err) }
        if err := os.WriteFile(filepath.Join(env.Paths.SystemDrive, name, "x"), []byte("1234"), 0o644); err != nil { t.Fatal(err) }
    }
    result, err := windowsold.New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
    if err != nil { t.Fatal(err) }
    if len(result.Items) != 2 || result.Bytes != 8 { t.Fatalf("unexpected result: %+v", result) }
}

func TestWindowsOldExecuteFailureDoesNotDelete(t *testing.T) {
    env := testEnv(t, &fakeRunner{err: errors.New("cleanmgr failed")})
    env.Paths.SystemDrive = t.TempDir()
    path := filepath.Join(env.Paths.SystemDrive, "Windows.old")
    if err := os.MkdirAll(path, 0o755); err != nil { t.Fatal(err) }
    if err := os.WriteFile(filepath.Join(path, "x"), []byte("1"), 0o644); err != nil { t.Fatal(err) }
    env.VolumeCaches = newFakeVolumeStore()
    mod := windowsold.New()
    result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
    if err != nil || len(result.Items) != 1 { t.Fatalf("scan failed: %+v %v", result, err) }
    report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
        ModuleID: "system.windowsold", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
    }, nil)
    if err == nil { t.Fatal("cleanmgr failure must return an error") }
    if report.Affected != 0 || len(report.Errors) == 0 { t.Fatalf("unexpected report: %+v", report) }
    if _, statErr := os.Stat(path); statErr != nil {
        t.Fatal("failed cleanup must keep the directory")
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/windowsold -v`
Expected: FAIL，包未定义。

- [ ] **Step 3: 实现模块**

扫描 `Windows.old`、`$Windows.~BT`、`$Windows.~WS`（仅这三个固定名），统计大小；执行只调用 `RunVolumeCleanup`，handlers 为 `HandlerPreviousInstallations`、`HandlerTemporarySetupFiles`、`HandlerSetupLogFiles`；失败时报告错误并保留目录，绝不回退到 takeown/`RemoveAll`。`Preview` 返回“将打开 Windows 磁盘清理处理器清理以前的 Windows 安装/临时安装文件”。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/windowsold -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/windowsold maintenance_modules.go
git commit -m "feat(maintenance): add windows.old cleanup module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 13: 升级残留模块

**Files:**
- Create: `internal/maintenance/modules/upgradeleftovers/module.go`, `module_test.go`
- Modify: `maintenance_modules.go`

**Interfaces:**
- Produces: `func New() maintenance.Module`；ID `system.upgradeleftovers`；动作 `clean`；risk medium、`RequiresAdmin=true`、`DefaultScan=true`、`SupportsBackup=false`。
- Consumes: `Env.Paths`、`Env.Runner`、`Env.VolumeCaches`、`RunVolumeCleanup`。

- [ ] **Step 1: 写失败测试**

```go
func TestUpgradeLeftoversScanKnownPaths(t *testing.T) {
    env := testEnv(t, &fakeRunner{})
    env.Paths.SystemDrive = t.TempDir()
    env.Paths.WindowsDir = t.TempDir()
    for _, path := range []string{
        filepath.Join(env.Paths.SystemDrive, "$Windows.~BT"),
        filepath.Join(env.Paths.WindowsDir, "Panther"),
    } {
        if err := os.MkdirAll(path, 0o755); err != nil { t.Fatal(err) }
        if err := os.WriteFile(filepath.Join(path, "x.log"), []byte("log"), 0o644); err != nil { t.Fatal(err) }
    }
    result, err := upgradeleftovers.New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
    if err != nil { t.Fatal(err) }
    if len(result.Items) != 2 || result.Bytes != 6 { t.Fatalf("unexpected result: %+v", result) }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/upgradeleftovers -v`
Expected: FAIL。

- [ ] **Step 3: 实现模块**

扫描 `$Windows.~BT`、`$Windows.~WS`、`%WINDIR%\Panther`、`%WINDIR%\Setup\Logs`；执行 `RunVolumeCleanup`，handlers 为 `HandlerTemporarySetupFiles`、`HandlerSetupLogFiles`、`HandlerWindowsUpgradeLogFiles`；失败只报告。`Preview` 返回将清理的 Windows 升级日志/临时安装文件。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/upgradeleftovers -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/upgradeleftovers maintenance_modules.go
git commit -m "feat(maintenance): add upgrade leftovers module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 14: 休眠文件模块

**Files:**
- Create: `internal/maintenance/modules/hibernation/module.go`, `module_test.go`
- Modify: `maintenance_modules.go`

**Interfaces:**
- Produces: `func New() maintenance.Module`；ID `system.hibernation`；动作 `clean`；risk medium、`RequiresAdmin=true`、`DefaultScan=true`、`SupportsBackup=false`。
- Consumes: `Env.Paths.SystemDrive`、`Env.Runner`。

- [ ] **Step 1: 写失败测试**

```go
func TestHibernationScanAndExecute(t *testing.T) {
    runner := &fakeRunner{}
    env := testEnv(t, runner)
    env.Paths.SystemDrive = t.TempDir()
    path := filepath.Join(env.Paths.SystemDrive, "hiberfil.sys")
    if err := os.WriteFile(path, make([]byte, 4096), 0o644); err != nil { t.Fatal(err) }
    mod := hibernation.New()
    result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
    if err != nil || len(result.Items) != 1 || result.Bytes != 4096 { t.Fatalf("unexpected: %+v %v", result, err) }
    report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
        ModuleID: "system.hibernation", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
    }, nil)
    if err != nil { t.Fatal(err) }
    if runner.last.Exe != "powercfg.exe" || strings.Join(runner.last.Args, " ") != "/hibernate off" {
        t.Fatalf("unexpected command: %+v", runner.last)
    }
    if report.Affected != 1 || !strings.Contains(report.RestoreHint, "powercfg /hibernate on") {
        t.Fatalf("unexpected report: %+v", report)
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/hibernation -v`
Expected: FAIL。

- [ ] **Step 3: 实现模块**

扫描只 `os.Stat(filepath.Join(SystemDrive, "hiberfil.sys"))`；存在则一个 item，bytes=size；执行只 `powercfg.exe /hibernate off`（超时 1 分钟）；成功后重新 stat，若消失则 FreedBytes=原大小；`Preview` 明示“关闭快速启动和混合睡眠，可用 powercfg /hibernate on 恢复”。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/hibernation -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/hibernation maintenance_modules.go
git commit -m "feat(maintenance): add hibernation file module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 15: 系统还原点模块

**Files:**
- Create: `internal/maintenance/modules/restorepoints/module.go`, `module_test.go`
- Create: `internal/winutil/restorepoint_windows.go`, `restorepoint_test.go`
- Modify: `maintenance_modules.go`, `internal/maintenance/env.go`（`NewEnv` 默认把 `RemoveRestorePoint` 设为 `winutil.RemoveRestorePoint`）

**Interfaces:**
- Produces: `func New() maintenance.Module`；ID `system.restorepoints`；动作 `clean`；risk high、`RequiresAdmin=true`、`DefaultScan=false`、`SupportsBackup=false`。
- Consumes: `Env.Runner`、`Env.RemoveRestorePoint func(uint32) error`。

- [ ] **Step 1: 写失败测试**

```go
func TestRestorePointsParseAndRemove(t *testing.T) {
    runner := &fakeRunner{output: maintenance.CommandOutput{Stdout: `[{"SequenceNumber":12,"Description":"手动","CreationTime":"2026-11-01T10:00:00"}]`}}
    env := testEnv(t, runner)
    removed := uint32(0)
    env.RemoveRestorePoint = func(seq uint32) error { removed = seq; return nil }
    mod := restorepoints.New()
    result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
    if err != nil || len(result.Items) != 1 { t.Fatalf("unexpected: %+v %v", result, err) }
    report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
        ModuleID: "system.restorepoints", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
    }, nil)
    if err != nil || removed != 12 || report.Affected != 1 { t.Fatalf("unexpected: %+v %v", report, err) }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/restorepoints -v`
Expected: FAIL。

- [ ] **Step 3: 实现模块**

扫描：`powershell.exe -NoProfile -NonInteractive -Command "Get-CimInstance -Namespace root/default -ClassName SystemRestore | Select-Object SequenceNumber,Description,CreationTime,RestorePointType | ConvertTo-Json -Compress"`；解析对象/数组；一个还原点一个 item；`Preview` 列出 sequence/description。执行：item meta 中取 sequence，调用 `Env.RemoveRestorePoint`（`winutil.RemoveRestorePoint` 通过 `srclient.dll!SRRemoveRestorePoint` 实现）。无还原点时返回 0 条目 + warning，不标记整机不可用。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/restorepoints -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/restorepoints internal/winutil/restorepoint_windows.go internal/winutil/restorepoint_test.go internal/maintenance/env.go maintenance_modules.go
git commit -m "feat(maintenance): add restore point module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 16: 组件存储（WinSxS）模块

**Files:**
- Create: `internal/maintenance/modules/componentstore/module.go`, `module_test.go`
- Modify: `maintenance_modules.go`

**Interfaces:**
- Produces: `func New() maintenance.Module`；ID `system.componentstore`；动作 `clean`；选项 `resetBase`（bool，默认 false）；risk medium（`resetBase=true` 时 high）、`RequiresAdmin=true`、`DefaultScan=false`、`SupportsBackup=false`。
- Consumes: `Env.Runner`。

- [ ] **Step 1: 写失败测试**

```go
func TestComponentStoreParseAnalyzeOutput(t *testing.T) {
    runner := &fakeRunner{output: maintenance.CommandOutput{Stdout: `Actual Size of Component Store : 8.42 GB
    Shared with Windows : 6.83 GB
    Backups and Disabled Features : 1.20 GB
    Cache and Temporary Data : 389.42 MB
Number of Reclaimable Packages : 2
Component Store Cleanup Recommended : Yes`}}
    env := testEnv(t, runner)
    result, err := componentstore.New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
    if err != nil || len(result.Items) != 1 { t.Fatalf("unexpected: %+v %v", result, err) }
    if result.Items[0].Bytes < 8*1024*1024*1024 {
        t.Fatalf("size not parsed: %+v", result.Items[0])
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/componentstore -v`
Expected: FAIL。

- [ ] **Step 3: 实现模块**

扫描：`dism.exe /Online /Cleanup-Image /AnalyzeComponentStore /English`，超时 10 分钟；解析 `Actual Size of Component Store`、`Backups and Disabled Features`、`Cache and Temporary Data`、`Number of Reclaimable Packages`、`Component Store Cleanup Recommended`；一个 item。执行：`dism.exe /Online /Cleanup-Image /StartComponentCleanup /English`，若 `Options["resetBase"]=="true"` 追加 `/ResetBase`；超时 60 分钟；不提供取消；`Preview` 显示完整命令和 `/ResetBase` 风险说明。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/componentstore -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/componentstore maintenance_modules.go
git commit -m "feat(maintenance): add component store module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 17: 启动项模块（Run / 启动文件夹）

**Files:**
- Create: `internal/maintenance/modules/startup/module.go`, `scan.go`, `execute.go`, `restore.go`, `module_test.go`
- Create: `internal/maintenance/registrytest/fake.go`（共享测试假注册表）
- Create: `internal/maintenance/registry_access.go`, `registry_access_test.go`（`WindowsRegistry` 实现 Task 2 的 `RegistryAccess`）
- Modify: `maintenance_modules.go`, `internal/maintenance/env.go`（`NewEnv` 默认把 `Registry` 设为 `NewWindowsRegistry()`）

**Interfaces:**
- Produces: `func New() maintenance.Module`；ID `startup.items`；动作 `disable`、`enable`、`delete`；risk medium、`RequiresAdmin=false`（条目级标记）、`DefaultScan=false`、`SupportsBackup=true`。
- Consumes: `Env.Registry`（Run/RunOnce、`StartupApproved`）、`Env.Paths`、`Env.Backups`、`Env.Runner`（计划任务在 Task 18 加入）。
- Produces: `registrytest.NewFake() maintenance.RegistryAccess`，内存实现 Task 2 的全部方法，供 startup/registryresidue 测试使用。
- Produces: `WindowsRegistry` 实现 `RegistryAccess`，按 32/64 位视图打开 HKCU/HKLM。
- Produces: `BackupRestorer` 实现。

- [ ] **Step 1: 写失败测试**

```go
func TestStartupDisableKeepsItemVisibleAndReenables(t *testing.T) {
    env := testEnv(t, &fakeRunner{})
    env.Registry = registrytest.NewFake()
    env.Backups, _ = maintenance.NewFileBackupStore(t.TempDir())
    key := `Software\Microsoft\Windows\CurrentVersion\Run`
    env.Registry.SetString(maintenance.HiveCurrentUser, 0, key, "Example", `C:\Apps\example.exe`)
    mod := startup.New()

    result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
    if err != nil || len(result.Items) != 1 { t.Fatalf("unexpected: %+v %v", result, err) }
    item := result.Items[0]
    if _, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
        ModuleID: "startup.items", ItemIDs: []string{item.ID}, Action: "disable",
    }, nil); err != nil { t.Fatal(err) }

    result2, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
    if err != nil || len(result2.Items) != 1 || result2.Items[0].State != "disabled" {
        t.Fatalf("disabled item must stay visible: %+v %v", result2, err)
    }
    if _, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
        ModuleID: "startup.items", ItemIDs: []string{result2.Items[0].ID}, Action: "enable",
    }, nil); err != nil { t.Fatal(err) }
    if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, key, "Example"); err != nil || got != `C:\Apps\example.exe` {
        t.Fatalf("value not restored: %q %v", got, err)
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/startup -v`
Expected: FAIL。

- [ ] **Step 3: 实现扫描/禁用/启用**

扫描：枚举 HKCU/HKLM/WOW6432Node 的 Run/RunOnce，用户/公共启动文件夹；读 `StartupApproved` 首字节（2/6 启用、3 禁用）；合并 `Env.Backups.List()` 中本模块的 disabled 条目，保持稳定 ID；`Item.Meta` 存 `source/hive/view/key/value/file/backupId`。执行 disable：写备份（Run 值 JSON + StartupApproved 原始字节；快捷方式复制 `.lnk`），成功后删 Run 值或移动 `.lnk`。执行 enable：从备份恢复值/快捷方式/原始字节。delete：disable 后删除备份的恢复标记。Restore：按 ManifestItem.Kind 恢复，并验证目标在允许的 Run 键/启动文件夹内。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/startup -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/startup internal/maintenance/registrytest internal/maintenance/registry_access.go internal/maintenance/registry_access_test.go maintenance_modules.go internal/maintenance/env.go
git commit -m "feat(maintenance): add startup item module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 18: 启动项模块（登录触发计划任务）

**Files:**
- Modify: `internal/maintenance/modules/startup/scan.go`, `execute.go`, `restore.go`, `module_test.go`
- Modify: `maintenance_modules.go`（通常无需改动）

**Interfaces:**
- Produces: `startup.items` 新增计划任务来源；`ScanOptions.IncludeMicrosoftTasks bool` 控制是否显示 `\Microsoft\` 任务；任务条目 `RequiresAdmin=true`。
- Consumes: `Env.Runner` 执行 PowerShell `Get-ScheduledTask`/`Disable-ScheduledTask`/`Enable-ScheduledTask`。

- [ ] **Step 1: 写失败测试**

```go
func TestStartupIncludesLogonTasksAndFiltersMicrosoft(t *testing.T) {
    runner := &fakeRunner{output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"AppUpdate","TaskPath":"\\Vendor\\","State":"Ready"},
      {"TaskName":"Defrag","TaskPath":"\\Microsoft\\Windows\\Defrag\\","State":"Ready"}
    ]`}}
    env := testEnv(t, runner)
    env.Registry = registrytest.NewFake()
    env.Backups, _ = maintenance.NewFileBackupStore(t.TempDir())
    result, err := startup.New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
    if err != nil { t.Fatal(err) }
    if len(result.Items) != 1 || !strings.Contains(result.Items[0].Path, "AppUpdate") {
        t.Fatalf("Microsoft task must be filtered by default: %+v", result.Items)
    }
    resultAll, err := startup.New().Scan(context.Background(), env, maintenance.ScanOptions{IncludeMicrosoftTasks: true}, nil)
    if err != nil || len(resultAll.Items) != 2 { t.Fatalf("include Microsoft failed: %+v %v", resultAll, err) }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/startup -run TestStartupIncludesLogonTasks -v`
Expected: FAIL，任务未实现。

- [ ] **Step 3: 实现计划任务来源**

扫描 PowerShell：`Get-ScheduledTask | Where-Object { $_.Triggers.CimClass.CimClassName -match 'Logon' } | Select-Object TaskName,TaskPath,State | ConvertTo-Json -Compress`；默认过滤 `\Microsoft\`，`IncludeMicrosoftTasks` 时包含。条目 `Meta["source"]="task"`、`taskPath`、`taskName`。disable：备份 `wasEnabled`，`Disable-ScheduledTask -TaskPath ... -TaskName ...`；enable：`Enable-ScheduledTask`；restore：按备份原状态启用。所有命令固定参数，不经 shell。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/startup -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/startup
git commit -m "feat(maintenance): include logon scheduled tasks in startup module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 19: 注册表残留模块

**Files:**
- Create: `internal/maintenance/modules/registryresidue/module.go`, `scan.go`, `execute.go`, `restore.go`, `module_test.go`
- Create: `internal/winutil/msi_windows.go`, `msi_test.go`
- Modify: `maintenance_modules.go`, `internal/maintenance/env.go`（`NewEnv` 默认把 `MsiProductState` 设为 `winutil.MsiProductInstalled`）

**Interfaces:**
- Produces: `func New() maintenance.Module`；ID `registry.residue`；动作 `clean`；risk high、`RequiresAdmin=false`（HKLM 条目级标记）、`DefaultScan=false`、`SupportsBackup=true`。
- Consumes: `Env.Registry`（Task 17 的 `WindowsRegistry`/`registrytest.Fake`）、`Env.Backups`、`Env.MsiProductState func(string) (bool, error)`（product code 是否已安装）、`Env.Logger`。
- Produces: `winutil.MsiProductInstalled(productCode string) (bool, error)`，通过 `msi.dll!MsiQueryProductStateW` 判断 `INSTALLSTATE_DEFAULT`/`INSTALLSTATE_LOCAL`。
- Produces: `BackupRestorer` 实现（`Restore(ctx, env, backup, manifest)`）。

- [ ] **Step 1: 写失败测试**

```go
func TestRegistryResidueFindsMissingUninstallTarget(t *testing.T) {
    env := testEnv(t, &fakeRunner{})
    env.Registry = registrytest.NewFake()
    env.Backups, _ = maintenance.NewFileBackupStore(t.TempDir())
    root := `Software\Microsoft\Windows\CurrentVersion\Uninstall\Broken`
    env.Registry.CreateKey(maintenance.HiveCurrentUser, 0, root)
    env.Registry.SetString(maintenance.HiveCurrentUser, 0, root, "DisplayName", "Broken App")
    env.Registry.SetString(maintenance.HiveCurrentUser, 0, root, "UninstallString", `"C:\Missing\uninstall.exe" /S`)
    result, err := registryresidue.New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
    if err != nil || len(result.Items) != 1 {
        t.Fatalf("expected one residue: %+v %v", result, err)
    }
    report, err := registryresidue.New().Execute(context.Background(), env, maintenance.ExecuteRequest{
        ModuleID: "registry.residue", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
    }, nil)
    if err != nil || report.BackupID == "" || report.Affected != 1 {
        t.Fatalf("unexpected report: %+v %v", report, err)
    }
}

func TestRegistryResidueRestoreRejectsOutOfScopeTarget(t *testing.T) {
    env := testEnv(t, &fakeRunner{})
    env.Registry = registrytest.NewFake()
    store, err := maintenance.NewFileBackupStore(t.TempDir())
    if err != nil { t.Fatal(err) }
    env.Backups = store
    data := []byte(`{"type":"string","data":"evil"}`)
    backup, err := store.Create("registry.residue", "tampered", map[string][]byte{"item-0001.json": data},
        []maintenance.ManifestItem{{
            Kind: "registryValue", Hive: "HKCU", View: 0,
            Key: `Software\Microsoft\Windows\CurrentVersion\Run`, Value: "Evil",
            File: "item-0001.json", SHA256: maintenance.HashBytes(data),
        }})
    if err != nil { t.Fatal(err) }
    _, manifest, err := store.Load(backup.ID)
    if err != nil { t.Fatal(err) }
    mod := registryresidue.New()
    report, err := mod.(maintenance.BackupRestorer).Restore(context.Background(), env, backup, manifest)
    if err == nil && report.Affected == 0 && len(report.Errors) == 0 {
        t.Fatal("out-of-scope restore must be rejected")
    }
    if report.Affected != 0 {
        t.Fatalf("out-of-scope restore must not affect anything: %+v", report)
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/registryresidue -v`
Expected: FAIL。

- [ ] **Step 3: 实现扫描/备份/删除/恢复**

扫描两类：Uninstall 失效项（`WindowsInstaller=1` 用 `MsiProductState`；否则解析 `UninstallString` 绝对 exe，exe 不存在且 `InstallLocation` 空/不存在才标记）、App Paths 默认值/Path 不存在。只枚举允许的根，跳过 `SystemComponent=1`、`ParentKeyName`、`ReleaseType=Update` 且无独立卸载信息。执行：写 JSON 备份（键递归 values/subkeys，或单值 type/data），成功后才删除；失败跳过该条目。恢复：只接受 `registryKey`/`registryValue`，hive/view/key 必须仍在 Uninstall/App Paths 根下，通过 registry API 重建；越界拒绝。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/registryresidue -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/registryresidue internal/winutil/msi_windows.go internal/winutil/msi_test.go internal/maintenance/env.go maintenance_modules.go
git commit -m "feat(maintenance): add registry residue module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 20: 空文件夹模块

**Files:**
- Create: `internal/maintenance/modules/emptyfolders/module.go`, `module_test.go`
- Modify: `maintenance_modules.go`

**Interfaces:**
- Produces: `func New() maintenance.Module`；ID `files.emptyfolders`；动作 `recycle`；risk low、`RequiresAdmin=false`、`DefaultScan=false`、`SupportsBackup=false`。
- Consumes: `Env.Paths`、`Env.Recycle`、`Env.Policy`。

- [ ] **Step 1: 写失败测试**

```go
func TestEmptyFoldersFindsLeafDirsAndSkipsNonEmpty(t *testing.T) {
    env := testEnv(t, &fakeRunner{})
    root := t.TempDir()
    empty := filepath.Join(root, "empty")
    nonEmpty := filepath.Join(root, "nonempty")
    if err := os.MkdirAll(empty, 0o755); err != nil { t.Fatal(err) }
    if err := os.MkdirAll(nonEmpty, 0o755); err != nil { t.Fatal(err) }
    if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("x"), 0o644); err != nil { t.Fatal(err) }
    result, err := emptyfolders.New().Scan(context.Background(), env, maintenance.ScanOptions{Roots: []string{root}}, nil)
    if err != nil || len(result.Items) != 1 || result.Items[0].Path != empty {
        t.Fatalf("unexpected: %+v %v", result, err)
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/emptyfolders -v`
Expected: FAIL。

- [ ] **Step 3: 实现模块**

扫描 `opts.Roots`（为空则用户桌面/文档/下载/图片/视频/音乐），`filepath.WalkDir` 跳过重解析点和排除项，收集没有子项的叶子目录；不删除扫描根。执行：重新 `os.ReadDir` 确认仍为空，调用 `Env.Recycle([]string{path})`；失败报告。`Preview` 列出将移入回收站的目录。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/emptyfolders -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/emptyfolders maintenance_modules.go
git commit -m "feat(maintenance): add empty folder module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 21: 失效快捷方式模块

**Files:**
- Create: `internal/maintenance/modules/brokenshortcuts/module.go`, `module_test.go`
- Create: `internal/winutil/shortcut_windows.go`, `internal/winutil/shortcut_test.go`
- Modify: `maintenance_modules.go`, `go.mod`（`go-ole` 提升为直接依赖）, `internal/maintenance/env.go`（`NewEnv` 默认把 `ResolveShortcut` 设为 `winutil.ResolveShortcut`）

**Interfaces:**
- Produces: `winutil.ResolveShortcut(path string) (string, error)`（COM `WScript.Shell`）。
- Produces: `func New() maintenance.Module`；ID `files.brokenshortcuts`；动作 `recycle`；risk low、`RequiresAdmin=false`、`DefaultScan=false`、`SupportsBackup=false`。
- Consumes: `Env.ResolveShortcut`、`Env.Recycle`、`Env.Paths`。

- [ ] **Step 1: 写失败测试**

```go
func TestBrokenShortcutsUsesResolver(t *testing.T) {
    env := testEnv(t, &fakeRunner{})
    root := t.TempDir()
    good := filepath.Join(root, "good.lnk")
    broken := filepath.Join(root, "broken.lnk")
    if err := os.WriteFile(good, []byte("x"), 0o644); err != nil { t.Fatal(err) }
    if err := os.WriteFile(broken, []byte("x"), 0o644); err != nil { t.Fatal(err) }
    env.ResolveShortcut = func(path string) (string, error) {
        if strings.Contains(path, "good") { return `C:\Windows\notepad.exe`, nil }
        return `C:\Missing\app.exe`, nil
    }
    result, err := brokenshortcuts.New().Scan(context.Background(), env, maintenance.ScanOptions{Roots: []string{root}}, nil)
    if err != nil || len(result.Items) != 1 || result.Items[0].Path != broken {
        t.Fatalf("unexpected: %+v %v", result, err)
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/winutil ./internal/maintenance/modules/brokenshortcuts -v`
Expected: FAIL。

- [ ] **Step 3: 实现解析器与模块**

`ResolveShortcut` 用 `go-ole` 创建 `WScript.Shell`，调用 `CreateShortcut(path)` 读 `TargetPath`；CoInitialize 每调用一次并成对释放；错误返回可读原因。模块扫描默认用户桌面/开始菜单/快速启动（可选公共目录），只处理 `.lnk`；目标不存在则 item；无法解析标记 `unknown` 且不默认勾选。执行 `Env.Recycle`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/winutil ./internal/maintenance/modules/brokenshortcuts -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/winutil/shortcut_windows.go internal/winutil/shortcut_test.go internal/maintenance/modules/brokenshortcuts internal/maintenance/env.go maintenance_modules.go go.mod go.sum
git commit -m "feat(maintenance): add broken shortcut module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 22: 旧安装包模块

**Files:**
- Create: `internal/maintenance/modules/oldinstallers/module.go`, `module_test.go`
- Modify: `maintenance_modules.go`

**Interfaces:**
- Produces: `func New() maintenance.Module`；ID `files.oldinstallers`；动作 `recycle`；risk medium、`RequiresAdmin=false`、`DefaultScan=false`、`SupportsBackup=false`。
- Consumes: `Env.Paths`、`Env.Recycle`、`Env.Policy`；`ScanOptions.OlderThanDays`（默认 90）。

- [ ] **Step 1: 写失败测试**

```go
func TestOldInstallersFiltersByExtensionAndAge(t *testing.T) {
    env := testEnv(t, &fakeRunner{})
    root := t.TempDir()
    old := filepath.Join(root, "setup.exe")
    recent := filepath.Join(root, "new.exe")
    other := filepath.Join(root, "notes.txt")
    for _, path := range []string{old, recent, other} {
        if err := os.WriteFile(path, []byte("x"), 0o644); err != nil { t.Fatal(err) }
    }
    oldTime := time.Now().AddDate(0, 0, -200)
    if err := os.Chtimes(old, oldTime, oldTime); err != nil { t.Fatal(err) }
    result, err := oldinstallers.New().Scan(context.Background(), env, maintenance.ScanOptions{
        Roots: []string{root}, OlderThanDays: 90,
    }, nil)
    if err != nil || len(result.Items) != 1 || result.Items[0].Path != old {
        t.Fatalf("unexpected: %+v %v", result, err)
    }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/maintenance/modules/oldinstallers -v`
Expected: FAIL。

- [ ] **Step 3: 实现模块**

扫描 `opts.Roots`（为空则 `%USERPROFILE%\Downloads`），扩展名 `.exe/.msi/.msix/.appx/.zip/.7z/.rar/.iso`，`ModTime` 早于 `Now - OlderThanDays`；跳过重解析点、排除项。执行 `Env.Recycle`，失败报告。`Preview` 列出文件路径/大小/修改时间。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/maintenance/modules/oldinstallers -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/maintenance/modules/oldinstallers maintenance_modules.go
git commit -m "feat(maintenance): add old installer module" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 23: 启动项页面

**Files:**
- Create: `frontend/src/views/StartupView.vue`
- Modify: `frontend/src/router.ts`, `frontend/src/components/AppSidebar.vue`, `frontend/src/stores/maintenance.ts`

**Interfaces:**
- Consumes: `ScanMaintenance({Modules:["startup.items"], ...})`、`PreviewMaintenance`、`ExecuteMaintenance`（action `disable`/`enable`/`delete`）、`ListBackups`/`RestoreBackup`（可选）。
- Produces: 启动项表格、筛选、状态开关、提权提示。

- [ ] **Step 1: 写失败测试（构建期）**

新建页面并在路由/侧边栏引用；此时页面/store 方法未完成。

- [ ] **Step 2: 运行构建确认失败**

Run: `cd frontend; npm run build`
Expected: FAIL。

- [ ] **Step 3: 实现页面**

筛选：全部/用户/系统/启动文件夹/计划任务；是否包含 Microsoft 任务（调用 `IncludeMicrosoftTasks`）。表格列：名称、命令、来源、范围、条目是否存在、状态、操作；“条目是否存在”只根据启动项/备份记录判断，不检测可执行文件目标。禁用后条目保留并显示“由 TrashCleanup 禁用”，开关可直接启用；删除放“更多”，二次确认。非管理员系统条目显示“需管理员”和提权按钮。

- [ ] **Step 4: 运行构建确认通过**

Run: `cd frontend; npm run build`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/src/views/StartupView.vue frontend/src/router.ts frontend/src/components/AppSidebar.vue frontend/src/stores/maintenance.ts
git commit -m "feat(ui): add startup items page" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 24: 注册表页面

**Files:**
- Create: `frontend/src/views/RegistryView.vue`
- Modify: `frontend/src/router.ts`, `frontend/src/components/AppSidebar.vue`, `frontend/src/stores/maintenance.ts`

**Interfaces:**
- Consumes: `ScanMaintenance({Modules:["registry.residue"]})`、`PreviewMaintenance`、`ExecuteMaintenance`、`ListBackups`。
- Produces: 分组列表、风险确认、备份提示。

- [ ] **Step 1: 写失败测试（构建期）**

页面引用 `useMaintenanceStore` 并渲染结果；此时未实现。

- [ ] **Step 2: 运行构建确认失败**

Run: `cd frontend; npm run build`
Expected: FAIL。

- [ ] **Step 3: 实现页面**

先扫描；按“失效卸载项/失效 App Paths”分组；每行显示名称、注册表路径、原因、风险、需管理员；默认不勾选；支持分组全选（仍走高风险确认）。底部“备份并修复”；确认框显示后端预览、备份位置、恢复入口。空结果显示“未发现高置信度残留”。

- [ ] **Step 4: 运行构建确认通过**

Run: `cd frontend; npm run build`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/src/views/RegistryView.vue frontend/src/router.ts frontend/src/components/AppSidebar.vue frontend/src/stores/maintenance.ts
git commit -m "feat(ui): add registry residue page" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 25: 文件整理页面、大文件/重复文件回收站改造与导航

**Files:**
- Create: `frontend/src/views/FileOrganizerView.vue`
- Modify: `frontend/src/views/LargeFilesView.vue`, `frontend/src/views/DuplicatesView.vue`, `frontend/src/router.ts`, `frontend/src/components/AppSidebar.vue`, `frontend/src/stores/maintenance.ts`

**Interfaces:**
- Consumes: `ScanMaintenance`（`files.emptyfolders` / `files.brokenshortcuts` / `files.oldinstallers`）、`PreviewMaintenance`、`ExecuteMaintenance`、`DeleteFiles(FileDeleteRequest)`。
- Produces: 文件整理入口页；大文件/重复文件默认回收站，永久删除需勾选。

- [ ] **Step 1: 写失败测试（构建期）**

页面/导航/调用签名未更新时 `npm run build` 失败。

- [ ] **Step 2: 运行构建确认失败**

Run: `cd frontend; npm run build`
Expected: FAIL（`DeleteFiles` 签名/页面缺失）。

- [ ] **Step 3: 实现页面与改造**

文件整理页三张卡片：空文件夹、失效快捷方式、旧安装包；每张卡片可选目录（持久化到 `ModuleRoots`）和旧安装包天数；扫描结果列表支持勾选/定位/执行。大文件/重复文件确认框增加“永久删除（不进入回收站）”复选框，默认不勾选；调用 `DeleteFiles({ paths, permanent })`；按钮文案改为“移到回收站”。导航增加“文件整理”，把大文件/重复文件放入“文件”组。

- [ ] **Step 4: 运行构建确认通过**

Run: `cd frontend; npm run build`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/src/views/FileOrganizerView.vue frontend/src/views/LargeFilesView.vue frontend/src/views/DuplicatesView.vue frontend/src/router.ts frontend/src/components/AppSidebar.vue frontend/src/stores/maintenance.ts
git commit -m "feat(ui): add file organizer and recycle by default" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 26: 备份面板、设置页、概览与导航收尾

**Files:**
- Create: `frontend/src/components/BackupsPanel.vue`
- Modify: `frontend/src/views/SettingsView.vue`, `frontend/src/views/OverviewView.vue`, `frontend/src/components/AppSidebar.vue`, `frontend/src/stores/maintenance.ts`, `frontend/src/stores/app.ts`

**Interfaces:**
- Consumes: `ListBackups`、`RestoreBackup`、`SaveConfig`（新增字段）。
- Produces: 设置页“备份与恢复”区块、备份保留天数/旧安装包天数/回收站模式/计划任务筛选设置；概览页“系统维护”提示卡。

- [ ] **Step 1: 写失败测试（构建期）**

组件/设置字段未实现时构建失败。

- [ ] **Step 2: 运行构建确认失败**

Run: `cd frontend; npm run build`
Expected: FAIL。

- [ ] **Step 3: 实现设置与概览**

设置页新增：备份列表（时间/模块/条目数/说明）、恢复/打开目录/删除备份、备份保留天数、旧安装包天数、文件删除模式（回收站/永久）、是否包含 Microsoft 计划任务、注册表修复前提示创建还原点。概览页增加“系统维护”卡片，链接到 `/maintenance`，说明系统维护是独立扫描。侧边栏按“清理/系统/文件”分组，更新“TrashCleanup”副标题为“Windows 清理与维护”。

- [ ] **Step 4: 运行构建确认通过**

Run: `cd frontend; npm run build`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/src/components/BackupsPanel.vue frontend/src/views/SettingsView.vue frontend/src/views/OverviewView.vue frontend/src/components/AppSidebar.vue frontend/src/stores/maintenance.ts frontend/src/stores/app.ts
git commit -m "feat(ui): add backups panel, settings and overview links" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 27: 最终集成、构建与手动验收

**Files:**
- Modify: `README.md`（功能列表、安全说明、已知限制）
- Modify: `docs/superpowers/specs/2026-11-10-expanded-scan-types-design.md`（仅当实现中调整了已定决策，保持文档一致）
- Test: `app_test.go`, `internal/maintenance/**/*_test.go`, frontend build

**Interfaces:**
- Consumes: 所有前序任务。
- Produces: 通过的 `go test ./...`、`npm run build`、`wails build`；手动验收清单。

- [ ] **Step 1: 运行全部 Go 测试**

Run: `go test ./...`
Expected: PASS。

- [ ] **Step 2: 构建前端**

Run: `cd frontend; npm run build`
Expected: PASS。

- [ ] **Step 3: 构建 Wails 应用**

Run: `wails build -clean`
Expected: PASS，产物 `build/bin/TrashCleanup.exe`。

- [ ] **Step 4: 手动验收**

在 Windows 10 22H2 / Windows 11 虚拟机快照中逐项检查：

- 普通权限扫描 → 提权 → 重新扫描 → 执行管理员模块。
- 系统维护：传递优化、Store、字体缓存、Windows.old、升级残留、休眠、还原点、组件存储。
- 启动项：禁用/启用/删除、重启后状态、备份恢复、任务管理器状态一致性。
- 注册表：扫描 → 备份 → 修复 → 恢复；越界备份被拒绝。
- 文件整理：空文件夹、快捷方式、旧安装包移入回收站并可还原。
- 大文件/重复文件：默认移入回收站；勾选永久删除后才永久删除。
- 确认框：预览文本、风险提示、不可恢复提示、提权提示、取消行为。
- 空状态/错误状态/扫描取消/长任务进度。

- [ ] **Step 5: 更新 README 并提交**

README 功能列表补充“系统维护/启动项/注册表/文件整理/回收站默认”，安全说明补充“用户文件默认回收站、注册表/启动项备份可恢复、高风险默认不勾选”，已知限制补充“DISM/还原点需要管理员、Windows.old 依赖磁盘清理处理器、UWP 启动项未覆盖”。

```bash
git add README.md
git commit -m "docs: document expanded cleanup and maintenance features" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Self-Review

**1. 规格覆盖：**

- §1 目标/非目标：Task 1–27 的安全边界、默认关闭、个人数据排除、系统对象处理均有对应任务。
- §2 方案 C：Task 2/7 的 maintenance 框架 + Task 9 的规则扩充。
- §3 架构/目录：Task 2–7、Task 8、Task 17–26 覆盖。
- §4 模型/接口：Task 2–7 定义 `Meta`/`Item`/`Module`/`Service`/`Session`/`BackupStore`。
- §5.1 缓存规则：Task 9。
- §5.2 系统模块：Task 10–16。
- §5.3 启动项/注册表：Task 17–19。
- §5.4 文件整理：Task 20–22、Task 25。
- §5.5 大文件/重复文件：Task 6、Task 25。
- §6 备份与恢复：Task 5、Task 17、Task 19、Task 26。
- §7 安全设计：Task 3–7、Task 11–19。
- §8 API：Task 6、Task 7。
- §9 UI：Task 8、Task 23–26。
- §10 配置：Task 1、Task 26。
- §11 性能/并发：Task 7、Task 16。
- §12 测试：每个任务内 TDD + Task 27 手动验收。
- §13 阶段：任务顺序对应 P0–P6。
- §14 风险：Review Focus + Task 27 手动验收。
- §15 决策：实现遵循文档决策。

**2. 步骤扫描：** 每个任务都有失败测试、实现、通过测试、提交；UI 任务以构建失败/通过代替单测，符合项目现状。

**3. 类型一致性：** `maintenance.Meta`、`Item`、`Module`、`Service`、`Session`、`BackupStore`、`Env`、`FileDeleteRequest` 在后续任务中名称一致；`DeleteFiles` 签名在 Task 6 定义、Task 25 使用。

**4. Review Focus：** 七条均映射到具体任务测试；Task 27 再用手动验收覆盖系统级交互。

**5. 比例：** 计划以签名、测试名和断言为主，未展开实现体；高风险模块的关键约束（cleanmgr 恢复、备份校验、会话白名单）用测试固定。
