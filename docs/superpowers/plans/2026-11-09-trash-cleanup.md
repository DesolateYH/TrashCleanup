# TrashCleanup 实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 构建一个 Windows 桌面垃圾清理软件，支持系统/浏览器/应用缓存清理、大文件查找、重复文件检测、预览确认与按需提权。

**Architecture:** Wails 2.x 单应用：Go 后端提供规则驱动的扫描/清理核心与 Windows 系统能力，Vue 3 + TypeScript 前端提供可视化界面，前后端通过 Wails 绑定方法与事件通信。所有删除路径经过 `internal/safety` 校验，`internal/*` 不依赖 UI，可独立单测。

**Tech Stack:** Go 1.23.5 · Wails v2.8.2（已安装）· Vue 3 · TypeScript · Vite · Pinia · Vue Router · lucide-vue-next · WebView2 · Node 23.11.1 · npm 9.5.0

**Spec:** `docs/superpowers/specs/2026-11-08-trash-cleanup-design.md`

## Global Constraints

- 仅支持 Windows 10 22H2+ / Windows 11，x64；不写跨平台分支。
- Go module 路径为 `trashcleanup`；所有内部包导入使用 `trashcleanup/internal/...`。
- `golang.org/x/sys` 固定为 `v0.30.0`（要求 Go 1.18+，包含本计划用到的 Windows API；避免被升级到要求 Go 1.24 的版本）。
- UI 全部使用简体中文；不引入重型 UI 组件库。
- 默认普通权限运行，不申请管理员；需管理员的规则在非管理员下标记为不可用，由用户主动触发 UAC 提权。
- 所有清理为永久删除；每次清理前必须二次确认；每次删除/跳过都写日志。
- 所有删除目标必须先经 `internal/safety` 校验；用户自定义规则不得位于受保护目录树内。
- Go 代码采用 TDD：先写失败测试，再实现，再跑测试；每个任务结束提交一次。
- 前端任务以 `npm run build` 与 `wails build` 通过为验证标准，交互行为按任务内手动检查项验证。
- 所有 git 提交信息末尾追加：`Co-Authored-By: Claude Code <noreply@anthropic.com>`。
- 不使用占位实现、TODO、mock UI 数据；前端调用真实 Wails 绑定。

---

## 文件结构总览

```
TrashCleanup/
├─ main.go                                  # Wails 入口
├─ app.go                                   # Wails 绑定方法、会话文件白名单、事件
├─ app_test.go                              # App 辅助函数测试
├─ wails.json                               # Wails 构建配置
├─ assets/
│  ├─ embed.go                              # go:embed 规则文件
│  └─ rules/{system,browser,app}.json       # 内置规则
├─ internal/
│  ├─ config/config.go                      # 配置读写、规范化、损坏恢复
│  ├─ config/logger.go                      # 清理日志与轮转
│  ├─ safety/match.go                       # 环境变量/通配符/glob 匹配
│  ├─ safety/policy.go                      # 路径安全策略、保护名单、WalkFiles
│  ├─ safety/policy_windows.go              # 重解析点、磁盘根
│  ├─ cleaner/models.go                     # Rule/ScanResult/CleanReport 等
│  ├─ cleaner/rules.go                      # 规则加载、配置合并、路径展开
│  ├─ cleaner/scanner.go                    # 并发扫描
│  ├─ cleaner/cleaner.go                    # 安全删除
│  ├─ cleaner/recyclebin_windows.go         # 回收站查询/清空
│  ├─ winutil/admin.go                      # 管理员检测
│  ├─ winutil/relaunch.go                   # UAC 提权重启
│  ├─ winutil/process.go                    # 运行中进程检测
│  ├─ winutil/drives.go                     # 逻辑磁盘列表
│  ├─ largefiles/largefiles.go              # 大文件扫描
│  └─ duplicates/duplicates.go              # 重复文件检测
├─ frontend/
│  ├─ src/main.ts
│  ├─ src/router.ts
│  ├─ src/App.vue
│  ├─ src/styles/main.css
│  ├─ src/lib/format.ts
│  ├─ src/stores/app.ts
│  ├─ src/components/{AppSidebar,ScanRing,CategoryCard,ConfirmDialog}.vue
│  └─ src/views/{Overview,Category,LargeFiles,Duplicates,Settings}View.vue
├─ tools/genicon/main.go                    # 生成应用图标
└─ build/                                   # Wails 构建资源（模板生成）
```

---

## Task 1: 初始化 Wails 项目

**Files:**
- Create: `main.go`, `app.go`, `go.mod`, `go.sum`, `wails.json`, `frontend/`（模板）, `build/`（模板）, `.gitignore`
- Modify: `wails.json`, `main.go`

**Interfaces:**
- Produces: 可运行的 Wails 项目骨架；`main.go` 中 `//go:embed all:frontend/dist` 资源嵌入；`app.go` 中临时 `App` 类型（后续任务替换）。

- [ ] **Step 1: 在临时目录用官方模板初始化，再复制进当前仓库**

```bash
export PATH="$PATH:$(go env GOPATH)/bin"
wails version
SCAFFOLD=$(mktemp -d)
cd "$SCAFFOLD"
wails init -n trashcleanup -t vue-ts
cp -R "$SCAFFOLD/trashcleanup/." "C:/Users/DesolateYH/orca/projects/TrashCleanup/"
cd "C:/Users/DesolateYH/orca/projects/TrashCleanup"
grep '^module ' go.mod
```

Expected: `wails version` 输出 v2.8.2；`grep` 输出 `module trashcleanup`。若 module 不是 `trashcleanup`，把 `go.mod` 第一行改为 `module trashcleanup`。

- [ ] **Step 2: 调整构建输出名与应用窗口参数**

编辑 `wails.json`：把 `"outputfilename"` 的值改为 `"TrashCleanup"`，保留其他字段。

编辑 `main.go` 中 `wails.Run(&options.App{...})`：

```go
err := wails.Run(&options.App{
    Title:         "TrashCleanup",
    Width:         1180,
    Height:        760,
    MinWidth:      980,
    MinHeight:     640,
    AssetServer:   &assetserver.Options{Assets: assets},
    BackgroundColour: &options.RGBA{R: 245, G: 247, B: 250, A: 1},
    OnStartup:     app.startup,
    OnShutdown:    app.shutdown,
    Bind:          []interface{}{app},
})
```

若模板 `App` 没有 `shutdown` 方法，先在 `app.go` 添加空方法：

```go
func (a *App) shutdown(ctx context.Context) {}
```

- [ ] **Step 3: 安装依赖并构建**

```bash
touch .gitignore
for entry in "build/bin/" "frontend/node_modules/" "frontend/dist/"; do
  grep -qxF "$entry" .gitignore || echo "$entry" >> .gitignore
done
export PATH="$PATH:$(go env GOPATH)/bin"
go mod tidy
wails build
ls -l build/bin/TrashCleanup.exe
```

Expected: 构建成功，`build/bin/TrashCleanup.exe` 存在。首次构建会下载 Go 与 npm 依赖，耗时较长。

- [ ] **Step 4: 启动验证**

```bash
./build/bin/TrashCleanup.exe
```

Expected: 弹出 Wails 示例窗口（模板页面），关闭窗口退出。此步骤仅验证工具链，窗口内容在后续任务替换。

- [ ] **Step 5: 提交**

```bash
git add -A
git commit -m "chore: 初始化 Wails + Vue 3 项目骨架

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 2: 配置读写与损坏恢复

**Files:**
- Create: `internal/config/config.go`
- Test: `internal/config/config_test.go`

**Interfaces:**
- Produces:
  - `type Config struct { Version int; Theme string; DisabledRules []string; EnabledRules []string; CustomRules []CustomRule; Exclusions []string; LargeFileThresholdMB int; DuplicateMinSizeMB int; LogRetentionDays int }`
  - `type CustomRule struct { ID, Name string; Paths, Include, Exclude []string; DeleteMode, Risk string; Enabled bool }`
  - `func Default() Config`
  - `func Normalize(cfg Config) Config`
  - `func Dir() (string, error)` → `%AppData%\TrashCleanup`
  - `func FilePath() (string, error)`
  - `func Load() (Config, error)`（缺失时创建默认；损坏时备份并重置，返回非 nil error 作为警告）
  - `func Save(cfg Config) error`（原子写入）

> 说明：为支持“默认关闭的规则被用户重新启用”，Config 增加 `EnabledRules` 显式启用列表；这是对设计文档配置示例的补充，不改变既有字段语义。

- [ ] **Step 1: 写失败测试**

`internal/config/config_test.go`：

```go
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadCreatesDefaultConfig(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Version != 1 {
		t.Fatalf("Version = %d, want 1", cfg.Version)
	}
	if cfg.LargeFileThresholdMB != 100 || cfg.DuplicateMinSizeMB != 1 || cfg.LogRetentionDays != 7 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	path, err := FilePath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config file was not created: %v", err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	cfg := Default()
	cfg.Theme = ThemeDark
	cfg.DisabledRules = []string{"system.logs"}
	cfg.CustomRules = []CustomRule{{
		ID: "user.1", Name: "缓存", Paths: []string{`D:\Cache`}, Enabled: true,
	}}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != ThemeDark || len(got.DisabledRules) != 1 || len(got.CustomRules) != 1 {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if got.CustomRules[0].DeleteMode != "contents" || got.CustomRules[0].Risk != "medium" {
		t.Fatalf("custom rule defaults not applied: %+v", got.CustomRules[0])
	}
}

func TestLoadRecoversCorruptConfig(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	path, _ := FilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err == nil || !strings.Contains(err.Error(), "已重置") {
		t.Fatalf("expected reset warning, got %v", err)
	}
	if cfg.Theme != ThemeSystem {
		t.Fatalf("expected default config, got %+v", cfg)
	}
	backups, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "config.broken-*.json"))
	if len(backups) != 1 {
		t.Fatalf("expected one backup, got %d", len(backups))
	}
}

func TestNormalizeFillsInvalidValues(t *testing.T) {
	cfg := Config{Theme: "neon", LargeFileThresholdMB: -1, DuplicateMinSizeMB: 0, LogRetentionDays: 0}
	got := Normalize(cfg)
	if got.Version != 1 || got.Theme != ThemeSystem {
		t.Fatalf("bad header: %+v", got)
	}
	if got.LargeFileThresholdMB != 100 || got.DuplicateMinSizeMB != 1 || got.LogRetentionDays != 7 {
		t.Fatalf("bad numeric defaults: %+v", got)
	}
	if got.DisabledRules == nil || got.EnabledRules == nil || got.CustomRules == nil || got.Exclusions == nil {
		t.Fatalf("slices must be non-nil: %+v", got)
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test ./internal/config -run TestLoad -v
```

Expected: FAIL，编译错误 `undefined: Load`。

- [ ] **Step 3: 实现配置包**

`internal/config/config.go`：

```go
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

type CustomRule struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Paths      []string `json:"paths"`
	Include    []string `json:"include"`
	Exclude    []string `json:"exclude"`
	DeleteMode string   `json:"deleteMode"`
	Risk       string   `json:"risk"`
	Enabled    bool     `json:"enabled"`
}

type Config struct {
	Version              int          `json:"version"`
	Theme                string       `json:"theme"`
	DisabledRules        []string     `json:"disabledRules"`
	EnabledRules         []string     `json:"enabledRules"`
	CustomRules          []CustomRule `json:"customRules"`
	Exclusions           []string     `json:"exclusions"`
	LargeFileThresholdMB int          `json:"largeFileThresholdMB"`
	DuplicateMinSizeMB   int          `json:"duplicateMinSizeMB"`
	LogRetentionDays     int          `json:"logRetentionDays"`
}

func Default() Config {
	return Config{
		Version:              1,
		Theme:                ThemeSystem,
		DisabledRules:        []string{},
		EnabledRules:         []string{},
		CustomRules:          []CustomRule{},
		Exclusions:           []string{},
		LargeFileThresholdMB: 100,
		DuplicateMinSizeMB:   1,
		LogRetentionDays:     7,
	}
}

func Normalize(cfg Config) Config {
	if cfg.Version <= 0 {
		cfg.Version = 1
	}
	switch cfg.Theme {
	case ThemeSystem, ThemeLight, ThemeDark:
	default:
		cfg.Theme = ThemeSystem
	}
	if cfg.LargeFileThresholdMB <= 0 {
		cfg.LargeFileThresholdMB = 100
	}
	if cfg.DuplicateMinSizeMB <= 0 {
		cfg.DuplicateMinSizeMB = 1
	}
	if cfg.LogRetentionDays <= 0 {
		cfg.LogRetentionDays = 7
	}
	if cfg.DisabledRules == nil {
		cfg.DisabledRules = []string{}
	}
	if cfg.EnabledRules == nil {
		cfg.EnabledRules = []string{}
	}
	if cfg.CustomRules == nil {
		cfg.CustomRules = []CustomRule{}
	}
	if cfg.Exclusions == nil {
		cfg.Exclusions = []string{}
	}
	for i := range cfg.CustomRules {
		r := &cfg.CustomRules[i]
		if r.DeleteMode == "" {
			r.DeleteMode = "contents"
		}
		if r.Risk == "" {
			r.Risk = "medium"
		}
		if r.Include == nil {
			r.Include = []string{"**/*"}
		}
		if r.Exclude == nil {
			r.Exclude = []string{}
		}
	}
	return cfg
}

func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "TrashCleanup"), nil
}

func FilePath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

func Load() (Config, error) {
	path, err := FilePath()
	if err != nil {
		return Default(), err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Default(), err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg := Default()
		return cfg, Save(cfg)
	}
	if err != nil {
		return Default(), err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		broken := filepath.Join(filepath.Dir(path), fmt.Sprintf("config.broken-%s.json", time.Now().Format("20060102-150405")))
		_ = os.WriteFile(broken, data, 0o644)
		cfg = Default()
		if saveErr := Save(cfg); saveErr != nil {
			return cfg, saveErr
		}
		return cfg, fmt.Errorf("配置已损坏，已重置（备份：%s）", broken)
	}
	return Normalize(cfg), nil
}

func Save(cfg Config) error {
	cfg = Normalize(cfg)
	path, err := FilePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
```

- [ ] **Step 4: 运行测试，确认通过**

```bash
go test ./internal/config -v
```

Expected: 4 个测试全部 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/config
git commit -m "feat: 配置读写、默认值与损坏恢复

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 3: 清理日志与轮转

**Files:**
- Create: `internal/config/logger.go`
- Test: `internal/config/logger_test.go`

**Interfaces:**
- Consumes: `Dir()`, `Config.LogRetentionDays`
- Produces:
  - `type Logger struct{...}`
  - `func NewLogger(dir string, retentionDays int) (*Logger, error)`（日志写入 `<dir>/logs`）
  - `func (l *Logger) SetRetentionDays(days int)`
  - `func (l *Logger) LogClean(ruleID, path string, size int64, result, reason string)`
  - `func (l *Logger) Prune(now time.Time) error`

- [ ] **Step 1: 写失败测试**

`internal/config/logger_test.go`：

```go
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoggerWritesCleanLine(t *testing.T) {
	dir := t.TempDir()
	logger, err := NewLogger(dir, 7)
	if err != nil {
		t.Fatal(err)
	}
	logger.LogClean("system.temp.user", `C:\Temp\a.tmp`, 123, "deleted", "")

	logsDir := filepath.Join(dir, "logs")
	files, err := os.ReadDir(logsDir)
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one log file, got %v, err=%v", files, err)
	}
	data, err := os.ReadFile(filepath.Join(logsDir, files[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"system.temp.user", `C:\Temp\a.tmp`, "123", "deleted"} {
		if !strings.Contains(text, want) {
			t.Fatalf("log missing %q: %s", want, text)
		}
	}
}

func TestLoggerEscapesTabsAndNewlines(t *testing.T) {
	dir := t.TempDir()
	logger, _ := NewLogger(dir, 7)
	logger.LogClean("r", "a\tb\nc", 1, "skipped", "line1\nline2")
	files, _ := os.ReadDir(filepath.Join(dir, "logs"))
	data, _ := os.ReadFile(filepath.Join(dir, "logs", files[0].Name()))
	if strings.Count(string(data), "\n") != 1 {
		t.Fatalf("log must be one line: %q", string(data))
	}
	if !strings.Contains(string(data), `a\tb\nc`) {
		t.Fatalf("path was not escaped: %q", string(data))
	}
}

func TestLoggerPrunesOldFiles(t *testing.T) {
	dir := t.TempDir()
	logger, _ := NewLogger(dir, 2)
	logsDir := filepath.Join(dir, "logs")
	old := filepath.Join(logsDir, "clean-2020-01-01.log")
	recent := filepath.Join(logsDir, "clean-2026-11-08.log")
	for _, p := range []string{old, recent} {
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := logger.Prune(time.Date(2026, 11, 9, 12, 0, 0, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old log should be removed: %v", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Fatalf("recent log should remain: %v", err)
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test ./internal/config -run TestLogger -v
```

Expected: FAIL，编译错误 `undefined: NewLogger`。

- [ ] **Step 3: 实现日志**

`internal/config/logger.go`：

```go
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Logger struct {
	dir           string
	retentionDays int
	mu            sync.Mutex
}

func NewLogger(dir string, retentionDays int) (*Logger, error) {
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, err
	}
	if retentionDays <= 0 {
		retentionDays = 7
	}
	return &Logger{dir: logDir, retentionDays: retentionDays}, nil
}

func (l *Logger) SetRetentionDays(days int) {
	if days <= 0 {
		days = 7
	}
	l.mu.Lock()
	l.retentionDays = days
	l.mu.Unlock()
}

func escapeLogField(s string) string {
	replacer := strings.NewReplacer("\t", `\t`, "\n", `\n`, "\r", `\r`)
	return replacer.Replace(s)
}

func (l *Logger) LogClean(ruleID, path string, size int64, result, reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := fmt.Sprintf("%s\t%s\t%s\t%d\t%s\t%s\n",
		time.Now().Format(time.RFC3339),
		escapeLogField(ruleID),
		escapeLogField(path),
		size,
		escapeLogField(result),
		escapeLogField(reason),
	)
	name := filepath.Join(l.dir, "clean-"+time.Now().Format("2006-01-02")+".log")
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}

func (l *Logger) Prune(now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return err
	}
	cutoff := now.AddDate(0, 0, -l.retentionDays)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "clean-") || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		datePart := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), "clean-"), ".log")
		date, err := time.ParseInLocation("2006-01-02", datePart, time.Local)
		if err != nil {
			continue
		}
		if date.Before(cutoff) {
			_ = os.Remove(filepath.Join(l.dir, entry.Name()))
		}
	}
	return nil
}
```

- [ ] **Step 4: 运行测试，确认通过**

```bash
go test ./internal/config -v
```

Expected: 全部 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/config
git commit -m "feat: 清理日志写入与按天轮转

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 4: 路径安全、通配符匹配与文件遍历

**Files:**
- Create: `internal/safety/match.go`, `internal/safety/policy.go`, `internal/safety/policy_windows.go`, `internal/safety/walk.go`
- Test: `internal/safety/match_test.go`, `internal/safety/policy_test.go`, `internal/safety/walk_test.go`

**Interfaces:**
- Produces:
  - `func ExpandEnv(value string) string`（支持 Windows `%VAR%` 写法）
  - `func ExpandPath(pattern string) (string, error)`
  - `func ExpandWildcardPath(pattern string) ([]string, error)`
  - `func MatchSegment(pattern, name string) bool`
  - `func MatchPath(pattern, target string) bool`
  - `func MatchAny(patterns []string, target string) bool`
  - `func MatchRulePath(patterns []string, root, target string) bool`
  - `func CanonicalPath(path string) (string, error)`
  - `func IsReparsePoint(path string) (bool, error)`
  - `type Policy struct{...}`
  - `func NewPolicy() *Policy`
  - `func (p *Policy) ValidateRuleRoot(root string, builtin bool) error`
  - `func (p *Policy) ValidateDeleteTarget(target, ruleRoot string) error`
  - `func (p *Policy) ValidateStandaloneFile(path string) error`
  - `func (p *Policy) ValidateExactTarget(path string) error`
  - `func (p *Policy) IsSystemPath(path string) bool`
  - `type WalkStats struct { Scanned int64; Skipped int64 }`
  - `func WalkFiles(ctx context.Context, root string, policy *Policy, exclusions []string, fn func(path string, info os.FileInfo) error) (WalkStats, error)`

- [ ] **Step 1: 写失败测试**

`internal/safety/match_test.go`：

```go
package safety

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandEnvSupportsWindowsPercentSyntax(t *testing.T) {
	t.Setenv("TRASH_TEST_DIR", `C:\Cache`)
	if got := ExpandEnv(`%TRASH_TEST_DIR%\Temp`); got != `C:\Cache\Temp` {
		t.Fatalf("ExpandEnv() = %q", got)
	}
	if got := ExpandEnv(`%TRASH_TEST_MISSING%\Temp`); got != `%TRASH_TEST_MISSING%\Temp` {
		t.Fatalf("missing variable should be preserved, got %q", got)
	}
}

func TestExpandPathExpandsEnvironment(t *testing.T) {
	t.Setenv("TRASH_TEST_DIR", `C:\Cache`)
	got, err := ExpandPath(`%TRASH_TEST_DIR%\Temp`)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Clean(`C:\Cache\Temp`)
	if got != want {
		t.Fatalf("ExpandPath() = %q, want %q", got, want)
	}
}

func TestExpandWildcardPath(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"Profile A", "Profile B"} {
		if err := os.MkdirAll(filepath.Join(root, name, "Cache"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := ExpandWildcardPath(filepath.Join(root, "*", "Cache"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 {
		t.Fatalf("got %d paths, want 2: %v", len(paths), paths)
	}
}

func TestMatchPath(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		target  string
		want    bool
	}{
		{"double star file", `**/*.tmp`, `C:/a/b.tmp`, true},
		{"double star root file", `**/*.tmp`, `b.tmp`, true},
		{"single star no separators", `*.tmp`, `a/b.tmp`, false},
		{"exclusion subtree", `**/keep/**`, `C:/x/keep/a.txt`, true},
		{"similar name not matched", `**/keep/**`, `C:/x/keeper/a.txt`, false},
		{"case insensitive windows", `c:/temp/*.tmp`, `C:\Temp\A.TMP`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchPath(tt.pattern, tt.target); got != tt.want {
				t.Fatalf("MatchPath(%q, %q) = %v, want %v", tt.pattern, tt.target, got, tt.want)
			}
		})
	}
}

func TestMatchRulePathUsesRelativeAndAbsolute(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "logs", "a.log")
	if !MatchRulePath([]string{"logs/*.log"}, root, target) {
		t.Fatal("relative pattern should match")
	}
	if !MatchRulePath([]string{filepath.Join(root, "**", "*.log")}, root, target) {
		t.Fatal("absolute pattern should match")
	}
}
```

`internal/safety/policy_test.go`：

```go
package safety

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func newTestPolicy(t *testing.T) *Policy {
	t.Helper()
	root := t.TempDir()
	t.Setenv("WINDIR", filepath.Join(root, "Windows"))
	t.Setenv("ProgramFiles", filepath.Join(root, "Program Files"))
	t.Setenv("ProgramFiles(x86)", filepath.Join(root, "Program Files (x86)"))
	t.Setenv("ProgramData", filepath.Join(root, "ProgramData"))
	t.Setenv("APPDATA", filepath.Join(root, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "AppData", "Local"))
	t.Setenv("USERPROFILE", filepath.Join(root, "User"))
	return NewPolicy()
}

func TestCustomRuleRejectsProtectedTrees(t *testing.T) {
	p := newTestPolicy(t)
	winTemp := filepath.Join(os.Getenv("WINDIR"), "Temp")
	if err := p.ValidateRuleRoot(winTemp, false); err == nil {
		t.Fatal("custom rule inside Windows must be rejected")
	}
	if err := p.ValidateRuleRoot(winTemp, true); err != nil {
		t.Fatalf("builtin rule inside Windows\\Temp should be allowed: %v", err)
	}
}

func TestCustomRuleRejectsProtectedExactButAllowsChildren(t *testing.T) {
	p := newTestPolicy(t)
	downloads := filepath.Join(os.Getenv("USERPROFILE"), "Downloads")
	if err := p.ValidateRuleRoot(downloads, false); err == nil {
		t.Fatal("Downloads itself must be rejected")
	}
	if err := p.ValidateRuleRoot(filepath.Join(downloads, "cache"), false); err != nil {
		t.Fatalf("Downloads subdirectory should be allowed: %v", err)
	}
}

func TestDriveRootRejected(t *testing.T) {
	p := newTestPolicy(t)
	if err := p.ValidateRuleRoot(`C:\`, true); err == nil {
		t.Fatal("drive root must be rejected")
	}
}

func TestNeverDeleteProtection(t *testing.T) {
	p := newTestPolicy(t)
	system32 := filepath.Join(os.Getenv("WINDIR"), "System32")
	if err := p.ValidateRuleRoot(system32, true); err == nil {
		t.Fatal("System32 must be rejected even for builtin rules")
	}
	root := t.TempDir()
	if err := p.ValidateDeleteTarget(filepath.Join(root, "a"), root); err != nil {
		t.Fatalf("normal target should pass: %v", err)
	}
	if err := p.ValidateDeleteTarget(root, root); err == nil {
		t.Fatal("rule root itself must be rejected")
	}
	if err := p.ValidateDeleteTarget(filepath.Join(t.TempDir(), "outside"), root); err == nil {
		t.Fatal("target outside root must be rejected")
	}
}

func TestValidateStandaloneFileRejectsSystemPath(t *testing.T) {
	p := newTestPolicy(t)
	systemFile := filepath.Join(os.Getenv("WINDIR"), "Temp", "x.txt")
	if err := p.ValidateStandaloneFile(systemFile); err == nil {
		t.Fatal("file under Windows must be rejected")
	}
	userFile := filepath.Join(t.TempDir(), "movie.mp4")
	if err := os.WriteFile(userFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := p.ValidateStandaloneFile(userFile); err != nil {
		t.Fatalf("user file should be allowed: %v", err)
	}
}

func TestValidateExactTargetAllowsTrustedSystemFile(t *testing.T) {
	p := newTestPolicy(t)
	dump := filepath.Join(os.Getenv("WINDIR"), "MEMORY.DMP")
	if err := p.ValidateExactTarget(dump); err != nil {
		t.Fatalf("trusted system file should be allowed: %v", err)
	}
	blocked := filepath.Join(os.Getenv("WINDIR"), "System32", "config")
	if err := p.ValidateExactTarget(blocked); err == nil {
		t.Fatal("never-delete path must be rejected")
	}
}

func TestJunctionIsDetectedAndRejected(t *testing.T) {
	p := newTestPolicy(t)
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}
	isReparse, err := IsReparsePoint(link)
	if err != nil || !isReparse {
		t.Fatalf("junction not detected: reparse=%v err=%v", isReparse, err)
	}
	if err := p.ValidateRuleRoot(link, false); err == nil {
		t.Fatal("junction root must be rejected")
	}
}
```

`internal/safety/walk_test.go`：

```go
package safety

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestWalkFilesSkipsExclusions(t *testing.T) {
	p := newTestPolicy(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "keep"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"a.txt", "keep/b.txt"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	stats, err := WalkFiles(context.Background(), root, p, []string{filepath.Join(root, "keep")}, func(path string, info os.FileInfo) error {
		seen = append(seen, filepath.Base(path))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Scanned != 1 || len(seen) != 1 || seen[0] != "a.txt" {
		t.Fatalf("unexpected walk result: stats=%+v seen=%v", stats, seen)
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test ./internal/safety -v
```

Expected: FAIL，编译错误 `undefined: ExpandPath` 等。

- [ ] **Step 3: 实现路径匹配**

`internal/safety/match.go`：

```go
package safety

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

var windowsEnvPattern = regexp.MustCompile(`%([^%]+)%`)

func ExpandEnv(value string) string {
	return windowsEnvPattern.ReplaceAllStringFunc(value, func(token string) string {
		name := token[1 : len(token)-1]
		if resolved, ok := os.LookupEnv(name); ok {
			return resolved
		}
		return token
	})
}

func ExpandPath(pattern string) (string, error) {
	expanded := ExpandEnv(pattern)
	if strings.TrimSpace(expanded) == "" {
		return "", fmt.Errorf("路径为空")
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

func ExpandWildcardPath(pattern string) ([]string, error) {
	if !strings.ContainsAny(pattern, "*?") {
		p, err := ExpandPath(pattern)
		if err != nil {
			return nil, err
		}
		return []string{p}, nil
	}
	abs, err := ExpandPath(pattern)
	if err != nil {
		return nil, err
	}
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs, vol)
	rest = strings.TrimPrefix(rest, string(filepath.Separator))
	segments := strings.Split(rest, string(filepath.Separator))
	current := []string{vol + string(filepath.Separator)}
	for _, segment := range segments {
		if segment == "" {
			continue
		}
		if !strings.ContainsAny(segment, "*?") {
			for i := range current {
				current[i] = filepath.Join(current[i], segment)
			}
			continue
		}
		var next []string
		for _, base := range current {
			entries, err := os.ReadDir(base)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if MatchSegment(segment, entry.Name()) {
					next = append(next, filepath.Join(base, entry.Name()))
				}
			}
		}
		current = next
	}
	return current, nil
}

func normalizeMatch(s string) string {
	s = filepath.ToSlash(s)
	if runtime.GOOS == "windows" {
		s = strings.ToLower(s)
	}
	return s
}

func MatchSegment(pattern, name string) bool {
	ok, err := path.Match(normalizeMatch(pattern), normalizeMatch(name))
	return err == nil && ok
}

func globToRegexp(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); i++ {
		switch glob[i] {
		case '*':
			if i+1 < len(glob) && glob[i+1] == '*' {
				b.WriteString(".*")
				i++
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(glob[i])))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

var globCache sync.Map

func globToRegexpCached(glob string) (*regexp.Regexp, error) {
	if cached, ok := globCache.Load(glob); ok {
		return cached.(*regexp.Regexp), nil
	}
	compiled, err := globToRegexp(glob)
	if err != nil {
		return nil, err
	}
	globCache.Store(glob, compiled)
	return compiled, nil
}

func MatchPath(pattern, target string) bool {
	pat := normalizeMatch(pattern)
	tgt := normalizeMatch(target)
	if pat == "" {
		return false
	}
	if re, err := globToRegexpCached(pat); err == nil && re.MatchString(tgt) {
		return true
	}
	if strings.HasPrefix(pat, "**/") {
		if re, err := globToRegexpCached(strings.TrimPrefix(pat, "**/")); err == nil && re.MatchString(tgt) {
			return true
		}
	}
	if strings.HasSuffix(pat, "/**") {
		prefix := strings.TrimSuffix(pat, "/**")
		if tgt == prefix || strings.HasPrefix(tgt, prefix+"/") {
			return true
		}
	}
	return false
}

func MatchAny(patterns []string, target string) bool {
	for _, pattern := range patterns {
		if MatchPath(ExpandEnv(pattern), target) {
			return true
		}
	}
	return false
}

func MatchRulePath(patterns []string, root, target string) bool {
	if len(patterns) == 0 {
		return false
	}
	rel, relErr := filepath.Rel(root, target)
	relSlash := ""
	if relErr == nil {
		relSlash = filepath.ToSlash(rel)
	}
	absSlash := filepath.ToSlash(target)
	for _, pattern := range patterns {
		expanded := ExpandEnv(pattern)
		if expanded == "" {
			continue
		}
		if relSlash != "" && MatchPath(expanded, relSlash) {
			return true
		}
		if MatchPath(expanded, absSlash) {
			return true
		}
	}
	return false
}
```

`internal/safety/policy_windows.go`：

```go
//go:build windows

package safety

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func IsReparsePoint(path string) (bool, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return false, err
	}
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0, nil
}

func logicalDriveRoots() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) != 0 {
			out = append(out, fmt.Sprintf("%c:\\", 'A'+i))
		}
	}
	return out
}
```

`internal/safety/policy.go`：

```go
package safety

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Policy struct {
	protectedExact []string
	protectedTrees []string
	neverDelete    []string
	systemRoots    []string
}

func NewPolicy() *Policy {
	p := &Policy{}
	add := func(dst *[]string, raw string) {
		if strings.TrimSpace(raw) == "" {
			return
		}
		expanded, err := ExpandPath(raw)
		if err != nil {
			return
		}
		*dst = append(*dst, expanded)
	}

	win := os.Getenv("WINDIR")
	add(&p.protectedTrees, win)
	add(&p.protectedTrees, os.Getenv("ProgramFiles"))
	add(&p.protectedTrees, os.Getenv("ProgramFiles(x86)"))
	add(&p.protectedTrees, os.Getenv("ProgramData"))
	add(&p.systemRoots, win)
	add(&p.systemRoots, os.Getenv("ProgramFiles"))
	add(&p.systemRoots, os.Getenv("ProgramFiles(x86)"))
	add(&p.systemRoots, os.Getenv("ProgramData"))

	home, _ := os.UserHomeDir()
	add(&p.protectedExact, home)
	for _, sub := range []string{"Desktop", "Documents", "Downloads", "Pictures", "Videos", "Music"} {
		add(&p.protectedExact, filepath.Join(home, sub))
	}
	add(&p.protectedExact, os.Getenv("APPDATA"))
	add(&p.protectedExact, os.Getenv("LOCALAPPDATA"))

	for _, drive := range logicalDriveRoots() {
		add(&p.protectedExact, drive)
		add(&p.systemRoots, filepath.Join(drive, "$Recycle.Bin"))
		add(&p.systemRoots, filepath.Join(drive, "System Volume Information"))
	}

	for _, sub := range []string{"System32", "SysWOW64", "WinSxS", `System32\config`, `System32\drivers`, "Fonts", "assembly"} {
		add(&p.neverDelete, filepath.Join(win, sub))
	}
	sysDrive := os.Getenv("SystemDrive")
	if sysDrive == "" {
		sysDrive = "C:"
	}
	for _, name := range []string{"pagefile.sys", "hiberfil.sys", "swapfile.sys", "bootmgr", "BOOTNXT"} {
		add(&p.neverDelete, sysDrive+`\`+name)
	}
	return p
}

func CanonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func isUnder(parent, child string) bool {
	rel, err := filepath.Rel(strings.ToLower(parent), strings.ToLower(child))
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func isDriveRoot(path string) bool {
	vol := filepath.VolumeName(path)
	if vol == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(path), filepath.Clean(vol+`\`))
}

func (p *Policy) validateNeverDelete(path string) error {
	for _, never := range p.neverDelete {
		if samePath(path, never) || isUnder(never, path) || isUnder(path, never) {
			return fmt.Errorf("路径 %q 属于系统保护范围", path)
		}
	}
	return nil
}

func (p *Policy) ValidateRuleRoot(root string, builtin bool) error {
	canonical, err := CanonicalPath(root)
	if err != nil {
		return err
	}
	if isDriveRoot(canonical) {
		return errors.New("不允许使用驱动器根目录作为清理根目录")
	}
	if err := p.validateNeverDelete(canonical); err != nil {
		return err
	}
	if !builtin {
		for _, tree := range p.protectedTrees {
			if samePath(canonical, tree) || isUnder(tree, canonical) {
				return fmt.Errorf("自定义规则不能位于受保护目录 %q 内", root)
			}
		}
		for _, exact := range p.protectedExact {
			if samePath(canonical, exact) {
				return fmt.Errorf("不允许清理受保护目录 %q", root)
			}
		}
	}
	if reparse, err := IsReparsePoint(canonical); err == nil && reparse {
		return fmt.Errorf("路径 %q 是重解析点/符号链接", root)
	}
	return nil
}

func (p *Policy) ValidateDeleteTarget(target, ruleRoot string) error {
	canonical, err := CanonicalPath(target)
	if err != nil {
		return err
	}
	root, err := CanonicalPath(ruleRoot)
	if err != nil {
		return err
	}
	if samePath(canonical, root) {
		return errors.New("不允许删除规则根目录本身")
	}
	if !isUnder(root, canonical) {
		return fmt.Errorf("目标 %q 不在规则根目录内", target)
	}
	if err := p.validateNeverDelete(canonical); err != nil {
		return err
	}
	if reparse, err := IsReparsePoint(canonical); err == nil && reparse {
		return errors.New("跳过重解析点/符号链接")
	}
	return nil
}

func (p *Policy) ValidateStandaloneFile(path string) error {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return err
	}
	if isDriveRoot(canonical) {
		return errors.New("无效的文件路径")
	}
	for _, tree := range p.protectedTrees {
		if samePath(canonical, tree) || isUnder(tree, canonical) {
			return fmt.Errorf("不允许删除受保护目录 %q 中的文件", tree)
		}
	}
	if err := p.validateNeverDelete(canonical); err != nil {
		return err
	}
	info, err := os.Lstat(canonical)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("目标是目录，不能通过文件删除接口删除")
	}
	if reparse, err := IsReparsePoint(canonical); err == nil && reparse {
		return errors.New("跳过重解析点/符号链接")
	}
	return nil
}

func (p *Policy) ValidateExactTarget(path string) error {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return err
	}
	if isDriveRoot(canonical) {
		return errors.New("无效的文件路径")
	}
	if err := p.validateNeverDelete(canonical); err != nil {
		return err
	}
	if reparse, err := IsReparsePoint(canonical); err == nil && reparse {
		return errors.New("跳过重解析点/符号链接")
	}
	return nil
}

func (p *Policy) IsSystemPath(path string) bool {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return false
	}
	for _, root := range p.systemRoots {
		if samePath(canonical, root) || isUnder(root, canonical) {
			return true
		}
	}
	return false
}
```

`internal/safety/walk.go`：

```go
package safety

import (
	"context"
	"os"
	"path/filepath"
)

type WalkStats struct {
	Scanned int64
	Skipped int64
}

func WalkFiles(ctx context.Context, root string, policy *Policy, exclusions []string, fn func(path string, info os.FileInfo) error) (WalkStats, error) {
	var stats WalkStats
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if walkErr != nil {
			stats.Skipped++
			return nil
		}
		if path == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if reparse, _ := IsReparsePoint(path); reparse {
				stats.Skipped++
				return filepath.SkipDir
			}
			if policy.IsSystemPath(path) || MatchAny(exclusions, path) {
				return filepath.SkipDir
			}
			return nil
		}
		if policy.IsSystemPath(path) || MatchAny(exclusions, path) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			stats.Skipped++
			return nil
		}
		stats.Scanned++
		return fn(path, info)
	})
	if ctx.Err() != nil {
		return stats, ctx.Err()
	}
	return stats, err
}
```

- [ ] **Step 4: 运行测试，确认通过**

```bash
go get golang.org/x/sys@v0.30.0
go mod tidy
go test ./internal/safety -v
```

Expected: 全部 PASS。若 `mklink /J` 在环境不允许，Junction 测试自动 skip，其余必须通过。

- [ ] **Step 5: 提交**

```bash
git add internal/safety go.mod go.sum
git commit -m "feat: 路径安全策略、通配符匹配与安全遍历

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 5: 规则模型、加载与配置合并

**Files:**
- Create: `internal/cleaner/models.go`, `internal/cleaner/rules.go`
- Test: `internal/cleaner/rules_test.go`

**Interfaces:**
- Consumes: `config.Config`, `config.CustomRule`, `safety.ExpandWildcardPath`, `safety.MatchRulePath`
- Produces:
  - `type Rule struct { ID, Category, Name, Description string; Action RuleAction; Paths, Include, Exclude []string; DeleteMode DeleteMode; RequiresAdmin bool; Risk RiskLevel; EnabledByDefault, Builtin, Enabled bool }`
  - `type Entry struct { Path, Name string; Bytes, Files int64; IsDir bool }`
  - `type RuleResult struct { RuleID, Category, Name, Description string; Action RuleAction; Risk RiskLevel; RequiresAdmin, RuleEnabled, Available bool; UnavailableReason string; Bytes, Files, Skipped int64; Entries []Entry; Errors []string }`
  - `type CategoryResult struct { ID, Name string; Bytes, Files int64; Rules []RuleResult }`
  - `type ScanResult struct { TaskID string; Categories []CategoryResult; TotalBytes, TotalFiles int64; AdminRequired bool; Warnings []string; Errors []string; Canceled bool; DurationMS int64 }`
  - `type Progress struct { TaskID, Category, RuleID string; ScannedFiles, ScannedBytes int64; CurrentPath string }`
  - `type ScanOptions struct { Categories []string; IsAdmin bool; Exclusions []string }`
  - `type SkippedItem struct { Path, Reason string; Bytes int64 }`
  - `type CleanReport struct { TaskID string; FreedBytes, DeletedFiles, DeletedEntries, SkippedCount int64; Skipped []SkippedItem; Errors []string; Canceled bool; DurationMS int64 }`
  - `type CleanOptions struct { IsAdmin bool; Exclusions []string }`
  - `type RecycleBinInfo struct { Bytes, Items int64 }`
  - `var CategoryNames map[string]string`, `var CategoryOrder []string`
  - `func LoadBuiltinRules(fsys fs.FS) ([]Rule, error)`
  - `func ApplyConfig(builtin []Rule, cfg config.Config) ([]Rule, error)`
  - `func ExpandRulePaths(rule Rule) ([]string, error)`
  - `func (r Rule) ValidateBasic() error`

- [ ] **Step 1: 写失败测试**

`internal/cleaner/rules_test.go`：

```go
package cleaner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"trashcleanup/internal/config"
)

const validRulesJSON = `{
  "rules": [
    {
      "id": "system.temp",
      "category": "system",
      "name": "临时文件",
      "description": "测试规则",
      "action": "delete",
      "paths": ["%TEMP%"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    }
  ]
}`

func ruleFS() fstest.MapFS {
	return fstest.MapFS{
		"rules/system.json":  &fstest.MapFile{Data: []byte(validRulesJSON)},
		"rules/browser.json": &fstest.MapFile{Data: []byte(`{"rules":[]}`)},
		"rules/app.json":     &fstest.MapFile{Data: []byte(`{"rules":[]}`)},
	}
}

func TestLoadBuiltinRules(t *testing.T) {
	rules, err := LoadBuiltinRules(ruleFS())
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 1 || rules[0].ID != "system.temp" || !rules[0].Builtin || !rules[0].Enabled {
		t.Fatalf("unexpected rules: %+v", rules)
	}
}

func TestLoadBuiltinRulesRejectsDuplicateIDs(t *testing.T) {
	fsys := ruleFS()
	fsys["rules/app.json"] = &fstest.MapFile{Data: []byte(validRulesJSON)}
	if _, err := LoadBuiltinRules(fsys); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("expected duplicate error, got %v", err)
	}
}

func TestLoadBuiltinRulesRejectsInvalidCategory(t *testing.T) {
	fsys := ruleFS()
	fsys["rules/system.json"] = &fstest.MapFile{Data: []byte(`{"rules":[{"id":"x","category":"nope","name":"x","action":"delete","paths":["%TEMP%"],"deleteMode":"contents","risk":"low"}]}`)}
	if _, err := LoadBuiltinRules(fsys); err == nil {
		t.Fatal("expected invalid category error")
	}
}

func TestApplyConfigDisablesRulesAndAddsCustom(t *testing.T) {
	builtin := []Rule{
		{ID: "system.temp", Category: "system", Name: "a", Action: ActionDelete, Paths: []string{`C:\Temp`}, DeleteMode: DeleteContents, Risk: RiskLow, EnabledByDefault: true},
		{ID: "system.logs", Category: "system", Name: "b", Action: ActionDelete, Paths: []string{`C:\Logs`}, DeleteMode: DeleteContents, Risk: RiskMedium, EnabledByDefault: true},
	}
	cfg := config.Config{
		DisabledRules: []string{"system.logs"},
		CustomRules: []config.CustomRule{{
			ID: "user.1", Name: "自定义", Paths: []string{`D:\Cache`}, Enabled: true,
		}},
	}
	rules, err := ApplyConfig(builtin, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 3 {
		t.Fatalf("got %d rules, want 3", len(rules))
	}
	if !rules[0].Enabled || rules[1].Enabled {
		t.Fatalf("disabled rules not applied: %+v", rules)
	}
	custom := rules[2]
	if custom.Builtin || custom.Category != "app" || custom.DeleteMode != DeleteContents || custom.Risk != RiskMedium {
		t.Fatalf("custom rule not normalized: %+v", custom)
	}
}

func TestApplyConfigExplicitlyEnablesDefaultOffRule(t *testing.T) {
	builtin := []Rule{{
		ID: "system.logs", Category: "system", Name: "日志",
		Action: ActionDelete, Paths: []string{`C:\Logs`},
		DeleteMode: DeleteContents, Risk: RiskMedium, EnabledByDefault: false,
	}}
	rules, err := ApplyConfig(builtin, config.Config{EnabledRules: []string{"system.logs"}})
	if err != nil {
		t.Fatal(err)
	}
	if !rules[0].Enabled {
		t.Fatal("default-off rule should be enabled by explicit override")
	}
}

func TestExpandRulePathsExpandsEnvAndWildcard(t *testing.T) {
	base := t.TempDir()
	t.Setenv("TRASH_TEST_PROFILES", filepath.Join(base, "profiles"))
	for _, name := range []string{"A", "B"} {
		if err := os.MkdirAll(filepath.Join(base, "profiles", name, "Cache"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	rule := Rule{
		Paths: []string{filepath.Join("%TRASH_TEST_PROFILES%", "*", "Cache")},
	}
	paths, err := ExpandRulePaths(rule)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 {
		t.Fatalf("got %d paths, want 2: %v", len(paths), paths)
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test ./internal/cleaner -run TestLoad -v
```

Expected: FAIL，编译错误 `undefined: LoadBuiltinRules`。

- [ ] **Step 3: 实现模型**

`internal/cleaner/models.go`：

```go
package cleaner

type RiskLevel string

const (
	RiskLow    RiskLevel = "low"
	RiskMedium RiskLevel = "medium"
	RiskHigh   RiskLevel = "high"
)

type RuleAction string

const (
	ActionDelete         RuleAction = "delete"
	ActionEmptyRecycleBin RuleAction = "emptyRecycleBin"
)

type DeleteMode string

const (
	DeleteContents DeleteMode = "contents"
	DeleteFiles    DeleteMode = "files"
)

var CategoryOrder = []string{"system", "browser", "app"}

var CategoryNames = map[string]string{
	"system":  "系统垃圾",
	"browser": "浏览器缓存",
	"app":     "应用缓存",
}

type Rule struct {
	ID               string     `json:"id"`
	Category         string     `json:"category"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	Action           RuleAction `json:"action"`
	Paths            []string   `json:"paths"`
	Include          []string   `json:"include"`
	Exclude          []string   `json:"exclude"`
	DeleteMode       DeleteMode `json:"deleteMode"`
	RequiresAdmin    bool       `json:"requiresAdmin"`
	Risk             RiskLevel  `json:"risk"`
	EnabledByDefault bool       `json:"enabledByDefault"`
	Builtin          bool       `json:"builtin"`
	Enabled          bool       `json:"enabled"`
}

type Entry struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Files int64  `json:"files"`
	IsDir bool   `json:"isDir"`
}

type RuleResult struct {
	RuleID            string     `json:"ruleId"`
	Category          string     `json:"category"`
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	Action            RuleAction `json:"action"`
	Risk              RiskLevel  `json:"risk"`
	RequiresAdmin     bool       `json:"requiresAdmin"`
	RuleEnabled       bool      `json:"ruleEnabled"`
	Available         bool      `json:"available"`
	UnavailableReason string    `json:"unavailableReason"`
	Bytes             int64     `json:"bytes"`
	Files             int64     `json:"files"`
	Skipped           int64     `json:"skipped"`
	Entries           []Entry   `json:"entries"`
	Errors            []string  `json:"errors"`
}

type CategoryResult struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Bytes int64        `json:"bytes"`
	Files int64        `json:"files"`
	Rules []RuleResult `json:"rules"`
}

type ScanResult struct {
	TaskID        string           `json:"taskId"`
	Categories    []CategoryResult `json:"categories"`
	TotalBytes    int64            `json:"totalBytes"`
	TotalFiles    int64            `json:"totalFiles"`
	AdminRequired bool             `json:"adminRequired"`
	Warnings      []string         `json:"warnings"`
	Errors        []string         `json:"errors"`
	Canceled      bool             `json:"canceled"`
	DurationMS    int64            `json:"durationMs"`
}

type Progress struct {
	TaskID       string `json:"taskId"`
	Category     string `json:"category"`
	RuleID       string `json:"ruleId"`
	ScannedFiles int64  `json:"scannedFiles"`
	ScannedBytes int64  `json:"scannedBytes"`
	CurrentPath  string `json:"currentPath"`
}

type ScanOptions struct {
	Categories []string
	IsAdmin    bool
	Exclusions []string
}

type SkippedItem struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Bytes  int64  `json:"bytes"`
}

type CleanReport struct {
	TaskID         string        `json:"taskId"`
	FreedBytes     int64         `json:"freedBytes"`
	DeletedFiles   int64         `json:"deletedFiles"`
	DeletedEntries int64         `json:"deletedEntries"`
	SkippedCount   int64         `json:"skippedCount"`
	Skipped        []SkippedItem `json:"skipped"`
	Errors         []string      `json:"errors"`
	Canceled       bool          `json:"canceled"`
	DurationMS     int64         `json:"durationMs"`
}

type CleanOptions struct {
	IsAdmin    bool
	Exclusions []string
}

type RecycleBinInfo struct {
	Bytes int64 `json:"bytes"`
	Items int64 `json:"items"`
}

const (
	maxReportErrors  = 20
	maxSkippedDetail = 200
)

func appendError(errors []string, err error) []string {
	if err == nil || len(errors) >= maxReportErrors {
		return errors
	}
	return append(errors, err.Error())
}

func appendSkipped(report *CleanReport, path, reason string, bytes int64) {
	report.SkippedCount++
	if len(report.Skipped) < maxSkippedDetail {
		report.Skipped = append(report.Skipped, SkippedItem{Path: path, Reason: reason, Bytes: bytes})
	}
}
```

- [ ] **Step 4: 实现规则加载与合并**

`internal/cleaner/rules.go`：

```go
package cleaner

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"trashcleanup/internal/config"
	"trashcleanup/internal/safety"
)

type rulesFile struct {
	Rules []Rule `json:"rules"`
}

func LoadBuiltinRules(fsys fs.FS) ([]Rule, error) {
	files := []string{"rules/system.json", "rules/browser.json", "rules/app.json"}
	var out []Rule
	seen := map[string]bool{}
	for _, name := range files {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("读取 %s: %w", name, err)
		}
		var parsed rulesFile
		if err := json.Unmarshal(data, &parsed); err != nil {
			return nil, fmt.Errorf("解析 %s: %w", name, err)
		}
		for _, rule := range parsed.Rules {
			rule.Builtin = true
			rule.Enabled = rule.EnabledByDefault
			if err := rule.ValidateBasic(); err != nil {
				return nil, fmt.Errorf("%s 规则 %q: %w", name, rule.ID, err)
			}
			if seen[rule.ID] {
				return nil, fmt.Errorf("重复规则 ID: %s", rule.ID)
			}
			seen[rule.ID] = true
			out = append(out, rule)
		}
	}
	return out, nil
}

func (r Rule) ValidateBasic() error {
	if strings.TrimSpace(r.ID) == "" {
		return fmt.Errorf("规则 ID 不能为空")
	}
	if _, ok := CategoryNames[r.Category]; !ok {
		return fmt.Errorf("未知分类 %q", r.Category)
	}
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("规则名称不能为空")
	}
	switch r.Action {
	case ActionDelete:
		if len(r.Paths) == 0 {
			return fmt.Errorf("清理规则必须至少配置一个路径")
		}
		if r.DeleteMode != DeleteContents && r.DeleteMode != DeleteFiles {
			return fmt.Errorf("未知删除模式 %q", r.DeleteMode)
		}
	case ActionEmptyRecycleBin:
		// 回收站规则不使用路径与删除模式。
	default:
		return fmt.Errorf("未知动作 %q", r.Action)
	}
	switch r.Risk {
	case RiskLow, RiskMedium, RiskHigh:
	default:
		return fmt.Errorf("未知风险等级 %q", r.Risk)
	}
	return nil
}

func ApplyConfig(builtin []Rule, cfg config.Config) ([]Rule, error) {
	disabled := map[string]bool{}
	for _, id := range cfg.DisabledRules {
		disabled[id] = true
	}
	enabledOverrides := map[string]bool{}
	for _, id := range cfg.EnabledRules {
		enabledOverrides[id] = true
	}
	out := make([]Rule, 0, len(builtin)+len(cfg.CustomRules))
	seen := map[string]bool{}
	for _, rule := range builtin {
		rule.Builtin = true
		rule.Enabled = !disabled[rule.ID] && (rule.EnabledByDefault || enabledOverrides[rule.ID])
		out = append(out, rule)
		seen[rule.ID] = true
	}
	for _, custom := range cfg.CustomRules {
		rule, err := CustomRuleToRule(custom)
		if err != nil {
			return nil, err
		}
		if seen[rule.ID] {
			return nil, fmt.Errorf("重复规则 ID: %s", rule.ID)
		}
		seen[rule.ID] = true
		out = append(out, rule)
	}
	return out, nil
}

func CustomRuleToRule(custom config.CustomRule) (Rule, error) {
	rule := Rule{
		ID:               strings.TrimSpace(custom.ID),
		Category:         "app",
		Name:             strings.TrimSpace(custom.Name),
		Description:      "用户自定义清理目录",
		Action:           ActionDelete,
		Paths:            custom.Paths,
		Include:          custom.Include,
		Exclude:          custom.Exclude,
		DeleteMode:       DeleteMode(custom.DeleteMode),
		Risk:             RiskLevel(custom.Risk),
		EnabledByDefault: custom.Enabled,
		Builtin:          false,
		Enabled:          custom.Enabled,
	}
	if rule.DeleteMode == "" {
		rule.DeleteMode = DeleteContents
	}
	if rule.Risk == "" {
		rule.Risk = RiskMedium
	}
	if len(rule.Include) == 0 {
		rule.Include = []string{"**/*"}
	}
	if rule.Exclude == nil {
		rule.Exclude = []string{}
	}
	if !strings.HasPrefix(rule.ID, "user.") {
		return Rule{}, fmt.Errorf("自定义规则 ID 必须以 user. 开头: %q", rule.ID)
	}
	if err := rule.ValidateBasic(); err != nil {
		return Rule{}, fmt.Errorf("自定义规则 %q: %w", rule.Name, err)
	}
	return rule, nil
}

func ExpandRulePaths(rule Rule) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, pattern := range rule.Paths {
		expanded, err := safety.ExpandWildcardPath(pattern)
		if err != nil {
			return nil, fmt.Errorf("展开路径 %q: %w", pattern, err)
		}
		for _, path := range expanded {
			key := strings.ToLower(filepath.Clean(path))
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, path)
		}
	}
	return out, nil
}

func matchesRuleFile(rule Rule, root, target string) bool {
	if rule.DeleteMode == DeleteContents {
		return true
	}
	if len(rule.Include) == 0 {
		return true
	}
	if root == "" {
		base := filepath.Base(target)
		return safety.MatchAny(rule.Include, filepath.ToSlash(target)) || safety.MatchAny(rule.Include, base)
	}
	return safety.MatchRulePath(rule.Include, root, target)
}
```

- [ ] **Step 5: 运行测试，确认通过**

```bash
go test ./internal/cleaner -v
```

Expected: 全部 PASS。

- [ ] **Step 6: 提交**

```bash
git add internal/cleaner
git commit -m "feat: 清理规则模型、加载与配置合并

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 6: 垃圾扫描器与回收站查询

**Files:**
- Create: `internal/cleaner/scanner.go`, `internal/cleaner/recyclebin_windows.go`, `internal/cleaner/testhelpers_test.go`
- Test: `internal/cleaner/scanner_test.go`

**Interfaces:**
- Consumes: `Rule`, `ScanOptions`, `Progress`, `ScanResult`（Task 5）；`safety.Policy`、`safety.IsReparsePoint`、`safety.MatchAny`、`safety.MatchRulePath`
- Produces:
  - `type Scanner struct{...}`
  - `func NewScanner(policy *safety.Policy) *Scanner`
  - `func (s *Scanner) Scan(ctx context.Context, rules []Rule, opts ScanOptions, onProgress func(Progress)) (ScanResult, error)`
  - `func QueryRecycleBin() (RecycleBinInfo, error)`

- [ ] **Step 1: 写失败测试**

`internal/cleaner/testhelpers_test.go`：

```go
package cleaner

import (
	"os"
	"path/filepath"
	"testing"

	"trashcleanup/internal/safety"
)

func newCleanerTestPolicy(t *testing.T) *safety.Policy {
	t.Helper()
	root := t.TempDir()
	t.Setenv("WINDIR", filepath.Join(root, "Windows"))
	t.Setenv("ProgramFiles", filepath.Join(root, "Program Files"))
	t.Setenv("ProgramFiles(x86)", filepath.Join(root, "Program Files (x86)"))
	t.Setenv("ProgramData", filepath.Join(root, "ProgramData"))
	t.Setenv("APPDATA", filepath.Join(root, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "AppData", "Local"))
	t.Setenv("USERPROFILE", filepath.Join(root, "User"))
	return safety.NewPolicy()
}

func writeTestFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, size)
	for i := range data {
		data[i] = 'x'
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
```

`internal/cleaner/scanner_test.go`：

```go
package cleaner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func directoryRule(root string) Rule {
	return Rule{
		ID: "test.rule", Category: "system", Name: "测试", Description: "测试规则",
		Action: ActionDelete, Paths: []string{root}, Include: []string{"**/*"},
		Exclude: []string{}, DeleteMode: DeleteContents, Risk: RiskLow, Enabled: true,
	}
}

func TestScanAggregatesSizes(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "sub", "b.tmp"), 200)

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{directoryRule(root)}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 300 || result.TotalFiles != 2 {
		t.Fatalf("total = %d bytes / %d files, want 300 / 2", result.TotalBytes, result.TotalFiles)
	}
	if len(result.Categories) != 1 || result.Categories[0].ID != "system" {
		t.Fatalf("unexpected categories: %+v", result.Categories)
	}
	rr := result.Categories[0].Rules[0]
	if !rr.Available || rr.Bytes != 300 || rr.Files != 2 {
		t.Fatalf("unexpected rule result: %+v", rr)
	}
	if len(rr.Entries) != 1 || rr.Entries[0].Path != root {
		t.Fatalf("unexpected entries: %+v", rr.Entries)
	}
}

func TestScanAppliesRuleExclusions(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "keep", "secret.tmp"), 500)
	rule := directoryRule(root)
	rule.Exclude = []string{"**/keep/**"}

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 100 || result.TotalFiles != 1 {
		t.Fatalf("exclusions not applied: %d bytes / %d files", result.TotalBytes, result.TotalFiles)
	}
}

func TestScanFileModeInclude(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "b.txt"), 200)
	rule := directoryRule(root)
	rule.DeleteMode = DeleteFiles
	rule.Include = []string{"*.tmp"}

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 100 || result.TotalFiles != 1 {
		t.Fatalf("include filter not applied: %d bytes / %d files", result.TotalBytes, result.TotalFiles)
	}
}

func TestScanSkipsJunction(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(outside, "outside.tmp"), 900)
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{directoryRule(root)}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 100 {
		t.Fatalf("junction target was counted: %d bytes", result.TotalBytes)
	}
}

func TestScanMarksAdminRuleUnavailable(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	rule := directoryRule(t.TempDir())
	rule.RequiresAdmin = true

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{IsAdmin: false}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rr := result.Categories[0].Rules[0]
	if rr.Available || rr.UnavailableReason != "requires_admin" {
		t.Fatalf("admin rule should be unavailable: %+v", rr)
	}
}

func TestScanRecycleBinUsesInjectedQuery(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	rule := Rule{
		ID: "system.recyclebin", Category: "system", Name: "回收站",
		Action: ActionEmptyRecycleBin, Risk: RiskLow, Enabled: true,
	}
	scanner := NewScanner(policy)
	scanner.recycleInfo = func() (RecycleBinInfo, error) {
		return RecycleBinInfo{Bytes: 4096, Items: 3}, nil
	}
	result, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rr := result.Categories[0].Rules[0]
	if rr.Bytes != 4096 || rr.Files != 3 || len(rr.Entries) != 1 {
		t.Fatalf("unexpected recycle bin result: %+v", rr)
	}
}

func TestScanReportsCancellation(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	scanner := NewScanner(policy)
	result, err := scanner.Scan(ctx, []Rule{directoryRule(t.TempDir())}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Canceled {
		t.Fatal("expected canceled result")
	}
}

func TestScanReportsProgress(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	var got chan Progress = make(chan Progress, 10)
	scanner := NewScanner(policy)
	_, err := scanner.Scan(context.Background(), []Rule{directoryRule(root)}, ScanOptions{}, func(p Progress) {
		select {
		case got <- p:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-got:
		if p.RuleID != "test.rule" {
			t.Fatalf("unexpected progress: %+v", p)
		}
	default:
		t.Fatal("no progress callback")
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test ./internal/cleaner -run TestScan -v
```

Expected: FAIL，编译错误 `undefined: NewScanner`。

- [ ] **Step 3: 实现回收站查询**

`internal/cleaner/recyclebin_windows.go`：

```go
package cleaner

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

type shQueryRBInfo struct {
	CbSize      uint32
	I64Size     int64
	I64NumItems int64
}

var (
	shell32DLL             = windows.NewLazySystemDLL("shell32.dll")
	procSHQueryRecycleBinW = shell32DLL.NewProc("SHQueryRecycleBinW")
)

func QueryRecycleBin() (RecycleBinInfo, error) {
	info := shQueryRBInfo{CbSize: uint32(unsafe.Sizeof(shQueryRBInfo{}))}
	result, _, _ := procSHQueryRecycleBinW.Call(0, uintptr(unsafe.Pointer(&info)))
	if result != 0 {
		return RecycleBinInfo{}, fmt.Errorf("查询回收站失败（HRESULT 0x%x）", uint32(result))
	}
	return RecycleBinInfo{Bytes: info.I64Size, Items: info.I64NumItems}, nil
}
```

- [ ] **Step 4: 实现扫描器**

`internal/cleaner/scanner.go`：

```go
package cleaner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"trashcleanup/internal/safety"
)

type Scanner struct {
	policy      *safety.Policy
	recycleInfo func() (RecycleBinInfo, error)
}

func NewScanner(policy *safety.Policy) *Scanner {
	return &Scanner{policy: policy, recycleInfo: QueryRecycleBin}
}

func (s *Scanner) Scan(ctx context.Context, rules []Rule, opts ScanOptions, onProgress func(Progress)) (ScanResult, error) {
	start := time.Now()
	result := ScanResult{Categories: []CategoryResult{}, Errors: []string{}}
	selected := map[string]bool{}
	if len(opts.Categories) == 0 {
		for _, category := range CategoryOrder {
			selected[category] = true
		}
	} else {
		for _, category := range opts.Categories {
			selected[category] = true
		}
	}

	var indexes []int
	for i, rule := range rules {
		if selected[rule.Category] {
			indexes = append(indexes, i)
		}
	}

	results := make([]RuleResult, len(rules))
	done := make([]bool, len(rules))
	type job struct{ index int }
	jobs := make(chan job)
	var wg sync.WaitGroup

	var progressMu sync.Mutex
	emit := func(p Progress) {
		if onProgress == nil {
			return
		}
		progressMu.Lock()
		defer progressMu.Unlock()
		onProgress(p)
	}

	workers := 4
	if len(indexes) < workers {
		workers = len(indexes)
	}
	if workers == 0 {
		workers = 1
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				results[j.index] = s.safeScanRule(ctx, rules[j.index], opts, emit)
				done[j.index] = true
			}
		}()
	}

feed:
	for _, index := range indexes {
		select {
		case jobs <- job{index: index}:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	result.Canceled = ctx.Err() != nil
	for _, category := range CategoryOrder {
		if !selected[category] {
			continue
		}
		cr := CategoryResult{ID: category, Name: CategoryNames[category], Rules: []RuleResult{}}
		for i, rule := range rules {
			if rule.Category != category || !done[i] {
				continue
			}
			cr.Rules = append(cr.Rules, results[i])
			cr.Bytes += results[i].Bytes
			cr.Files += results[i].Files
			if results[i].UnavailableReason == "requires_admin" {
				result.AdminRequired = true
			}
		}
		result.Categories = append(result.Categories, cr)
		result.TotalBytes += cr.Bytes
		result.TotalFiles += cr.Files
	}
	result.DurationMS = time.Since(start).Milliseconds()
	return result, nil
}

func (s *Scanner) safeScanRule(ctx context.Context, rule Rule, opts ScanOptions, emit func(Progress)) (result RuleResult) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = RuleResult{
				RuleID: rule.ID, Category: rule.Category, Name: rule.Name,
				Description: rule.Description, Action: rule.Action, Risk: rule.Risk,
				RequiresAdmin: rule.RequiresAdmin, RuleEnabled: rule.Enabled,
				Available: false, UnavailableReason: "internal_error",
				Entries: []Entry{}, Errors: []string{fmt.Sprintf("内部错误: %v", recovered)},
			}
		}
	}()
	return s.scanRule(ctx, rule, opts, emit)
}

func (s *Scanner) scanRule(ctx context.Context, rule Rule, opts ScanOptions, emit func(Progress)) RuleResult {
	result := RuleResult{
		RuleID: rule.ID, Category: rule.Category, Name: rule.Name,
		Description: rule.Description, Action: rule.Action, Risk: rule.Risk,
		RequiresAdmin: rule.RequiresAdmin, RuleEnabled: rule.Enabled,
		Available: true, Entries: []Entry{}, Errors: []string{},
	}
	if rule.RequiresAdmin && !opts.IsAdmin {
		result.Available = false
		result.UnavailableReason = "requires_admin"
		return result
	}
	if rule.Action == ActionEmptyRecycleBin {
		info, err := s.recycleInfo()
		if err != nil {
			result.Errors = appendError(result.Errors, err)
			return result
		}
		result.Bytes = info.Bytes
		result.Files = info.Items
		result.Entries = append(result.Entries, Entry{Path: "回收站", Name: "回收站", Bytes: info.Bytes, Files: info.Items})
		return result
	}

	paths, err := ExpandRulePaths(rule)
	if err != nil {
		result.Available = false
		result.UnavailableReason = "invalid_path"
		result.Errors = appendError(result.Errors, err)
		return result
	}

	var lastEmit time.Time
	for _, root := range paths {
		if ctx.Err() != nil {
			return result
		}
		if err := s.policy.ValidateRuleRoot(root, rule.Builtin); err != nil {
			result.Available = false
			result.UnavailableReason = "unsafe_path"
			result.Errors = appendError(result.Errors, fmt.Errorf("%s: %w", root, err))
			continue
		}
		info, err := os.Lstat(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			result.Skipped++
			result.Errors = appendError(result.Errors, fmt.Errorf("%s: %w", root, err))
			continue
		}
		if reparse, _ := safety.IsReparsePoint(root); reparse {
			result.Skipped++
			continue
		}

		var rootBytes, rootFiles int64
		if !info.IsDir() {
			if !matchesRuleFile(rule, "", root) {
				continue
			}
			rootBytes = info.Size()
			rootFiles = 1
		} else {
			var skipped int64
			rootBytes, rootFiles, skipped = s.walkRoot(ctx, root, rule, opts.Exclusions, func(files, bytes int64, current string) {
				now := time.Now()
				if now.Sub(lastEmit) >= 100*time.Millisecond {
					lastEmit = now
					emit(Progress{
						Category: rule.Category, RuleID: rule.ID,
						ScannedFiles: files, ScannedBytes: bytes, CurrentPath: current,
					})
				}
			})
			result.Skipped += skipped
		}
		result.Bytes += rootBytes
		result.Files += rootFiles
		if rootBytes > 0 {
			result.Entries = append(result.Entries, Entry{
				Path: root, Name: filepath.Base(root), Bytes: rootBytes, Files: rootFiles, IsDir: info.IsDir(),
			})
		}
	}
	emit(Progress{
		Category: rule.Category, RuleID: rule.ID,
		ScannedFiles: result.Files, ScannedBytes: result.Bytes,
	})
	return result
}

func (s *Scanner) walkRoot(ctx context.Context, root string, rule Rule, exclusions []string, emit func(files, bytes int64, current string)) (int64, int64, int64) {
	var bytes, files, skipped int64
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if walkErr != nil {
			skipped++
			return nil
		}
		if path == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if reparse, _ := safety.IsReparsePoint(path); reparse {
				skipped++
				return filepath.SkipDir
			}
			if safety.MatchAny(exclusions, path) || safety.MatchRulePath(rule.Exclude, root, path) {
				return filepath.SkipDir
			}
			return nil
		}
		if safety.MatchAny(exclusions, path) || safety.MatchRulePath(rule.Exclude, root, path) {
			return nil
		}
		if !matchesRuleFile(rule, root, path) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			skipped++
			return nil
		}
		bytes += info.Size()
		files++
		emit(files, bytes, path)
		return nil
	})
	return bytes, files, skipped
}
```

- [ ] **Step 5: 运行测试，确认通过**

```bash
go test ./internal/cleaner -v
```

Expected: 全部 PASS（Junction 测试环境不支持时 skip）。

- [ ] **Step 6: 提交**

```bash
git add internal/cleaner
git commit -m "feat: 并发垃圾扫描器与回收站查询

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 7: 安全清理器

**Files:**
- Create: `internal/cleaner/cleaner.go`
- Modify: `internal/cleaner/recyclebin_windows.go`
- Test: `internal/cleaner/cleaner_test.go`

**Interfaces:**
- Consumes: `Rule`, `CleanOptions`, `CleanReport`（Task 5）；`safety.Policy`；`config.Logger`
- Produces:
  - `type Cleaner struct{...}`
  - `func NewCleaner(policy *safety.Policy, logger *config.Logger) *Cleaner`
  - `func (c *Cleaner) Clean(ctx context.Context, rules []Rule, ruleIDs []string, opts CleanOptions) (CleanReport, error)`
  - `func EmptyRecycleBin() error`

- [ ] **Step 1: 写失败测试**

`internal/cleaner/cleaner_test.go`：

```go
package cleaner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"trashcleanup/internal/config"
)

func TestCleanDeletesContentsAndKeepsRoot(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "sub", "b.tmp"), 200)
	logger, err := config.NewLogger(t.TempDir(), 7)
	if err != nil {
		t.Fatal(err)
	}

	cleaner := NewCleaner(policy, logger)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 300 || report.DeletedFiles != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("rule root must be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.tmp")); !os.IsNotExist(err) {
		t.Fatal("target file should be deleted")
	}
	if _, err := os.Stat(filepath.Join(root, "sub")); !os.IsNotExist(err) {
		t.Fatal("empty subdirectory should be removed")
	}
}

func TestCleanRespectsGlobalExclusions(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	keepDir := filepath.Join(root, "keep")
	writeTestFile(t, filepath.Join(keepDir, "secret.tmp"), 500)

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{
		Exclusions: []string{keepDir},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 {
		t.Fatalf("excluded bytes were counted: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(keepDir, "secret.tmp")); err != nil {
		t.Fatalf("excluded file must remain: %v", err)
	}
}

func TestCleanFileModeHonorsInclude(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "b.txt"), 200)
	rule := directoryRule(root)
	rule.DeleteMode = DeleteFiles
	rule.Include = []string{"*.tmp"}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 {
		t.Fatalf("unexpected freed bytes: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); err != nil {
		t.Fatalf("non-matching file must remain: %v", err)
	}
}

func TestScanThenCleanIntegration(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "keep", "secret.tmp"), 500)
	rule := directoryRule(root)
	rule.Exclude = []string{"**/keep/**"}

	scanner := NewScanner(policy)
	scan, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if scan.TotalBytes != 100 {
		t.Fatalf("scan should ignore excluded content: %+v", scan)
	}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 {
		t.Fatalf("clean should delete only scanned content: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(root, "a.tmp")); !os.IsNotExist(err) {
		t.Fatal("target file should be deleted")
	}
	if _, err := os.Stat(filepath.Join(root, "keep", "secret.tmp")); err != nil {
		t.Fatalf("excluded file must remain: %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("rule root must remain: %v", err)
	}
}

func TestCleanFileRootRule(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	path := filepath.Join(t.TempDir(), "MEMORY.DMP")
	writeTestFile(t, path, 100)
	rule := directoryRule(path)
	rule.DeleteMode = DeleteFiles
	rule.Include = []string{"**/*"}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 || report.DeletedFiles != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("exact file rule target should be deleted")
	}
}

func TestCleanSkipsLockedFile(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	locked := filepath.Join(root, "locked.tmp")
	writeTestFile(t, locked, 100)
	ptr, err := windows.UTF16PtrFromString(locked)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(ptr, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Skipf("cannot create exclusive handle: %v", err)
	}
	defer windows.CloseHandle(handle)

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.SkippedCount == 0 || len(report.Skipped) == 0 {
		t.Fatalf("locked file should be reported as skipped: %+v", report)
	}
	if _, err := os.Stat(locked); err != nil {
		t.Fatalf("locked file must remain: %v", err)
	}
}

func TestCleanSkipsJunction(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	outsideFile := filepath.Join(outside, "outside.tmp")
	writeTestFile(t, outsideFile, 900)
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 {
		t.Fatalf("outside content was counted: %+v", report)
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("outside file must remain: %v", err)
	}
}

func TestCleanRejectsAdminRuleWithoutPrivilege(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	target := filepath.Join(root, "a.tmp")
	writeTestFile(t, target, 100)
	rule := directoryRule(root)
	rule.RequiresAdmin = true

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{IsAdmin: false})
	if err == nil {
		t.Fatal("expected error when no rule is cleanable")
	}
	if len(report.Errors) == 0 {
		t.Fatal("expected admin permission error in report")
	}
	if _, statErr := os.Stat(target); statErr != nil {
		t.Fatalf("file must remain: %v", statErr)
	}
}

func TestCleanRecycleBinWithInjectedFakes(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	rule := Rule{
		ID: "system.recyclebin", Category: "system", Name: "回收站",
		Action: ActionEmptyRecycleBin, Risk: RiskLow, Enabled: true,
	}
	cleaner := NewCleaner(policy, nil)
	queryCalls := 0
	emptyCalled := false
	cleaner.recycleInfo = func() (RecycleBinInfo, error) {
		queryCalls++
		if queryCalls == 1 {
			return RecycleBinInfo{Bytes: 1000, Items: 2}, nil
		}
		return RecycleBinInfo{}, nil
	}
	cleaner.emptyRecycle = func() error {
		emptyCalled = true
		return nil
	}
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"system.recyclebin"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !emptyCalled || report.FreedBytes != 1000 || report.DeletedEntries != 1 {
		t.Fatalf("unexpected recycle report: %+v (called=%v)", report, emptyCalled)
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test ./internal/cleaner -run TestClean -v
```

Expected: FAIL，编译错误 `undefined: NewCleaner`。

- [ ] **Step 3: 补全回收站清空 API**

在 `internal/cleaner/recyclebin_windows.go` 的 `var` 块中加入：

```go
procSHEmptyRecycleBinW = shell32DLL.NewProc("SHEmptyRecycleBinW")
```

并在文件末尾追加：

```go
const (
	SHERB_NOCONFIRMATION = 0x00000001
	SHERB_NOPROGRESSUI   = 0x00000002
	SHERB_NOSOUND        = 0x00000004
)

func EmptyRecycleBin() error {
	result, _, _ := procSHEmptyRecycleBinW.Call(0, 0, uintptr(SHERB_NOCONFIRMATION|SHERB_NOPROGRESSUI|SHERB_NOSOUND))
	if result != 0 && result != 1 {
		return fmt.Errorf("清空回收站失败（HRESULT 0x%x）", uint32(result))
	}
	return nil
}
```

- [ ] **Step 4: 实现清理器**

`internal/cleaner/cleaner.go`：

```go
package cleaner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"trashcleanup/internal/config"
	"trashcleanup/internal/safety"
)

type Cleaner struct {
	policy       *safety.Policy
	logger       *config.Logger
	recycleInfo  func() (RecycleBinInfo, error)
	emptyRecycle func() error
}

func NewCleaner(policy *safety.Policy, logger *config.Logger) *Cleaner {
	return &Cleaner{
		policy: policy, logger: logger,
		recycleInfo: QueryRecycleBin, emptyRecycle: EmptyRecycleBin,
	}
}

func (c *Cleaner) Clean(ctx context.Context, rules []Rule, ruleIDs []string, opts CleanOptions) (CleanReport, error) {
	start := time.Now()
	report := CleanReport{Skipped: []SkippedItem{}, Errors: []string{}}
	byID := map[string]Rule{}
	for _, rule := range rules {
		byID[rule.ID] = rule
	}

	var chosen []Rule
	seen := map[string]bool{}
	for _, id := range ruleIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		rule, ok := byID[id]
		if !ok {
			report.Errors = appendError(report.Errors, fmt.Errorf("未知规则: %s", id))
			continue
		}
		if !rule.Enabled {
			report.Errors = appendError(report.Errors, fmt.Errorf("规则已禁用: %s", rule.Name))
			continue
		}
		if rule.RequiresAdmin && !opts.IsAdmin {
			report.Errors = appendError(report.Errors, fmt.Errorf("需要管理员权限: %s", rule.Name))
			continue
		}
		chosen = append(chosen, rule)
	}
	if len(chosen) == 0 {
		report.DurationMS = time.Since(start).Milliseconds()
		return report, errors.New("没有可清理的规则")
	}

	for _, rule := range chosen {
		if ctx.Err() != nil {
			report.Canceled = true
			break
		}
		if rule.Action == ActionEmptyRecycleBin {
			c.emptyBin(rule, &report)
			continue
		}
		c.cleanRule(ctx, rule, opts, &report)
	}
	report.DurationMS = time.Since(start).Milliseconds()
	return report, nil
}

func (c *Cleaner) emptyBin(rule Rule, report *CleanReport) {
	before, err := c.recycleInfo()
	if err != nil {
		report.Errors = appendError(report.Errors, err)
		return
	}
	if before.Items == 0 {
		c.log(rule.ID, "回收站", 0, "skipped", "回收站为空")
		return
	}
	if err := c.emptyRecycle(); err != nil {
		report.Errors = appendError(report.Errors, err)
		c.log(rule.ID, "回收站", 0, "failed", err.Error())
		return
	}
	after, err := c.recycleInfo()
	if err != nil {
		after = RecycleBinInfo{}
	}
	freed := before.Bytes - after.Bytes
	if freed < 0 {
		freed = 0
	}
	report.FreedBytes += freed
	report.DeletedEntries++
	c.log(rule.ID, "回收站", freed, "deleted", "")
}

func (c *Cleaner) cleanRule(ctx context.Context, rule Rule, opts CleanOptions, report *CleanReport) {
	paths, err := ExpandRulePaths(rule)
	if err != nil {
		report.Errors = appendError(report.Errors, err)
		return
	}
	for _, root := range paths {
		if ctx.Err() != nil {
			report.Canceled = true
			return
		}
		if err := c.policy.ValidateRuleRoot(root, rule.Builtin); err != nil {
			report.Errors = appendError(report.Errors, fmt.Errorf("%s: %w", root, err))
			c.log(rule.ID, root, 0, "blocked", err.Error())
			continue
		}
		info, err := os.Lstat(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			report.Errors = appendError(report.Errors, fmt.Errorf("%s: %w", root, err))
			continue
		}
		if reparse, _ := safety.IsReparsePoint(root); reparse {
			c.skip(rule, root, 0, "重解析点/符号链接", report)
			continue
		}
		if !info.IsDir() {
			if !matchesRuleFile(rule, "", root) {
				continue
			}
			c.deleteTarget(rule, root, root, info.Size(), true, report)
			continue
		}

		files, dirs := c.collectTargets(ctx, root, rule, opts.Exclusions)
		for _, file := range files {
			if ctx.Err() != nil {
				report.Canceled = true
				return
			}
			fi, err := os.Lstat(file)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				c.skip(rule, file, 0, err.Error(), report)
				continue
			}
			c.deleteTarget(rule, root, file, fi.Size(), false, report)
		}
		if rule.DeleteMode == DeleteContents {
			sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
			for _, dir := range dirs {
				_ = os.Remove(dir)
			}
		}
	}
}

func (c *Cleaner) collectTargets(ctx context.Context, root string, rule Rule, exclusions []string) (files, dirs []string) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if walkErr != nil {
			return nil
		}
		if path == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if reparse, _ := safety.IsReparsePoint(path); reparse {
				return filepath.SkipDir
			}
			if safety.MatchAny(exclusions, path) || safety.MatchRulePath(rule.Exclude, root, path) {
				return filepath.SkipDir
			}
			if rule.DeleteMode == DeleteContents {
				dirs = append(dirs, path)
			}
			return nil
		}
		if safety.MatchAny(exclusions, path) || safety.MatchRulePath(rule.Exclude, root, path) {
			return nil
		}
		if !matchesRuleFile(rule, root, path) {
			return nil
		}
		files = append(files, path)
		return nil
	})
	return files, dirs
}

func (c *Cleaner) deleteTarget(rule Rule, root, target string, size int64, standalone bool, report *CleanReport) {
	var err error
	if standalone {
		err = c.policy.ValidateExactTarget(target)
	} else {
		err = c.policy.ValidateDeleteTarget(target, root)
	}
	if err != nil {
		c.skip(rule, target, size, err.Error(), report)
		return
	}
	if err := os.Remove(target); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		c.skip(rule, target, size, err.Error(), report)
		return
	}
	report.FreedBytes += size
	report.DeletedFiles++
	report.DeletedEntries++
	c.log(rule.ID, target, size, "deleted", "")
}

func (c *Cleaner) skip(rule Rule, path string, size int64, reason string, report *CleanReport) {
	appendSkipped(report, path, reason, size)
	c.log(rule.ID, path, size, "skipped", reason)
}

func (c *Cleaner) log(ruleID, path string, size int64, result, reason string) {
	if c.logger != nil {
		c.logger.LogClean(ruleID, path, size, result, reason)
	}
}
```

- [ ] **Step 5: 运行测试，确认通过**

```bash
go test ./internal/cleaner -v
```

Expected: 全部 PASS（Junction/锁定文件测试环境不支持时 skip）。

- [ ] **Step 6: 提交**

```bash
git add internal/cleaner
git commit -m "feat: 安全清理器与回收站清空

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 8: 内置清理规则

**Files:**
- Create: `assets/embed.go`, `assets/rules/system.json`, `assets/rules/browser.json`, `assets/rules/app.json`
- Test: `internal/cleaner/builtin_rules_test.go`

**Interfaces:**
- Consumes: `LoadBuiltinRules`（Task 5）、`ApplyConfig`
- Produces: `assets.Rules embed.FS`，包含 `rules/system.json`、`rules/browser.json`、`rules/app.json`

- [ ] **Step 1: 写失败测试**

`internal/cleaner/builtin_rules_test.go`：

```go
package cleaner

import (
	"strings"
	"testing"

	"trashcleanup/assets"
	"trashcleanup/internal/config"
)

func TestBuiltinRulesLoadAndValidate(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) < 18 {
		t.Fatalf("expected at least 18 builtin rules, got %d", len(rules))
	}
	ids := map[string]bool{}
	counts := map[string]int{}
	hasRecycleBin := false
	for _, rule := range rules {
		if !rule.Builtin {
			t.Fatalf("rule %s must be builtin", rule.ID)
		}
		if ids[rule.ID] {
			t.Fatalf("duplicate rule id %s", rule.ID)
		}
		ids[rule.ID] = true
		counts[rule.Category]++
		if rule.Action == ActionEmptyRecycleBin {
			hasRecycleBin = true
		}
	}
	for _, category := range CategoryOrder {
		if counts[category] == 0 {
			t.Fatalf("category %s has no rules", category)
		}
	}
	if !hasRecycleBin {
		t.Fatal("recycle bin rule is missing")
	}
}

func TestBrowserRulesNeverTouchSensitiveData(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	banned := []string{"bookmark", "history", "cookie", "login data", "password", "web data"}
	for _, rule := range rules {
		if rule.Category != "browser" {
			continue
		}
		for _, path := range rule.Paths {
			lower := strings.ToLower(path)
			for _, word := range banned {
				if strings.Contains(lower, word) {
					t.Fatalf("browser rule %s points at sensitive data %q", rule.ID, path)
				}
			}
		}
	}
}

func TestBuiltinRuleDefaultsAndDisable(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	disabled := config.Config{DisabledRules: []string{"system.logs"}}
	applied, err := ApplyConfig(rules, disabled)
	if err != nil {
		t.Fatal(err)
	}
	var logsRule, updateRule *Rule
	for i := range applied {
		if applied[i].ID == "system.logs" {
			logsRule = &applied[i]
		}
		if applied[i].ID == "system.update.cache" {
			updateRule = &applied[i]
		}
	}
	if logsRule == nil {
		t.Fatal("system.logs rule missing")
	}
	if logsRule.Enabled {
		t.Fatal("system.logs should be disabled by config")
	}
	if updateRule == nil || updateRule.EnabledByDefault {
		t.Fatal("system.update.cache should be default-disabled")
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test ./internal/cleaner -run TestBuiltin -v
```

Expected: FAIL，编译错误 `no required module provides package trashcleanup/assets`。

- [ ] **Step 3: 创建嵌入包与系统规则**

`assets/embed.go`：

```go
package assets

import "embed"

//go:embed rules/*.json
var Rules embed.FS
```

`assets/rules/system.json`：

```json
{
  "rules": [
    {
      "id": "system.temp.user",
      "category": "system",
      "name": "用户临时文件",
      "description": "当前用户的临时目录内容",
      "action": "delete",
      "paths": ["%TEMP%"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "system.temp.windows",
      "category": "system",
      "name": "Windows 临时文件",
      "description": "系统级临时目录内容",
      "action": "delete",
      "paths": ["%WINDIR%\\Temp"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": true,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "system.thumbnails",
      "category": "system",
      "name": "缩略图与图标缓存",
      "description": "资源管理器生成的缩略图和图标缓存",
      "action": "delete",
      "paths": ["%LOCALAPPDATA%\\Microsoft\\Windows\\Explorer"],
      "include": ["thumbcache_*.db", "iconcache_*.db"],
      "exclude": [],
      "deleteMode": "files",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "system.wer.user",
      "category": "system",
      "name": "用户错误报告",
      "description": "Windows 错误报告缓存",
      "action": "delete",
      "paths": [
        "%LOCALAPPDATA%\\Microsoft\\Windows\\WER\\ReportArchive",
        "%LOCALAPPDATA%\\Microsoft\\Windows\\WER\\ReportQueue"
      ],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "system.wer.system",
      "category": "system",
      "name": "系统错误报告",
      "description": "系统级 Windows 错误报告缓存",
      "action": "delete",
      "paths": [
        "%ProgramData%\\Microsoft\\Windows\\WER\\ReportArchive",
        "%ProgramData%\\Microsoft\\Windows\\WER\\ReportQueue"
      ],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": true,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "system.update.cache",
      "category": "system",
      "name": "Windows 更新下载缓存",
      "description": "Windows 更新下载的临时安装包，删除后系统会按需重新下载",
      "action": "delete",
      "paths": ["%WINDIR%\\SoftwareDistribution\\Download"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": true,
      "risk": "medium",
      "enabledByDefault": false
    },
    {
      "id": "system.logs",
      "category": "system",
      "name": "Windows 日志",
      "description": "Windows 组件日志文件",
      "action": "delete",
      "paths": ["%WINDIR%\\Logs"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": true,
      "risk": "medium",
      "enabledByDefault": false
    },
    {
      "id": "system.dumps.minidump",
      "category": "system",
      "name": "小型内存转储",
      "description": "蓝屏时生成的小型内存转储文件",
      "action": "delete",
      "paths": ["%WINDIR%\\Minidump"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": true,
      "risk": "medium",
      "enabledByDefault": false
    },
    {
      "id": "system.dump.memory",
      "category": "system",
      "name": "内存转储文件",
      "description": "完整内存转储文件 MEMORY.DMP",
      "action": "delete",
      "paths": ["%WINDIR%\\MEMORY.DMP"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "files",
      "requiresAdmin": true,
      "risk": "medium",
      "enabledByDefault": false
    },
    {
      "id": "system.recyclebin",
      "category": "system",
      "name": "回收站",
      "description": "清空回收站中的内容，操作不可恢复",
      "action": "emptyRecycleBin",
      "paths": [],
      "include": [],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    }
  ]
}
```

- [ ] **Step 4: 创建浏览器规则**

`assets/rules/browser.json`：

```json
{
  "rules": [
    {
      "id": "browser.chrome",
      "category": "browser",
      "name": "Chrome 缓存",
      "description": "Chrome 各用户配置的网页缓存，不影响书签、历史记录和密码",
      "action": "delete",
      "paths": [
        "%LOCALAPPDATA%\\Google\\Chrome\\User Data\\*\\Cache",
        "%LOCALAPPDATA%\\Google\\Chrome\\User Data\\*\\Code Cache",
        "%LOCALAPPDATA%\\Google\\Chrome\\User Data\\*\\GPUCache",
        "%LOCALAPPDATA%\\Google\\Chrome\\User Data\\*\\ShaderCache",
        "%LOCALAPPDATA%\\Google\\Chrome\\User Data\\*\\DawnCache",
        "%LOCALAPPDATA%\\Google\\Chrome\\User Data\\*\\GrShaderCache"
      ],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "browser.edge",
      "category": "browser",
      "name": "Edge 缓存",
      "description": "Edge 各用户配置的网页缓存，不影响书签、历史记录和密码",
      "action": "delete",
      "paths": [
        "%LOCALAPPDATA%\\Microsoft\\Edge\\User Data\\*\\Cache",
        "%LOCALAPPDATA%\\Microsoft\\Edge\\User Data\\*\\Code Cache",
        "%LOCALAPPDATA%\\Microsoft\\Edge\\User Data\\*\\GPUCache",
        "%LOCALAPPDATA%\\Microsoft\\Edge\\User Data\\*\\ShaderCache",
        "%LOCALAPPDATA%\\Microsoft\\Edge\\User Data\\*\\DawnCache",
        "%LOCALAPPDATA%\\Microsoft\\Edge\\User Data\\*\\GrShaderCache"
      ],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "browser.firefox",
      "category": "browser",
      "name": "Firefox 缓存",
      "description": "Firefox 各用户配置的网页缓存，不影响书签、历史记录和密码",
      "action": "delete",
      "paths": [
        "%LOCALAPPDATA%\\Mozilla\\Firefox\\Profiles\\*\\cache2",
        "%LOCALAPPDATA%\\Mozilla\\Firefox\\Profiles\\*\\startupCache",
        "%LOCALAPPDATA%\\Mozilla\\Firefox\\Profiles\\*\\shader-cache",
        "%LOCALAPPDATA%\\Mozilla\\Firefox\\Profiles\\*\\thumbnails"
      ],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    }
  ]
}
```

- [ ] **Step 5: 创建应用规则**

`assets/rules/app.json`：

```json
{
  "rules": [
    {
      "id": "app.discord",
      "category": "app",
      "name": "Discord 缓存",
      "description": "Discord 桌面端的图片与界面缓存",
      "action": "delete",
      "paths": [
        "%APPDATA%\\discord\\Cache",
        "%APPDATA%\\discord\\Code Cache",
        "%APPDATA%\\discord\\GPUCache"
      ],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "app.vscode",
      "category": "app",
      "name": "VS Code 缓存",
      "description": "VS Code 的扩展宿主缓存、GPU 缓存与日志",
      "action": "delete",
      "paths": [
        "%APPDATA%\\Code\\Cache",
        "%APPDATA%\\Code\\CachedData",
        "%APPDATA%\\Code\\Code Cache",
        "%APPDATA%\\Code\\GPUCache",
        "%APPDATA%\\Code\\logs"
      ],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "app.npm",
      "category": "app",
      "name": "npm 缓存",
      "description": "npm 下载包缓存，删除后需要时重新下载",
      "action": "delete",
      "paths": ["%LOCALAPPDATA%\\npm-cache"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "app.go-build",
      "category": "app",
      "name": "Go 构建缓存",
      "description": "Go 编译缓存，删除后下次编译会重新生成",
      "action": "delete",
      "paths": ["%LOCALAPPDATA%\\go-build"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    },
    {
      "id": "app.pip",
      "category": "app",
      "name": "pip 缓存",
      "description": "Python pip 下载包缓存",
      "action": "delete",
      "paths": ["%LOCALAPPDATA%\\pip\\Cache"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    }
  ]
}
```

- [ ] **Step 6: 运行测试，确认通过**

```bash
go test ./internal/cleaner -v
```

Expected: 全部 PASS。若测试发现规则数量不足或浏览器规则命中敏感路径，修正 JSON 后重跑。

- [ ] **Step 7: 提交**

```bash
git add assets internal/cleaner
git commit -m "feat: 内置系统、浏览器与应用清理规则

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 9: Windows 工具（管理员、提权、进程、磁盘）

**Files:**
- Create: `internal/winutil/admin.go`, `internal/winutil/relaunch.go`, `internal/winutil/process.go`, `internal/winutil/drives.go`
- Test: `internal/winutil/winutil_test.go`

**Interfaces:**
- Produces:
  - `func IsAdmin() bool`
  - `func RelaunchElevated() error`
  - `func RunningProcesses(names []string) ([]string, error)`
  - `func ListDrives() ([]string, error)`

- [ ] **Step 1: 写失败测试**

`internal/winutil/winutil_test.go`：

```go
package winutil

import (
	"reflect"
	"strings"
	"testing"
)

func TestMatchProcessNamesIsCaseInsensitiveAndDeduplicated(t *testing.T) {
	running := []string{"chrome.exe", "CHROME.EXE", "msedge.exe", "notepad.exe"}
	wanted := []string{"chrome.exe", "msedge.exe", "firefox.exe"}
	got := matchProcessNames(running, wanted)
	want := []string{"chrome.exe", "msedge.exe"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("matchProcessNames() = %v, want %v", got, want)
	}
}

func TestListDrives(t *testing.T) {
	drives, err := ListDrives()
	if err != nil {
		t.Fatal(err)
	}
	if len(drives) == 0 {
		t.Fatal("expected at least one drive")
	}
	for _, drive := range drives {
		if len(drive) != 3 || !strings.HasSuffix(drive, `:\`) {
			t.Fatalf("unexpected drive format: %q", drive)
		}
	}
}

func TestIsAdminReturnsBool(t *testing.T) {
	_ = IsAdmin()
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test ./internal/winutil -v
```

Expected: FAIL，编译错误 `undefined: matchProcessNames`。

- [ ] **Step 3: 实现管理员检测与提权**

`internal/winutil/admin.go`：

```go
package winutil

import "golang.org/x/sys/windows"

func IsAdmin() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}
```

`internal/winutil/relaunch.go`：

```go
package winutil

import (
	"os"

	"golang.org/x/sys/windows"
)

func RelaunchElevated() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, int32(windows.SW_SHOWNORMAL))
}
```

- [ ] **Step 4: 实现进程与磁盘枚举**

`internal/winutil/process.go`：

```go
package winutil

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func RunningProcesses(names []string) ([]string, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var running []string
	err = windows.Process32First(snapshot, &entry)
	for err == nil {
		running = append(running, windows.UTF16ToString(entry.ExeFile[:]))
		err = windows.Process32Next(snapshot, &entry)
	}
	if err != nil && !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return matchProcessNames(running, names), nil
}

func matchProcessNames(running, wanted []string) []string {
	wantedSet := map[string]bool{}
	for _, name := range wanted {
		wantedSet[strings.ToLower(name)] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, name := range running {
		lower := strings.ToLower(name)
		if wantedSet[lower] && !seen[lower] {
			seen[lower] = true
			out = append(out, name)
		}
	}
	return out
}
```

`internal/winutil/drives.go`：

```go
package winutil

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func ListDrives() ([]string, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	var drives []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) != 0 {
			drives = append(drives, fmt.Sprintf("%c:\\", 'A'+i))
		}
	}
	return drives, nil
}
```

- [ ] **Step 5: 运行测试，确认通过**

```bash
go test ./internal/winutil -v
```

Expected: 全部 PASS。

- [ ] **Step 6: 提交**

```bash
git add internal/winutil
git commit -m "feat: 管理员检测、UAC 提权、进程与磁盘枚举

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 10: 大文件扫描

**Files:**
- Create: `internal/largefiles/largefiles.go`
- Test: `internal/largefiles/largefiles_test.go`

**Interfaces:**
- Consumes: `safety.WalkFiles`, `safety.Policy`, `safety.ExpandPath`
- Produces:
  - `type Options struct { Roots []string; ThresholdBytes int64; MaxResults int; Exclusions []string }`
  - `type File struct { Path string; Bytes int64; ModTime time.Time }`
  - `type Progress struct { ScannedFiles, ScannedBytes int64; CurrentPath string }`
  - `type Result struct { Files []File; TotalBytes, ScannedFiles, Skipped int64; Canceled bool; DurationMS int64 }`
  - `func Scan(ctx context.Context, policy *safety.Policy, opts Options, onProgress func(Progress)) (Result, error)`

- [ ] **Step 1: 写失败测试**

`internal/largefiles/largefiles_test.go`：

```go
package largefiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"trashcleanup/internal/safety"
)

func newLargeTestPolicy(t *testing.T) *safety.Policy {
	t.Helper()
	root := t.TempDir()
	t.Setenv("WINDIR", filepath.Join(root, "Windows"))
	t.Setenv("ProgramFiles", filepath.Join(root, "Program Files"))
	t.Setenv("ProgramFiles(x86)", filepath.Join(root, "Program Files (x86)"))
	t.Setenv("ProgramData", filepath.Join(root, "ProgramData"))
	t.Setenv("APPDATA", filepath.Join(root, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "AppData", "Local"))
	t.Setenv("USERPROFILE", filepath.Join(root, "User"))
	return safety.NewPolicy()
}

func writeSizedFile(t *testing.T, path string, size int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
}

func TestScanFindsFilesAboveThreshold(t *testing.T) {
	policy := newLargeTestPolicy(t)
	root := t.TempDir()
	big := filepath.Join(root, "big.bin")
	writeSizedFile(t, big, 2*1024*1024)
	writeSizedFile(t, filepath.Join(root, "small.bin"), 512*1024)
	writeSizedFile(t, filepath.Join(root, "tiny.txt"), 10)

	result, err := Scan(context.Background(), policy, Options{
		Roots: []string{root}, ThresholdBytes: 1024 * 1024, MaxResults: 10,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != big {
		t.Fatalf("unexpected files: %+v", result.Files)
	}
	if result.TotalBytes != 2*1024*1024 || result.ScannedFiles != 3 {
		t.Fatalf("unexpected totals: %+v", result)
	}
}

func TestScanRespectsMaxResultsAndSorts(t *testing.T) {
	policy := newLargeTestPolicy(t)
	root := t.TempDir()
	writeSizedFile(t, filepath.Join(root, "a.bin"), 3*1024*1024)
	writeSizedFile(t, filepath.Join(root, "b.bin"), 2*1024*1024)
	writeSizedFile(t, filepath.Join(root, "c.bin"), 1*1024*1024)

	result, err := Scan(context.Background(), policy, Options{
		Roots: []string{root}, ThresholdBytes: 512 * 1024, MaxResults: 2,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 2 || result.Files[0].Bytes != 3*1024*1024 || result.Files[1].Bytes != 2*1024*1024 {
		t.Fatalf("unexpected result: %+v", result.Files)
	}
}

func TestScanAppliesExclusions(t *testing.T) {
	policy := newLargeTestPolicy(t)
	root := t.TempDir()
	excluded := filepath.Join(root, "skip.bin")
	writeSizedFile(t, excluded, 2*1024*1024)
	writeSizedFile(t, filepath.Join(root, "keep.bin"), 2*1024*1024)

	result, err := Scan(context.Background(), policy, Options{
		Roots: []string{root}, ThresholdBytes: 1024 * 1024, MaxResults: 10,
		Exclusions: []string{excluded},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != filepath.Join(root, "keep.bin") {
		t.Fatalf("exclusion not applied: %+v", result.Files)
	}
}

func TestScanReportsCancellation(t *testing.T) {
	policy := newLargeTestPolicy(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := Scan(ctx, policy, Options{Roots: []string{t.TempDir()}, ThresholdBytes: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Canceled {
		t.Fatal("expected canceled result")
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test ./internal/largefiles -v
```

Expected: FAIL，编译错误 `undefined: Scan`。

- [ ] **Step 3: 实现大文件扫描**

`internal/largefiles/largefiles.go`：

```go
package largefiles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"trashcleanup/internal/safety"
)

const (
	DefaultThresholdBytes int64 = 100 * 1024 * 1024
	DefaultMaxResults           = 500
)

type Options struct {
	Roots          []string
	ThresholdBytes int64
	MaxResults     int
	Exclusions     []string
}

type File struct {
	Path    string    `json:"path"`
	Bytes   int64     `json:"bytes"`
	ModTime time.Time `json:"modTime"`
}

type Progress struct {
	ScannedFiles int64  `json:"scannedFiles"`
	ScannedBytes int64  `json:"scannedBytes"`
	CurrentPath  string `json:"currentPath"`
}

type Result struct {
	Files        []File `json:"files"`
	TotalBytes   int64  `json:"totalBytes"`
	ScannedFiles int64  `json:"scannedFiles"`
	Skipped      int64  `json:"skipped"`
	Canceled     bool   `json:"canceled"`
	DurationMS   int64  `json:"durationMs"`
}

func Scan(ctx context.Context, policy *safety.Policy, opts Options, onProgress func(Progress)) (Result, error) {
	start := time.Now()
	if opts.ThresholdBytes <= 0 {
		opts.ThresholdBytes = DefaultThresholdBytes
	}
	if opts.MaxResults <= 0 {
		opts.MaxResults = DefaultMaxResults
	}
	roots := opts.Roots
	if len(roots) == 0 {
		sysDrive := os.Getenv("SystemDrive")
		if sysDrive == "" {
			sysDrive = "C:"
		}
		roots = []string{sysDrive + `\`}
	}

	result := Result{Files: []File{}}
	var scannedBytes int64
	var lastEmit time.Time
	for _, root := range roots {
		canonical, err := safety.ExpandPath(root)
		if err != nil {
			return result, err
		}
		info, err := os.Stat(canonical)
		if err != nil {
			return result, err
		}
		if !info.IsDir() {
			return result, fmt.Errorf("%q 不是目录", root)
		}
		stats, err := safety.WalkFiles(ctx, canonical, policy, opts.Exclusions, func(path string, info os.FileInfo) error {
			result.ScannedFiles++
			scannedBytes += info.Size()
			if info.Size() >= opts.ThresholdBytes {
				result.Files = append(result.Files, File{Path: path, Bytes: info.Size(), ModTime: info.ModTime()})
			}
			if onProgress != nil {
				now := time.Now()
				if now.Sub(lastEmit) >= 100*time.Millisecond {
					lastEmit = now
					onProgress(Progress{
						ScannedFiles: result.ScannedFiles,
						ScannedBytes: scannedBytes,
						CurrentPath:  path,
					})
				}
			}
			return nil
		})
		result.Skipped += stats.Skipped
		if err != nil {
			if errors.Is(err, context.Canceled) {
				result.Canceled = true
				break
			}
			return result, err
		}
	}

	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Bytes > result.Files[j].Bytes })
	if len(result.Files) > opts.MaxResults {
		result.Files = result.Files[:opts.MaxResults]
	}
	for _, file := range result.Files {
		result.TotalBytes += file.Bytes
	}
	result.DurationMS = time.Since(start).Milliseconds()
	return result, nil
}
```

- [ ] **Step 4: 运行测试，确认通过**

```bash
go test ./internal/largefiles -v
```

Expected: 全部 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/largefiles
git commit -m "feat: 大文件扫描

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 11: 重复文件检测

**Files:**
- Create: `internal/duplicates/duplicates.go`
- Test: `internal/duplicates/duplicates_test.go`

**Interfaces:**
- Consumes: `safety.WalkFiles`, `safety.Policy`, `safety.ExpandPath`
- Produces:
  - `type Options struct { Roots []string; MinSizeBytes int64; Exclusions []string }`
  - `type FileRef struct { Path string; Bytes int64 }`
  - `type Group struct { Size int64; Hash string; Files []FileRef }`
  - `type Progress struct { ScannedFiles, HashedFiles int64; CurrentPath string }`
  - `type Result struct { Groups []Group; DuplicateBytes, ScannedFiles, Unreadable int64; Canceled bool; DurationMS int64 }`
  - `func Scan(ctx context.Context, policy *safety.Policy, opts Options, onProgress func(Progress)) (Result, error)`

- [ ] **Step 1: 写失败测试**

`internal/duplicates/duplicates_test.go`：

```go
package duplicates

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"trashcleanup/internal/safety"
)

func newDuplicatesTestPolicy(t *testing.T) *safety.Policy {
	t.Helper()
	root := t.TempDir()
	t.Setenv("WINDIR", filepath.Join(root, "Windows"))
	t.Setenv("ProgramFiles", filepath.Join(root, "Program Files"))
	t.Setenv("ProgramFiles(x86)", filepath.Join(root, "Program Files (x86)"))
	t.Setenv("ProgramData", filepath.Join(root, "ProgramData"))
	t.Setenv("APPDATA", filepath.Join(root, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "AppData", "Local"))
	t.Setenv("USERPROFILE", filepath.Join(root, "User"))
	return safety.NewPolicy()
}

func writeDuplicateFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanFindsDuplicateGroups(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	writeDuplicateFile(t, filepath.Join(root, "a.txt"), "hello")
	writeDuplicateFile(t, filepath.Join(root, "dir", "b.txt"), "hello")
	writeDuplicateFile(t, filepath.Join(root, "c.txt"), "world")
	writeDuplicateFile(t, filepath.Join(root, "d.txt"), "hello world")

	result, err := Scan(context.Background(), policy, Options{
		Roots: []string{root}, MinSizeBytes: 1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 1 {
		t.Fatalf("got %d groups, want 1: %+v", len(result.Groups), result.Groups)
	}
	group := result.Groups[0]
	if group.Size != 5 || len(group.Files) != 2 || result.DuplicateBytes != 5 {
		t.Fatalf("unexpected group: %+v (duplicate bytes %d)", group, result.DuplicateBytes)
	}
}

func TestScanSameSizeDifferentContentNotGrouped(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	writeDuplicateFile(t, filepath.Join(root, "a.bin"), "aaaa")
	writeDuplicateFile(t, filepath.Join(root, "b.bin"), "bbbb")

	result, err := Scan(context.Background(), policy, Options{Roots: []string{root}, MinSizeBytes: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 0 {
		t.Fatalf("different content was grouped: %+v", result.Groups)
	}
}

func TestScanRespectsMinSize(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	writeDuplicateFile(t, filepath.Join(root, "a.txt"), "small")
	writeDuplicateFile(t, filepath.Join(root, "b.txt"), "small")

	result, err := Scan(context.Background(), policy, Options{Roots: []string{root}, MinSizeBytes: 100}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 0 {
		t.Fatalf("small files should be ignored: %+v", result.Groups)
	}
}

func TestScanAppliesExclusions(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	dir := filepath.Join(root, "skip")
	writeDuplicateFile(t, filepath.Join(dir, "a.txt"), "hello")
	writeDuplicateFile(t, filepath.Join(dir, "b.txt"), "hello")

	result, err := Scan(context.Background(), policy, Options{
		Roots: []string{root}, MinSizeBytes: 1, Exclusions: []string{dir},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 0 {
		t.Fatalf("excluded directory was scanned: %+v", result.Groups)
	}
}

func TestScanReportsCancellation(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := Scan(ctx, policy, Options{Roots: []string{t.TempDir()}, MinSizeBytes: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Canceled {
		t.Fatal("expected canceled result")
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test ./internal/duplicates -v
```

Expected: FAIL，编译错误 `undefined: Scan`。

- [ ] **Step 3: 实现重复文件检测**

`internal/duplicates/duplicates.go`：

```go
package duplicates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"trashcleanup/internal/safety"
)

const DefaultMinSizeBytes int64 = 1024 * 1024

type Options struct {
	Roots        []string
	MinSizeBytes int64
	Exclusions   []string
}

type FileRef struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

type Group struct {
	Size  int64     `json:"size"`
	Hash  string    `json:"hash"`
	Files []FileRef `json:"files"`
}

type Progress struct {
	ScannedFiles int64  `json:"scannedFiles"`
	HashedFiles  int64  `json:"hashedFiles"`
	CurrentPath  string `json:"currentPath"`
}

type Result struct {
	Groups         []Group `json:"groups"`
	DuplicateBytes int64   `json:"duplicateBytes"`
	ScannedFiles   int64   `json:"scannedFiles"`
	Unreadable     int64   `json:"unreadable"`
	Canceled       bool    `json:"canceled"`
	DurationMS     int64   `json:"durationMs"`
}

func hashFile(path string, limit int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var reader io.Reader = f
	if limit > 0 {
		reader = io.LimitReader(f, limit)
	}
	if _, err := io.Copy(h, reader); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func Scan(ctx context.Context, policy *safety.Policy, opts Options, onProgress func(Progress)) (Result, error) {
	start := time.Now()
	if opts.MinSizeBytes <= 0 {
		opts.MinSizeBytes = DefaultMinSizeBytes
	}
	roots := opts.Roots
	if len(roots) == 0 {
		sysDrive := os.Getenv("SystemDrive")
		if sysDrive == "" {
			sysDrive = "C:"
		}
		roots = []string{sysDrive + `\`}
	}

	result := Result{Groups: []Group{}}
	bySize := map[int64][]string{}
	var lastEmit time.Time
	emit := func(scanned, hashed int64, path string) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if now.Sub(lastEmit) < 100*time.Millisecond {
			return
		}
		lastEmit = now
		onProgress(Progress{ScannedFiles: scanned, HashedFiles: hashed, CurrentPath: path})
	}

	for _, root := range roots {
		canonical, err := safety.ExpandPath(root)
		if err != nil {
			return result, err
		}
		info, err := os.Stat(canonical)
		if err != nil {
			return result, err
		}
		if !info.IsDir() {
			return result, fmt.Errorf("%q 不是目录", root)
		}
		_, err = safety.WalkFiles(ctx, canonical, policy, opts.Exclusions, func(path string, info os.FileInfo) error {
			if info.Size() < opts.MinSizeBytes {
				return nil
			}
			result.ScannedFiles++
			bySize[info.Size()] = append(bySize[info.Size()], path)
			emit(result.ScannedFiles, 0, path)
			return nil
		})
		if err != nil {
			if errors.Is(err, context.Canceled) {
				result.Canceled = true
				break
			}
			return result, err
		}
	}
	if result.Canceled {
		result.DurationMS = time.Since(start).Milliseconds()
		return result, nil
	}

	type partialKey struct {
		size int64
		hash string
	}
	partials := map[partialKey][]string{}
	var hashed int64
	for size, paths := range bySize {
		if len(paths) < 2 {
			continue
		}
		for _, path := range paths {
			if ctx.Err() != nil {
				result.Canceled = true
				result.DurationMS = time.Since(start).Milliseconds()
				return result, nil
			}
			sum, err := hashFile(path, 64*1024)
			if err != nil {
				result.Unreadable++
				continue
			}
			hashed++
			key := partialKey{size: size, hash: sum}
			partials[key] = append(partials[key], path)
			emit(result.ScannedFiles, hashed, path)
		}
	}

	for key, paths := range partials {
		if len(paths) < 2 {
			continue
		}
		full := map[string][]string{}
		for _, path := range paths {
			if ctx.Err() != nil {
				result.Canceled = true
				result.DurationMS = time.Since(start).Milliseconds()
				return result, nil
			}
			sum, err := hashFile(path, 0)
			if err != nil {
				result.Unreadable++
				continue
			}
			full[sum] = append(full[sum], path)
			emit(result.ScannedFiles, hashed, path)
		}
		for sum, same := range full {
			if len(same) < 2 {
				continue
			}
			files := make([]FileRef, 0, len(same))
			for _, path := range same {
				files = append(files, FileRef{Path: path, Bytes: key.size})
			}
			result.Groups = append(result.Groups, Group{Size: key.size, Hash: sum, Files: files})
			result.DuplicateBytes += key.size * int64(len(same)-1)
		}
	}

	sort.Slice(result.Groups, func(i, j int) bool {
		wasteI := result.Groups[i].Size * int64(len(result.Groups[i].Files)-1)
		wasteJ := result.Groups[j].Size * int64(len(result.Groups[j].Files)-1)
		if wasteI == wasteJ {
			return result.Groups[i].Size > result.Groups[j].Size
		}
		return wasteI > wasteJ
	})
	result.DurationMS = time.Since(start).Milliseconds()
	return result, nil
}
```

- [ ] **Step 4: 运行测试，确认通过**

```bash
go test ./internal/duplicates -v
```

Expected: 全部 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/duplicates
git commit -m "feat: 三段式重复文件检测

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 12: Wails 绑定层与占位前端

**Files:**
- Modify: `app.go`（整体替换模板）
- Modify: `main.go`（确认窗口参数与生命周期）
- Modify: `frontend/src/App.vue`（替换为占位页，移除模板 Greet 调用）
- Create: `app_test.go`

**Interfaces:**
- Consumes: 全部 `internal/*` 包；`assets.Rules`
- Produces（前端可见的绑定方法）：
  - `GetConfig() (config.Config, error)`
  - `GetConfigWarning() string`
  - `SaveConfig(cfg config.Config) (config.Config, error)`
  - `GetRules() ([]cleaner.Rule, error)`
  - `ScanJunk(categories []string) (cleaner.ScanResult, error)`
  - `CancelScan() error`
  - `CancelLargeFiles() error`
  - `CancelDuplicates() error`
  - `CleanJunk(ruleIDs []string) (cleaner.CleanReport, error)`
  - `ScanLargeFiles(req LargeFilesRequest) (largefiles.Result, error)`
  - `ScanDuplicates(req DuplicatesRequest) (duplicates.Result, error)`
  - `DeleteFiles(paths []string) (cleaner.CleanReport, error)`
  - `GetAdminStatus() bool`
  - `RelaunchElevated() error`
  - `ListDrives() ([]string, error)`
  - `OpenInExplorer(path string) error`
  - `OpenLogFolder() error`
  - 事件：`scan:progress`、`scan:done`、`largefiles:progress`、`duplicates:progress`

- [ ] **Step 1: 写失败测试**

`app_test.go`：

```go
package main

import (
	"strings"
	"testing"
	"time"

	"trashcleanup/internal/cleaner"
	"trashcleanup/internal/config"
)

func TestNormalizeCustomRulesAssignsUniqueIDs(t *testing.T) {
	rules := normalizeCustomRules([]config.CustomRule{
		{Name: " 第一个 ", Paths: []string{"D:\\Cache"}},
		{Name: "第二个", Paths: []string{"D:\\Cache2"}},
		{ID: "user.1", Name: "保留", Paths: []string{"D:\\Cache3"}},
	})
	if len(rules) != 3 {
		t.Fatalf("got %d rules", len(rules))
	}
	if rules[0].Name != "第一个" || rules[1].Name != "第二个" {
		t.Fatalf("names not trimmed: %+v", rules)
	}
	if !strings.HasPrefix(rules[0].ID, "user.") || !strings.HasPrefix(rules[1].ID, "user.") {
		t.Fatalf("missing generated IDs: %+v", rules)
	}
	if rules[0].ID == rules[1].ID {
		t.Fatal("generated IDs must be unique")
	}
	if rules[2].ID != "user.1" {
		t.Fatalf("existing ID should be preserved, got %q", rules[2].ID)
	}
}

func TestBuildWarnings(t *testing.T) {
	rules := []cleaner.Rule{{ID: "admin", Name: "管理员项", RequiresAdmin: true, Enabled: true}}
	warnings := buildWarnings(false, rules, []string{"chrome.exe"})
	if len(warnings) != 2 {
		t.Fatalf("got %d warnings: %v", len(warnings), warnings)
	}
	joined := strings.Join(warnings, "|")
	if !strings.Contains(joined, "chrome.exe") || !strings.Contains(joined, "管理员") {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if got := buildWarnings(true, rules, nil); len(got) != 0 {
		t.Fatalf("admin should not get privilege warning: %v", got)
	}
}

func TestSessionAllowList(t *testing.T) {
	app := NewApp()
	path := `C:\Temp\movie.mp4`
	app.addSessionPaths([]string{path})
	if !app.sessionAllows(path, time.Now()) {
		t.Fatal("recently scanned file should be allowed")
	}
	if app.sessionAllows(path, time.Now().Add(2*time.Hour)) {
		t.Fatal("expired file should not be allowed")
	}
	if app.sessionAllows(`C:\Temp\other.mp4`, time.Now()) {
		t.Fatal("unknown file should not be allowed")
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

```bash
go test . -run TestNormalize -v
```

Expected: FAIL，编译错误 `undefined: normalizeCustomRules`。

- [ ] **Step 3: 实现 App 绑定层**

`app.go`（整体替换模板内容）：

```go
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	ruleassets "trashcleanup/assets"
	"trashcleanup/internal/cleaner"
	"trashcleanup/internal/config"
	"trashcleanup/internal/duplicates"
	"trashcleanup/internal/largefiles"
	"trashcleanup/internal/safety"
	"trashcleanup/internal/winutil"
)

type LargeFilesRequest struct {
	Roots       []string `json:"roots"`
	ThresholdMB int      `json:"thresholdMB"`
}

type DuplicatesRequest struct {
	Roots     []string `json:"roots"`
	MinSizeMB int      `json:"minSizeMB"`
}

type App struct {
	ctx context.Context

	mu            sync.Mutex
	cfg           config.Config
	configWarning string
	policy        *safety.Policy
	logger        *config.Logger
	scanner       *cleaner.Scanner
	cleaner       *cleaner.Cleaner
	cancelScan       context.CancelFunc
	cancelLargeFiles context.CancelFunc
	cancelDuplicates context.CancelFunc
	activeTaskID     string
	scanSeq          atomic.Int64
	fileSession      map[string]time.Time
}

func NewApp() *App {
	return &App{fileSession: map[string]time.Time{}}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	cfg, err := config.Load()
	if err != nil {
		a.configWarning = err.Error()
	}
	a.cfg = cfg
	a.policy = safety.NewPolicy()
	dir, dirErr := config.Dir()
	if dirErr == nil {
		logger, loggerErr := config.NewLogger(dir, cfg.LogRetentionDays)
		if loggerErr == nil {
			a.logger = logger
			_ = logger.Prune(time.Now())
		} else {
			a.configWarning = joinWarning(a.configWarning, loggerErr.Error())
		}
	}
	a.scanner = cleaner.NewScanner(a.policy)
	a.cleaner = cleaner.NewCleaner(a.policy, a.logger)
}

func (a *App) shutdown(ctx context.Context) {
	a.mu.Lock()
	if a.cancelScan != nil {
		a.cancelScan()
		a.cancelScan = nil
	}
	if a.cancelLargeFiles != nil {
		a.cancelLargeFiles()
		a.cancelLargeFiles = nil
	}
	if a.cancelDuplicates != nil {
		a.cancelDuplicates()
		a.cancelDuplicates = nil
	}
	logger := a.logger
	a.mu.Unlock()
	if logger != nil {
		_ = logger.Prune(time.Now())
	}
}

func joinWarning(existing, next string) string {
	if existing == "" {
		return next
	}
	return existing + "；" + next
}

func (a *App) GetConfig() (config.Config, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg, nil
}

func (a *App) GetConfigWarning() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.configWarning
}

func (a *App) currentRulesLocked() ([]cleaner.Rule, error) {
	builtin, err := cleaner.LoadBuiltinRules(ruleassets.Rules)
	if err != nil {
		return nil, err
	}
	return cleaner.ApplyConfig(builtin, a.cfg)
}

func (a *App) GetRules() ([]cleaner.Rule, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.currentRulesLocked()
}

func normalizeCustomRules(rules []config.CustomRule) []config.CustomRule {
	now := time.Now().UnixNano()
	seen := map[string]bool{}
	out := make([]config.CustomRule, 0, len(rules))
	for i, rule := range rules {
		rule.Name = strings.TrimSpace(rule.Name)
		rule.ID = strings.TrimSpace(rule.ID)
		if !strings.HasPrefix(rule.ID, "user.") || seen[rule.ID] {
			rule.ID = fmt.Sprintf("user.%d.%d", now, i)
		}
		seen[rule.ID] = true
		for j := range rule.Paths {
			rule.Paths[j] = strings.TrimSpace(rule.Paths[j])
		}
		out = append(out, rule)
	}
	return out
}

func (a *App) validateCustomRulesLocked(cfg config.Config) error {
	builtin, err := cleaner.LoadBuiltinRules(ruleassets.Rules)
	if err != nil {
		return err
	}
	rules, err := cleaner.ApplyConfig(builtin, cfg)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		if rule.Builtin {
			continue
		}
		paths, err := cleaner.ExpandRulePaths(rule)
		if err != nil {
			return fmt.Errorf("自定义规则 %q: %w", rule.Name, err)
		}
		for _, path := range paths {
			if err := a.policy.ValidateRuleRoot(path, false); err != nil {
				return fmt.Errorf("自定义规则 %q: %w", rule.Name, err)
			}
		}
	}
	return nil
}

func (a *App) SaveConfig(cfg config.Config) (config.Config, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cfg = config.Normalize(cfg)
	cfg.CustomRules = normalizeCustomRules(cfg.CustomRules)
	if err := a.validateCustomRulesLocked(cfg); err != nil {
		return cfg, err
	}
	if err := config.Save(cfg); err != nil {
		return cfg, err
	}
	a.cfg = cfg
	if a.logger != nil {
		a.logger.SetRetentionDays(cfg.LogRetentionDays)
	}
	return cfg, nil
}

func buildWarnings(isAdmin bool, rules []cleaner.Rule, running []string) []string {
	var warnings []string
	if len(running) > 0 {
		warnings = append(warnings, fmt.Sprintf("以下程序正在运行，相关缓存可能被跳过：%s", strings.Join(running, "、")))
	}
	if !isAdmin {
		for _, rule := range rules {
			if rule.Enabled && rule.RequiresAdmin {
				warnings = append(warnings, "部分清理项需要管理员权限，点击“以管理员身份重启”后可清理。")
				break
			}
		}
	}
	return warnings
}

func (a *App) ScanJunk(categories []string) (cleaner.ScanResult, error) {
	taskID := fmt.Sprintf("scan-%d", a.scanSeq.Add(1))
	a.mu.Lock()
	if a.cancelScan != nil {
		a.cancelScan()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancelScan = cancel
	a.activeTaskID = taskID
	rules, err := a.currentRulesLocked()
	exclusions := append([]string{}, a.cfg.Exclusions...)
	a.mu.Unlock()
	if err != nil {
		cancel()
		return cleaner.ScanResult{}, err
	}
	var enabledRules []cleaner.Rule
	for _, rule := range rules {
		if rule.Enabled {
			enabledRules = append(enabledRules, rule)
		}
	}

	isAdmin := winutil.IsAdmin()
	var progressMu sync.Mutex
	var lastEmit time.Time
	result, err := a.scanner.Scan(ctx, enabledRules, cleaner.ScanOptions{
		Categories: categories,
		IsAdmin:    isAdmin,
		Exclusions: exclusions,
	}, func(p cleaner.Progress) {
		progressMu.Lock()
		defer progressMu.Unlock()
		now := time.Now()
		if now.Sub(lastEmit) < 100*time.Millisecond {
			return
		}
		lastEmit = now
		p.TaskID = taskID
		runtime.EventsEmit(a.ctx, "scan:progress", p)
	})
	cancel()

	a.mu.Lock()
	if a.activeTaskID == taskID {
		a.cancelScan = nil
		a.activeTaskID = ""
	}
	a.mu.Unlock()
	if err != nil {
		return result, err
	}

	running, _ := winutil.RunningProcesses([]string{"chrome.exe", "msedge.exe", "firefox.exe", "discord.exe", "Code.exe"})
	result.TaskID = taskID
	result.Warnings = buildWarnings(isAdmin, enabledRules, running)
	runtime.EventsEmit(a.ctx, "scan:done", map[string]string{"taskId": taskID})
	return result, nil
}

func (a *App) CancelScan() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancelScan != nil {
		a.cancelScan()
	}
	return nil
}

func (a *App) CancelLargeFiles() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancelLargeFiles != nil {
		a.cancelLargeFiles()
	}
	return nil
}

func (a *App) CancelDuplicates() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancelDuplicates != nil {
		a.cancelDuplicates()
	}
	return nil
}

func (a *App) CleanJunk(ruleIDs []string) (cleaner.CleanReport, error) {
	a.mu.Lock()
	rules, err := a.currentRulesLocked()
	exclusions := append([]string{}, a.cfg.Exclusions...)
	logger := a.logger
	a.mu.Unlock()
	if err != nil {
		return cleaner.CleanReport{}, err
	}
	isAdmin := winutil.IsAdmin()
	report, err := a.cleaner.Clean(a.ctx, rules, ruleIDs, cleaner.CleanOptions{
		IsAdmin:    isAdmin,
		Exclusions: exclusions,
	})
	if err != nil {
		return report, err
	}
	if logger != nil {
		_ = logger.Prune(time.Now())
	}
	return report, nil
}

func (a *App) ScanLargeFiles(req LargeFilesRequest) (largefiles.Result, error) {
	a.mu.Lock()
	if a.cancelLargeFiles != nil {
		a.cancelLargeFiles()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancelLargeFiles = cancel
	policy := a.policy
	exclusions := append([]string{}, a.cfg.Exclusions...)
	a.mu.Unlock()
	defer func() {
		cancel()
		a.mu.Lock()
		a.cancelLargeFiles = nil
		a.mu.Unlock()
	}()

	result, err := largefiles.Scan(ctx, policy, largefiles.Options{
		Roots:          req.Roots,
		ThresholdBytes: int64(req.ThresholdMB) * 1024 * 1024,
		Exclusions:     exclusions,
	}, func(p largefiles.Progress) {
		runtime.EventsEmit(a.ctx, "largefiles:progress", p)
	})
	if err != nil {
		return result, err
	}
	paths := make([]string, 0, len(result.Files))
	for _, file := range result.Files {
		paths = append(paths, file.Path)
	}
	a.addSessionPaths(paths)
	return result, nil
}

func (a *App) ScanDuplicates(req DuplicatesRequest) (duplicates.Result, error) {
	a.mu.Lock()
	if a.cancelDuplicates != nil {
		a.cancelDuplicates()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancelDuplicates = cancel
	policy := a.policy
	exclusions := append([]string{}, a.cfg.Exclusions...)
	a.mu.Unlock()
	defer func() {
		cancel()
		a.mu.Lock()
		a.cancelDuplicates = nil
		a.mu.Unlock()
	}()

	result, err := duplicates.Scan(ctx, policy, duplicates.Options{
		Roots:        req.Roots,
		MinSizeBytes: int64(req.MinSizeMB) * 1024 * 1024,
		Exclusions:   exclusions,
	}, func(p duplicates.Progress) {
		runtime.EventsEmit(a.ctx, "duplicates:progress", p)
	})
	if err != nil {
		return result, err
	}
	paths := make([]string, 0)
	for _, group := range result.Groups {
		for _, file := range group.Files {
			paths = append(paths, file.Path)
		}
	}
	a.addSessionPaths(paths)
	return result, nil
}

func (a *App) addSessionPaths(paths []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for path, added := range a.fileSession {
		if now.Sub(added) > time.Hour {
			delete(a.fileSession, path)
		}
	}
	if len(a.fileSession)+len(paths) > 10000 {
		a.fileSession = map[string]time.Time{}
	}
	for _, path := range paths {
		canonical, err := safety.CanonicalPath(path)
		if err != nil {
			continue
		}
		a.fileSession[canonical] = now
	}
}

func (a *App) sessionAllows(canonical string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	added, ok := a.fileSession[canonical]
	return ok && now.Sub(added) <= time.Hour
}

func addReportError(report *cleaner.CleanReport, err error) {
	if err == nil || len(report.Errors) >= 20 {
		return
	}
	report.Errors = append(report.Errors, err.Error())
}

func addReportSkipped(report *cleaner.CleanReport, path, reason string, size int64) {
	report.SkippedCount++
	if len(report.Skipped) < 200 {
		report.Skipped = append(report.Skipped, cleaner.SkippedItem{Path: path, Reason: reason, Bytes: size})
	}
}

func (a *App) DeleteFiles(paths []string) (cleaner.CleanReport, error) {
	start := time.Now()
	report := cleaner.CleanReport{Skipped: []cleaner.SkippedItem{}, Errors: []string{}}
	a.mu.Lock()
	policy := a.policy
	logger := a.logger
	a.mu.Unlock()

	seen := map[string]bool{}
	for _, raw := range paths {
		if a.ctx.Err() != nil {
			report.Canceled = true
			break
		}
		canonical, err := safety.CanonicalPath(raw)
		if err != nil {
			addReportError(&report, err)
			continue
		}
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		if !a.sessionAllows(canonical, time.Now()) {
			addReportSkipped(&report, canonical, "文件不在本次扫描结果中", 0)
			continue
		}
		if err := policy.ValidateStandaloneFile(canonical); err != nil {
			addReportSkipped(&report, canonical, err.Error(), 0)
			continue
		}
		info, err := os.Lstat(canonical)
		if err != nil {
			addReportSkipped(&report, canonical, err.Error(), 0)
			continue
		}
		if err := os.Remove(canonical); err != nil {
			addReportSkipped(&report, canonical, err.Error(), info.Size())
			if logger != nil {
				logger.LogClean("user.files", canonical, info.Size(), "skipped", err.Error())
			}
			continue
		}
		report.FreedBytes += info.Size()
		report.DeletedFiles++
		report.DeletedEntries++
		if logger != nil {
			logger.LogClean("user.files", canonical, info.Size(), "deleted", "")
		}
		a.mu.Lock()
		delete(a.fileSession, canonical)
		a.mu.Unlock()
	}
	report.DurationMS = time.Since(start).Milliseconds()
	return report, nil
}

func (a *App) GetAdminStatus() bool {
	return winutil.IsAdmin()
}

func (a *App) RelaunchElevated() error {
	if err := winutil.RelaunchElevated(); err != nil {
		return err
	}
	runtime.Quit(a.ctx)
	return nil
}

func (a *App) ListDrives() ([]string, error) {
	return winutil.ListDrives()
}

func (a *App) OpenInExplorer(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	return exec.Command("explorer.exe", "/select,"+path).Start()
}

func (a *App) OpenLogFolder() error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}
	return exec.Command("explorer.exe", logDir).Start()
}
```

- [ ] **Step 4: 替换前端占位页**

`frontend/src/App.vue`：

```vue
<script setup lang="ts">
</script>

<template>
  <main style="font-family: system-ui, sans-serif; padding: 40px;">
    <h1>TrashCleanup</h1>
    <p>界面正在搭建中。</p>
  </main>
</template>
```

保留 `frontend/src/main.ts` 与模板样式；删除或忽略模板中不再引用的 `HelloWorld.vue`。

- [ ] **Step 5: 运行后端测试与构建**

```bash
cd frontend
npm run build
cd ..
go test ./...
wails build
ls -l build/bin/TrashCleanup.exe
```

Expected: Go 测试全部 PASS；`wails build` 成功并重新生成 `frontend/wailsjs` 绑定；启动 exe 显示占位页。

- [ ] **Step 6: 提交**

```bash
git add app.go app_test.go main.go frontend
git commit -m "feat: Wails 绑定层、会话文件白名单与占位前端

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 13: 前端基础、布局与概览页

**Files:**
- Modify: `frontend/package.json`, `frontend/index.html`, `frontend/src/main.ts`, `frontend/src/App.vue`
- Create: `frontend/src/router.ts`, `frontend/src/lib/format.ts`, `frontend/src/stores/app.ts`, `frontend/src/styles/main.css`
- Create: `frontend/src/components/AppSidebar.vue`, `ScanRing.vue`, `CategoryCard.vue`, `ConfirmDialog.vue`, `CleanReportCard.vue`
- Create: `frontend/src/views/OverviewView.vue`, `CategoryView.vue`（占位）, `LargeFilesView.vue`（占位）, `DuplicatesView.vue`（占位）, `SettingsView.vue`（占位）

**Interfaces:**
- Consumes: 生成的绑定 `frontend/wailsjs/go/main/App`、`frontend/wailsjs/go/models`、`frontend/wailsjs/runtime/runtime`
- Produces: 可运行的概览页（扫描、分类选择、确认清理、结果展示）；占位路由页面供后续任务替换。

- [ ] **Step 1: 安装前端依赖**

```bash
cd frontend
npm install pinia vue-router lucide-vue-next
npm install -D vue-tsc
```

确认 `package.json` 的 `scripts.build` 为：

```json
"build": "vue-tsc --noEmit && vite build"
```

若不同，改为上述值。

- [ ] **Step 2: 确认 Wails 绑定已生成**

```bash
ls frontend/wailsjs/go/main/App.d.ts frontend/wailsjs/go/models.ts
```

Expected: 两个文件存在（由 Task 12 的 `wails build` 生成）。若不存在，在仓库根目录运行 `wails build` 后重试。

- [ ] **Step 3: 创建格式化工具与状态仓库**

`frontend/src/lib/format.ts`：

```ts
export function formatBytes(bytes: number): string {
  if (!bytes || bytes < 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index += 1;
  }
  const digits = value >= 100 || index === 0 ? 0 : 1;
  return `${value.toFixed(digits)} ${units[index]}`;
}

export function formatCount(value: number): string {
  return new Intl.NumberFormat("zh-CN").format(value ?? 0);
}

export function formatDate(value: string | Date): string {
  const date = typeof value === "string" ? new Date(value) : value;
  if (!date || Number.isNaN(date.getTime())) return "-";
  return date.toLocaleString("zh-CN", { hour12: false });
}

export function formatDuration(ms: number): string {
  if (!ms || ms < 1000) return `${ms ?? 0} ms`;
  const seconds = ms / 1000;
  if (seconds < 60) return `${seconds.toFixed(1)} 秒`;
  return `${Math.floor(seconds / 60)} 分 ${Math.round(seconds % 60)} 秒`;
}
```

`frontend/src/stores/app.ts`：

```ts
import { defineStore } from "pinia";
import {
  CancelScan,
  CleanJunk,
  GetAdminStatus,
  GetConfig,
  GetConfigWarning,
  GetRules,
  RelaunchElevated,
  SaveConfig,
  ScanJunk,
} from "../../wailsjs/go/main/App";
import type { cleaner, config } from "../../wailsjs/go/models";

interface AppState {
  config: config.Config | null;
  rules: cleaner.Rule[];
  admin: boolean;
  warning: string;
  scanning: boolean;
  scanResult: cleaner.ScanResult | null;
  progress: cleaner.Progress | null;
  cleaning: boolean;
  lastReport: cleaner.CleanReport | null;
}

export const useAppStore = defineStore("app", {
  state: (): AppState => ({
    config: null,
    rules: [],
    admin: false,
    warning: "",
    scanning: false,
    scanResult: null,
    progress: null,
    cleaning: false,
    lastReport: null,
  }),
  actions: {
    async init() {
      try {
        this.warning = await GetConfigWarning();
        this.config = await GetConfig();
      } catch (error) {
        this.warning = String(error);
        this.config = null;
      }
      try {
        this.rules = await GetRules();
      } catch (error) {
        this.warning = this.warning ? `${this.warning}；${String(error)}` : String(error);
      }
      try {
        this.admin = await GetAdminStatus();
      } catch {
        this.admin = false;
      }
      this.applyTheme();
    },
    applyTheme() {
      const theme = this.config?.theme ?? "system";
      const prefersDark = window.matchMedia("(prefers-color-scheme: dark)").matches;
      const dark = theme === "dark" || (theme === "system" && prefersDark);
      document.documentElement.dataset.theme = dark ? "dark" : "light";
    },
    async saveConfig(patch: Partial<config.Config>) {
      if (!this.config) return null;
      const next = { ...this.config, ...patch } as config.Config;
      this.config = await SaveConfig(next);
      this.rules = await GetRules();
      this.applyTheme();
      return this.config;
    },
    async scan(categories: string[] = []) {
      if (this.scanning) return;
      this.scanning = true;
      this.scanResult = null;
      this.progress = null;
      try {
        this.scanResult = await ScanJunk(categories);
      } finally {
        this.scanning = false;
        this.progress = null;
      }
    },
    async cancelScan() {
      await CancelScan();
    },
    async clean(ruleIds: string[]) {
      this.cleaning = true;
      try {
        this.lastReport = await CleanJunk(ruleIds);
        this.scanResult = null;
        return this.lastReport;
      } finally {
        this.cleaning = false;
      }
    },
    async elevate() {
      await RelaunchElevated();
    },
  },
});
```

- [ ] **Step 4: 创建路由、入口与应用外壳**

`frontend/src/router.ts`：

```ts
import { createRouter, createWebHashHistory } from "vue-router";
import OverviewView from "./views/OverviewView.vue";
import CategoryView from "./views/CategoryView.vue";
import LargeFilesView from "./views/LargeFilesView.vue";
import DuplicatesView from "./views/DuplicatesView.vue";
import SettingsView from "./views/SettingsView.vue";

export default createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: "/", name: "overview", component: OverviewView },
    { path: "/category/:id", name: "category", component: CategoryView, props: true },
    { path: "/large-files", name: "large-files", component: LargeFilesView },
    { path: "/duplicates", name: "duplicates", component: DuplicatesView },
    { path: "/settings", name: "settings", component: SettingsView },
  ],
});
```

`frontend/src/main.ts`：

```ts
import { createApp } from "vue";
import { createPinia } from "pinia";
import App from "./App.vue";
import router from "./router";
import "./styles/main.css";

createApp(App).use(createPinia()).use(router).mount("#app");
```

`frontend/index.html`：将 `<html>` 的 `lang` 改为 `zh-CN`，`<title>` 改为 `TrashCleanup 垃圾清理`。

`frontend/src/App.vue`：

```vue
<script setup lang="ts">
import { onMounted, onUnmounted } from "vue";
import { EventsOff, EventsOn } from "../wailsjs/runtime/runtime";
import type { cleaner } from "../wailsjs/go/models";
import AppSidebar from "./components/AppSidebar.vue";
import { useAppStore } from "./stores/app";

const store = useAppStore();
let media: MediaQueryList | null = null;
const onMediaChange = () => store.applyTheme();

onMounted(async () => {
  await store.init();
  EventsOn("scan:progress", (progress: cleaner.Progress) => {
    store.progress = progress;
  });
  media = window.matchMedia("(prefers-color-scheme: dark)");
  media.addEventListener("change", onMediaChange);
});

onUnmounted(() => {
  EventsOff("scan:progress");
  media?.removeEventListener("change", onMediaChange);
});
</script>

<template>
  <div class="app-shell">
    <AppSidebar />
    <main class="app-main">
      <div v-if="store.warning" class="banner warning">{{ store.warning }}</div>
      <RouterView />
    </main>
  </div>
</template>
```

- [ ] **Step 5: 创建公共组件**

`frontend/src/components/AppSidebar.vue`：

```vue
<script setup lang="ts">
import { ref } from "vue";
import { RouterLink, useRoute } from "vue-router";
import {
  AppWindow, Copy, FileSearch, Globe2, LayoutDashboard,
  Settings, ShieldAlert, ShieldCheck, Sparkles, Trash2,
} from "lucide-vue-next";
import { useAppStore } from "../stores/app";

const store = useAppStore();
const route = useRoute();
const elevateError = ref("");

const groups = [
  {
    title: "清理",
    items: [
      { label: "概览", to: "/", icon: LayoutDashboard, exact: true },
      { label: "系统垃圾", to: "/category/system", icon: Sparkles },
      { label: "浏览器缓存", to: "/category/browser", icon: Globe2 },
      { label: "应用缓存", to: "/category/app", icon: AppWindow },
    ],
  },
  {
    title: "工具",
    items: [
      { label: "大文件", to: "/large-files", icon: FileSearch },
      { label: "重复文件", to: "/duplicates", icon: Copy },
    ],
  },
];

function isActive(to: string, exact = false) {
  return exact ? route.path === to : route.path.startsWith(to);
}

async function elevate() {
  elevateError.value = "";
  try {
    await store.elevate();
  } catch (error) {
    elevateError.value = String(error);
  }
}
</script>

<template>
  <aside class="sidebar">
    <div class="brand">
      <span class="brand-mark"><Trash2 :size="20" /></span>
      <span class="brand-text">
        <strong>TrashCleanup</strong>
        <small>Windows 垃圾清理</small>
      </span>
    </div>

    <nav class="nav">
      <div v-for="group in groups" :key="group.title" class="nav-group">
        <p class="nav-title">{{ group.title }}</p>
        <RouterLink
          v-for="item in group.items"
          :key="item.to"
          :to="item.to"
          class="nav-item"
          :class="{ active: isActive(item.to, item.exact) }"
        >
          <component :is="item.icon" :size="17" />
          <span>{{ item.label }}</span>
        </RouterLink>
      </div>
    </nav>

    <div class="sidebar-footer">
      <RouterLink to="/settings" class="nav-item" :class="{ active: route.path === '/settings' }">
        <Settings :size="17" />
        <span>设置</span>
      </RouterLink>
      <div class="admin-badge" :class="{ elevated: store.admin }">
        <component :is="store.admin ? ShieldCheck : ShieldAlert" :size="16" />
        <span>{{ store.admin ? "管理员模式" : "普通权限" }}</span>
        <button v-if="!store.admin" class="btn small ghost" @click="elevate">提权</button>
      </div>
      <p v-if="elevateError" class="tiny muted">{{ elevateError }}</p>
    </div>
  </aside>
</template>
```

`frontend/src/components/ScanRing.vue`：

```vue
<script setup lang="ts">
import { computed } from "vue";
import { formatBytes } from "../lib/format";

const props = withDefaults(defineProps<{ bytes: number; scanning?: boolean }>(), {
  scanning: false,
});

const circumference = 2 * Math.PI * 86;
const offset = computed(() => (props.scanning ? circumference * 0.72 : circumference * 0.06));
</script>

<template>
  <div class="scan-ring" :class="{ scanning }">
    <svg viewBox="0 0 200 200" role="img" aria-label="可清理空间">
      <defs>
        <linearGradient id="ring-gradient" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="var(--primary)" />
          <stop offset="100%" stop-color="#38bdf8" />
        </linearGradient>
      </defs>
      <circle class="ring-track" cx="100" cy="100" r="86" />
      <circle
        class="ring-value"
        cx="100"
        cy="100"
        r="86"
        :stroke-dasharray="circumference"
        :stroke-dashoffset="offset"
      />
    </svg>
    <div class="ring-center">
      <strong>{{ formatBytes(bytes) }}</strong>
      <span>{{ scanning ? "正在扫描" : "可清理" }}</span>
    </div>
  </div>
</template>
```

`frontend/src/components/CategoryCard.vue`：

```vue
<script setup lang="ts">
import { formatBytes, formatCount } from "../lib/format";

defineProps<{
  name: string;
  description: string;
  size?: number;
  files?: number;
  checked: boolean;
  scanned: boolean;
  disabled?: boolean;
  adminRequired?: boolean;
}>();

const emit = defineEmits<{
  (event: "toggle"): void;
  (event: "open"): void;
}>();
</script>

<template>
  <div class="category-card" :class="{ selected: checked }">
    <button class="card-main" @click="emit('open')">
      <div class="card-head">
        <span class="card-name">{{ name }}</span>
        <span v-if="scanned" class="card-size">{{ formatBytes(size ?? 0) }}</span>
        <span v-else class="card-size muted">未扫描</span>
      </div>
      <p class="card-desc">{{ description }}</p>
      <div class="card-foot">
        <span v-if="scanned" class="muted">{{ formatCount(files ?? 0) }} 个文件</span>
        <span v-else class="muted">等待扫描</span>
        <span v-if="adminRequired" class="badge admin">部分需管理员</span>
      </div>
    </button>
    <label class="card-check" @click.stop>
      <input
        type="checkbox"
        :checked="checked"
        :disabled="disabled"
        @change="emit('toggle')"
      />
    </label>
  </div>
</template>
```

`frontend/src/components/ConfirmDialog.vue`：

```vue
<script setup lang="ts">
import { AlertTriangle } from "lucide-vue-next";

defineProps<{
  open: boolean;
  title: string;
  confirmText?: string;
  busy?: boolean;
}>();

const emit = defineEmits<{
  (event: "confirm"): void;
  (event: "cancel"): void;
}>();
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="modal-backdrop" @click.self="emit('cancel')">
      <div class="modal" role="dialog" aria-modal="true">
        <div class="modal-head">
          <AlertTriangle :size="20" />
          <h3>{{ title }}</h3>
        </div>
        <div class="modal-body">
          <slot />
        </div>
        <div class="modal-actions">
          <button class="btn ghost" :disabled="busy" @click="emit('cancel')">取消</button>
          <button class="btn danger" :disabled="busy" @click="emit('confirm')">
            {{ busy ? "处理中..." : (confirmText ?? "确认清理") }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
```

`frontend/src/components/CleanReportCard.vue`：

```vue
<script setup lang="ts">
import { CheckCircle2 } from "lucide-vue-next";
import type { cleaner } from "../../wailsjs/go/models";
import { formatBytes, formatCount, formatDuration } from "../lib/format";

defineProps<{ report: cleaner.CleanReport; title?: string }>();
</script>

<template>
  <div class="result-card report-card">
    <CheckCircle2 :size="20" />
    <div class="report-body">
      <strong>{{ title ?? "已释放" }} {{ formatBytes(report.freedBytes) }}</strong>
      <p class="muted">
        删除 {{ formatCount(report.deletedFiles) }} 个文件，跳过
        {{ formatCount(report.skippedCount) }} 项 ·
        {{ formatDuration(report.durationMs) }}
      </p>
      <p v-if="report.canceled" class="muted">操作已取消，已完成的部分仍然生效。</p>
      <details v-if="report.skipped?.length">
        <summary>查看跳过明细（{{ report.skipped.length }} / {{ report.skippedCount }}）</summary>
        <ul class="report-skipped">
          <li v-for="item in report.skipped" :key="item.path + item.reason">
            <span class="entry-path" :title="item.path">{{ item.path }}</span>
            <span class="muted">{{ item.reason }}</span>
          </li>
        </ul>
      </details>
      <p v-if="report.errors?.length" class="tiny muted">{{ report.errors.join("；") }}</p>
    </div>
  </div>
</template>
```

- [ ] **Step 6: 创建概览页与占位页面**

`frontend/src/views/OverviewView.vue`：

```vue
<script setup lang="ts">
import { computed, ref } from "vue";
import { useRouter } from "vue-router";
import { Loader2, ScanLine } from "lucide-vue-next";
import type { cleaner } from "../../wailsjs/go/models";
import CategoryCard from "../components/CategoryCard.vue";
import CleanReportCard from "../components/CleanReportCard.vue";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import ScanRing from "../components/ScanRing.vue";
import { useAppStore } from "../stores/app";
import { formatBytes, formatCount } from "../lib/format";

const store = useAppStore();
const router = useRouter();
const selected = ref<Set<string>>(new Set());
const showConfirm = ref(false);
const errorMessage = ref("");
const cleaning = ref(false);

const categories = [
  { id: "system", name: "系统垃圾", description: "临时文件、缩略图缓存、错误报告、回收站等" },
  { id: "browser", name: "浏览器缓存", description: "Chrome、Edge、Firefox 的网页缓存" },
  { id: "app", name: "应用缓存", description: "常用应用与开发工具的缓存目录" },
];

const resultFor = (id: string) => store.scanResult?.categories.find((category) => category.id === id);
const rulesFor = (id: string) =>
  resultFor(id)?.rules.filter((rule) => rule.ruleEnabled && rule.available) ?? [];
const adminRequiredFor = (id: string) =>
  resultFor(id)?.rules.some((rule) => rule.unavailableReason === "requires_admin") ?? false;

const selectedRuleResults = computed(() => {
  const rules: cleaner.RuleResult[] = [];
  for (const id of selected.value) {
    rules.push(...rulesFor(id));
  }
  return rules;
});
const selectedRuleIds = computed(() => selectedRuleResults.value.map((rule) => rule.ruleId));
const selectedBytes = computed(() =>
  selectedRuleResults.value.reduce((total, rule) => total + rule.bytes, 0),
);
const includesRecycleBin = computed(() =>
  selectedRuleResults.value.some((rule) => rule.action === "emptyRecycleBin"),
);
const totalBytes = computed(() => store.scanResult?.totalBytes ?? 0);
const totalFiles = computed(() => store.scanResult?.totalFiles ?? 0);
const warnings = computed(() => store.scanResult?.warnings ?? []);
const scanned = computed(() => store.scanResult !== null);

function toggleCategory(id: string) {
  const next = new Set(selected.value);
  if (next.has(id)) {
    next.delete(id);
  } else {
    next.add(id);
  }
  selected.value = next;
}

async function scan() {
  errorMessage.value = "";
  selected.value = new Set();
  try {
    await store.scan([]);
  } catch (error) {
    errorMessage.value = String(error);
  }
}

async function cancel() {
  try {
    await store.cancelScan();
  } catch (error) {
    errorMessage.value = String(error);
  }
}

function requestClean() {
  if (selectedRuleIds.value.length) {
    showConfirm.value = true;
  }
}

async function confirmClean() {
  errorMessage.value = "";
  cleaning.value = true;
  try {
    await store.clean(selectedRuleIds.value);
    showConfirm.value = false;
    selected.value = new Set();
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    cleaning.value = false;
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>垃圾清理</h1>
        <p class="muted">扫描并清理系统、浏览器与应用缓存</p>
      </div>
      <button v-if="!store.scanning" class="btn primary" @click="scan">
        <ScanLine :size="16" /> 扫描
      </button>
      <button v-else class="btn ghost" @click="cancel">
        <Loader2 class="spin" :size="16" /> 取消扫描
      </button>
    </header>

    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>
    <div v-if="store.scanResult?.canceled" class="banner warning">扫描已取消。</div>
    <div v-if="warnings.length" class="banner warning">
      <p v-for="warning in warnings" :key="warning">{{ warning }}</p>
    </div>

    <div class="hero">
      <ScanRing :bytes="totalBytes" :scanning="store.scanning" />
      <div class="hero-copy">
        <h2>{{ store.scanning ? "正在扫描..." : scanned ? "扫描完成" : "还没有扫描" }}</h2>
        <p v-if="store.scanning && store.progress" class="muted ellipsis">
          {{ store.progress.currentPath || "正在准备..." }}
        </p>
        <p v-else-if="scanned" class="muted">{{ formatCount(totalFiles) }} 个文件可清理</p>
        <p v-else class="muted">点击右上角“扫描”开始检查可清理内容</p>
        <p v-if="store.scanning && store.progress" class="progress-line">
          已扫描 {{ formatCount(store.progress.scannedFiles) }} 个文件 ·
          {{ formatBytes(store.progress.scannedBytes) }}
        </p>
      </div>
    </div>

    <div class="category-grid">
      <CategoryCard
        v-for="category in categories"
        :key="category.id"
        :name="category.name"
        :description="category.description"
        :size="resultFor(category.id)?.bytes"
        :files="resultFor(category.id)?.files"
        :scanned="scanned"
        :checked="selected.has(category.id)"
        :disabled="!rulesFor(category.id).length"
        :admin-required="adminRequiredFor(category.id)"
        @open="router.push('/category/' + category.id)"
        @toggle="toggleCategory(category.id)"
      />
    </div>

    <CleanReportCard v-if="store.lastReport" :report="store.lastReport" />

    <div v-if="selected.size" class="action-bar">
      <div>
        <strong>已选 {{ selected.size }} 个分类</strong>
        <span class="muted"> · {{ formatBytes(selectedBytes) }}</span>
      </div>
      <button class="btn danger" :disabled="cleaning || !selectedRuleIds.length" @click="requestClean">
        {{ cleaning ? "正在清理..." : "清理选中项" }}
      </button>
    </div>

    <ConfirmDialog
      :open="showConfirm"
      title="确认清理"
      :busy="cleaning"
      @cancel="showConfirm = false"
      @confirm="confirmClean"
    >
      <p>将永久删除以下内容：</p>
      <ul class="confirm-list">
        <li v-for="category in categories.filter((item) => selected.has(item.id))" :key="category.id">
          <span>{{ category.name }}</span>
          <strong>{{ formatBytes(resultFor(category.id)?.bytes ?? 0) }}</strong>
        </li>
      </ul>
      <p class="muted">共 {{ formatBytes(selectedBytes) }}，操作不可撤销。</p>
      <p v-if="includesRecycleBin" class="banner warning">回收站将被清空，其中的内容无法恢复。</p>
    </ConfirmDialog>
  </section>
</template>
```

占位页面（Task 14-17 会替换内容）：

`frontend/src/views/CategoryView.vue`：

```vue
<template>
  <section class="page">
    <header class="page-head">
      <div><h1>分类详情</h1><p class="muted">页面开发中</p></div>
    </header>
  </section>
</template>
```

`frontend/src/views/LargeFilesView.vue`、`DuplicatesView.vue`、`SettingsView.vue` 使用相同占位结构（标题分别为“大文件”“重复文件”“设置”）。

- [ ] **Step 7: 创建全局样式**

`frontend/src/styles/main.css`：

```css
:root {
  --bg: #f3f6fa;
  --surface: #ffffff;
  --surface-2: #f8fafc;
  --text: #16202c;
  --muted: #64748b;
  --border: #e2e8f0;
  --primary: #0f9b8e;
  --primary-strong: #0b7f75;
  --primary-soft: #e6f7f5;
  --danger: #dc2626;
  --danger-soft: #fef2f2;
  --warning: #b45309;
  --warning-soft: #fff7ed;
  --shadow: 0 10px 30px rgba(15, 23, 42, 0.06);
  --radius: 16px;
}

:root[data-theme="dark"] {
  --bg: #0f1720;
  --surface: #16202b;
  --surface-2: #1c2836;
  --text: #e7eef6;
  --muted: #94a3b8;
  --border: #263548;
  --primary: #2dd4bf;
  --primary-strong: #14b8a6;
  --primary-soft: #123b38;
  --danger: #f87171;
  --danger-soft: #3a1d1d;
  --warning: #fbbf24;
  --warning-soft: #3a2d15;
  --shadow: 0 10px 30px rgba(0, 0, 0, 0.35);
}

* { box-sizing: border-box; }
html, body, #app { height: 100%; margin: 0; }
body {
  font-family: "Segoe UI", "Microsoft YaHei", system-ui, sans-serif;
  background: var(--bg);
  color: var(--text);
  font-size: 14px;
}
button, input, select, textarea { font: inherit; color: inherit; }
button { cursor: pointer; }
h1, h2, h3, p { margin-top: 0; }
.muted { color: var(--muted); }
.tiny { font-size: 12px; }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
.ellipsis { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 620px; }

.app-shell { display: flex; height: 100vh; overflow: hidden; }
.app-main { flex: 1; overflow-y: auto; padding: 28px 34px 48px; }
.page { max-width: 1080px; margin: 0 auto; }
.page-head {
  display: flex; align-items: flex-end; justify-content: space-between;
  gap: 16px; margin-bottom: 22px;
}
.page-head h1 { margin-bottom: 6px; font-size: 26px; letter-spacing: -0.02em; }
.page-head .btn { display: inline-flex; align-items: center; gap: 8px; }

.sidebar {
  width: 228px; flex-shrink: 0; display: flex; flex-direction: column;
  background: var(--surface); border-right: 1px solid var(--border); padding: 20px 14px;
}
.brand { display: flex; align-items: center; gap: 10px; padding: 4px 8px 20px; }
.brand-mark {
  width: 38px; height: 38px; display: grid; place-items: center;
  border-radius: 12px; background: var(--primary); color: #fff;
}
.brand-text { display: flex; flex-direction: column; line-height: 1.2; }
.brand-text strong { font-size: 15px; }
.brand-text small { color: var(--muted); font-size: 11px; margin-top: 3px; }
.nav { flex: 1; }
.nav-group { margin-bottom: 18px; }
.nav-title {
  margin: 0 0 6px 12px; font-size: 11px; letter-spacing: 0.08em;
  text-transform: uppercase; color: var(--muted);
}
.nav-item {
  display: flex; align-items: center; gap: 10px; padding: 9px 12px;
  margin-bottom: 2px; border-radius: 10px; color: var(--muted);
  text-decoration: none; transition: 0.15s ease;
}
.nav-item:hover { background: var(--surface-2); color: var(--text); }
.nav-item.active { background: var(--primary-soft); color: var(--primary-strong); font-weight: 600; }
.sidebar-footer { border-top: 1px solid var(--border); padding-top: 12px; }
.admin-badge {
  display: flex; align-items: center; gap: 8px; margin-top: 10px;
  padding: 10px 12px; border-radius: 10px; background: var(--surface-2);
  color: var(--muted); font-size: 12px;
}
.admin-badge.elevated { color: var(--primary-strong); }
.admin-badge .btn { margin-left: auto; }

.btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 6px;
  border: 1px solid transparent; border-radius: 10px; padding: 9px 16px;
  background: var(--surface); transition: 0.15s ease;
}
.btn:hover { transform: translateY(-1px); }
.btn:disabled { opacity: 0.5; cursor: not-allowed; transform: none; }
.btn.primary { background: var(--primary); color: #fff; }
.btn.primary:hover { background: var(--primary-strong); }
.btn.ghost { border-color: var(--border); background: transparent; }
.btn.danger { background: var(--danger); color: #fff; }
.btn.small { padding: 5px 10px; font-size: 12px; border-radius: 8px; }

.banner {
  border-radius: 12px; padding: 12px 16px; margin-bottom: 16px;
  border: 1px solid var(--border); background: var(--surface);
}
.banner p { margin: 0 0 4px; }
.banner p:last-child { margin-bottom: 0; }
.banner.warning { background: var(--warning-soft); border-color: var(--warning); color: var(--warning); }
.banner.danger { background: var(--danger-soft); border-color: var(--danger); color: var(--danger); }

.hero {
  display: flex; align-items: center; gap: 36px; padding: 30px 34px;
  background: var(--surface); border: 1px solid var(--border);
  border-radius: var(--radius); box-shadow: var(--shadow); margin-bottom: 22px;
}
.scan-ring { position: relative; width: 190px; height: 190px; flex-shrink: 0; }
.scan-ring svg { width: 100%; height: 100%; transform: rotate(-90deg); }
.ring-track { fill: none; stroke: var(--surface-2); stroke-width: 14; }
.ring-value {
  fill: none; stroke: url(#ring-gradient); stroke-width: 14;
  stroke-linecap: round; transition: stroke-dashoffset 0.6s ease;
}
.scan-ring.scanning .ring-value { animation: breathe 1.8s ease-in-out infinite; }
@keyframes breathe { 50% { opacity: 0.55; } }
.ring-center {
  position: absolute; inset: 0; display: flex; flex-direction: column;
  align-items: center; justify-content: center; gap: 4px;
}
.ring-center strong { font-size: 28px; letter-spacing: -0.02em; }
.ring-center span { color: var(--muted); font-size: 12px; }
.hero-copy h2 { margin-bottom: 8px; font-size: 20px; }
.progress-line { margin-top: 12px; font-size: 12px; color: var(--muted); }

.category-grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: 14px; }
.category-card {
  position: relative; display: flex; background: var(--surface);
  border: 1px solid var(--border); border-radius: var(--radius);
  box-shadow: var(--shadow); transition: 0.15s ease;
}
.category-card:hover { transform: translateY(-2px); border-color: var(--primary); }
.category-card.selected { border-color: var(--primary); background: var(--primary-soft); }
.card-main { flex: 1; text-align: left; background: none; border: none; padding: 18px; }
.card-head { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; padding-right: 26px; }
.card-name { font-weight: 600; font-size: 15px; }
.card-size { font-weight: 600; color: var(--primary-strong); }
.card-desc { margin: 8px 0 14px; color: var(--muted); font-size: 12px; line-height: 1.5; }
.card-foot { display: flex; align-items: center; gap: 8px; font-size: 12px; }
.card-check { position: absolute; top: 14px; right: 14px; display: block; }
.card-check input { width: 18px; height: 18px; accent-color: var(--primary); }
.badge {
  display: inline-flex; align-items: center; padding: 2px 8px;
  border-radius: 999px; font-size: 11px; background: var(--surface-2);
  color: var(--muted);
}
.badge.admin { background: var(--warning-soft); color: var(--warning); }

.result-card {
  display: flex; align-items: center; gap: 14px; margin-top: 18px;
  padding: 16px 18px; background: var(--surface); border: 1px solid var(--border);
  border-radius: var(--radius);
}
.result-card p { margin: 4px 0 0; }
.report-card { align-items: flex-start; }
.report-body { flex: 1; }
.report-body details { margin-top: 8px; font-size: 12px; }
.report-skipped {
  list-style: none; padding: 8px 0 0; margin: 0;
  max-height: 220px; overflow: auto;
}
.report-skipped li { display: flex; justify-content: space-between; gap: 16px; padding: 4px 0; }
.action-bar {
  position: sticky; bottom: 16px; display: flex; align-items: center;
  justify-content: space-between; gap: 16px; margin-top: 20px;
  padding: 14px 18px; background: var(--surface); border: 1px solid var(--border);
  border-radius: var(--radius); box-shadow: var(--shadow);
}

.modal-backdrop {
  position: fixed; inset: 0; background: rgba(15, 23, 42, 0.45);
  display: grid; place-items: center; padding: 20px; z-index: 50;
}
.modal {
  width: min(480px, 100%); background: var(--surface); border-radius: var(--radius);
  box-shadow: var(--shadow); overflow: hidden;
}
.modal-head { display: flex; align-items: center; gap: 10px; padding: 20px 22px 0; }
.modal-head h3 { margin: 0; font-size: 17px; }
.modal-body { padding: 14px 22px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 10px; padding: 0 22px 20px; }
.confirm-list { list-style: none; padding: 0; margin: 10px 0; }
.confirm-list li { display: flex; justify-content: space-between; padding: 6px 0; border-bottom: 1px solid var(--border); }
.confirm-list li:last-child { border-bottom: none; }

.empty-state { padding: 60px 20px; text-align: center; color: var(--muted); }
@media (max-width: 980px) {
  .sidebar { width: 190px; }
  .app-main { padding: 20px; }
  .category-grid { grid-template-columns: 1fr; }
  .hero { flex-direction: column; text-align: center; gap: 18px; }
}
```

- [ ] **Step 8: 构建并手动验证**

```bash
cd frontend
npm run build
cd ..
wails build
```

Expected: TypeScript 检查与构建成功。运行 `build/bin/TrashCleanup.exe`，手动确认：

1. 左侧导航显示概览、系统垃圾、浏览器缓存、应用缓存、大文件、重复文件、设置。
2. 点击“扫描”后出现进度路径与文件计数，扫描结束后显示总大小和三张分类卡片。
3. 勾选分类后出现底部操作栏，确认弹窗列出分类与总大小。
4. 点击清理后显示释放空间结果。

- [ ] **Step 9: 提交**

```bash
git add frontend
git commit -m "feat: 前端布局、状态管理与概览页

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 14: 分类详情页

**Files:**
- Modify: `frontend/src/views/CategoryView.vue`
- Modify: `frontend/src/styles/main.css`

**Interfaces:**
- Consumes: `useAppStore`（scanResult、clean、scan、elevate）、`ConfirmDialog`、`formatBytes/formatCount`
- Produces: `/category/:id` 页面，支持按规则勾选、展开明细、确认清理。

- [ ] **Step 1: 实现分类详情页**

`frontend/src/views/CategoryView.vue`：

```vue
<script setup lang="ts">
import { computed, ref } from "vue";
import { useRouter } from "vue-router";
import { ChevronDown, ScanLine, ShieldAlert } from "lucide-vue-next";
import type { cleaner } from "../../wailsjs/go/models";
import CleanReportCard from "../components/CleanReportCard.vue";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import { useAppStore } from "../stores/app";
import { formatBytes, formatCount } from "../lib/format";

const props = defineProps<{ id: string }>();
const store = useAppStore();
const router = useRouter();
const selected = ref<Set<string>>(new Set());
const expanded = ref<Set<string>>(new Set());
const showConfirm = ref(false);
const errorMessage = ref("");
const cleaning = ref(false);

const names: Record<string, string> = {
  system: "系统垃圾",
  browser: "浏览器缓存",
  app: "应用缓存",
};
const categoryName = computed(() => names[props.id] ?? "分类详情");
const category = computed(() =>
  store.scanResult?.categories.find((item) => item.id === props.id),
);
const rules = computed<cleaner.RuleResult[]>(() => category.value?.rules ?? []);
const sortedRules = computed(() =>
  [...rules.value].sort((left, right) => right.bytes - left.bytes),
);
const selectableIds = computed(() =>
  sortedRules.value.filter((rule) => rule.ruleEnabled && rule.available).map((rule) => rule.ruleId),
);
const selectedRules = computed(() =>
  sortedRules.value.filter((rule) => selected.value.has(rule.ruleId)),
);
const selectedBytes = computed(() =>
  selectedRules.value.reduce((total, rule) => total + rule.bytes, 0),
);
const includesRecycleBin = computed(() =>
  selectedRules.value.some((rule) => rule.action === "emptyRecycleBin"),
);
const allSelected = computed(
  () => selectableIds.value.length > 0 && selectableIds.value.every((id) => selected.value.has(id)),
);

function toggleRule(id: string) {
  const next = new Set(selected.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  selected.value = next;
}

function toggleAll() {
  const next = new Set(selected.value);
  if (allSelected.value) {
    for (const id of selectableIds.value) next.delete(id);
  } else {
    for (const id of selectableIds.value) next.add(id);
  }
  selected.value = next;
}

function toggleExpand(id: string) {
  const next = new Set(expanded.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  expanded.value = next;
}

function riskLabel(risk: string) {
  if (risk === "high") return "高风险";
  if (risk === "medium") return "中风险";
  return "低风险";
}

async function rescan() {
  errorMessage.value = "";
  try {
    await store.scan([]);
  } catch (error) {
    errorMessage.value = String(error);
  }
}

async function elevate() {
  errorMessage.value = "";
  try {
    await store.elevate();
  } catch (error) {
    errorMessage.value = String(error);
  }
}

function requestClean() {
  if (selectedRules.value.length) showConfirm.value = true;
}

async function confirmClean() {
  errorMessage.value = "";
  cleaning.value = true;
  try {
    await store.clean(Array.from(selected.value));
    showConfirm.value = false;
    selected.value = new Set();
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    cleaning.value = false;
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>{{ categoryName }}</h1>
        <p class="muted">勾选要清理的项目，确认后永久删除</p>
      </div>
      <button class="btn ghost" @click="router.push('/')">返回概览</button>
    </header>

    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>

    <div v-if="rules.some((rule) => rule.unavailableReason === 'requires_admin') && !store.admin" class="banner warning">
      部分项目需要管理员权限。
      <button class="btn small ghost" @click="elevate">以管理员身份重启</button>
    </div>

    <div v-if="!store.scanResult" class="empty-state">
      <p>还没有扫描结果。</p>
      <button class="btn primary" @click="rescan"><ScanLine :size="16" /> 立即扫描</button>
      <CleanReportCard
        v-if="store.lastReport"
        :report="store.lastReport"
        title="上次清理释放"
      />
    </div>

    <template v-else>
      <div class="toolbar">
        <label class="select-all">
          <input type="checkbox" :checked="allSelected" @change="toggleAll" />
          全选可清理项
        </label>
        <span class="muted">
          共 {{ formatBytes(category?.bytes ?? 0) }} · {{ formatCount(category?.files ?? 0) }} 个文件
        </span>
      </div>

      <div v-if="!rules.length" class="empty-state">该分类没有可用规则。</div>

      <div class="rule-list">
        <div
          v-for="rule in sortedRules"
          :key="rule.ruleId"
          class="rule-row"
          :class="{ disabled: !rule.available || !rule.ruleEnabled }"
        >
          <input
            type="checkbox"
            :checked="selected.has(rule.ruleId)"
            :disabled="!rule.available || !rule.ruleEnabled"
            @change="toggleRule(rule.ruleId)"
          />
          <div class="rule-info">
            <div class="rule-title">
              <strong>{{ rule.name }}</strong>
              <span class="badge">{{ riskLabel(rule.risk) }}</span>
              <span v-if="rule.unavailableReason === 'requires_admin'" class="badge admin">
                <ShieldAlert :size="12" /> 需管理员
              </span>
              <span v-if="!rule.ruleEnabled" class="badge">已禁用</span>
            </div>
            <p class="muted">{{ rule.description }}</p>
            <p v-if="rule.errors.length" class="tiny muted">{{ rule.errors.join("；") }}</p>
          </div>
          <div class="rule-size">
            {{ formatBytes(rule.bytes) }}
            <span class="muted"> · {{ formatCount(rule.files) }} 个文件</span>
          </div>
          <button
            v-if="rule.entries.length"
            class="btn small ghost"
            @click="toggleExpand(rule.ruleId)"
          >
            详情
            <ChevronDown :size="14" :class="{ rotated: expanded.has(rule.ruleId) }" />
          </button>
          <div v-if="expanded.has(rule.ruleId)" class="entries">
            <div v-for="entry in rule.entries" :key="entry.path" class="entry">
              <span class="entry-path" :title="entry.path">{{ entry.path }}</span>
              <span class="muted">{{ formatBytes(entry.bytes) }} · {{ formatCount(entry.files) }} 个文件</span>
            </div>
          </div>
        </div>
      </div>

      <div v-if="selected.size" class="action-bar">
        <div>
          <strong>已选 {{ selected.size }} 项</strong>
          <span class="muted"> · {{ formatBytes(selectedBytes) }}</span>
        </div>
        <button class="btn danger" :disabled="cleaning" @click="requestClean">
          {{ cleaning ? "正在清理..." : "清理选中项" }}
        </button>
      </div>
    </template>

    <ConfirmDialog
      :open="showConfirm"
      title="确认清理"
      :busy="cleaning"
      @cancel="showConfirm = false"
      @confirm="confirmClean"
    >
      <p>将永久删除以下规则对应的内容：</p>
      <ul class="confirm-list">
        <li v-for="rule in selectedRules" :key="rule.ruleId">
          <span>{{ rule.name }}</span>
          <strong>{{ formatBytes(rule.bytes) }}</strong>
        </li>
      </ul>
      <p class="muted">共 {{ formatBytes(selectedBytes) }}，操作不可撤销。</p>
      <p v-if="includesRecycleBin" class="banner warning">回收站将被清空，其中的内容无法恢复。</p>
    </ConfirmDialog>
  </section>
</template>
```

- [ ] **Step 2: 增加详情页样式**

在 `frontend/src/styles/main.css` 末尾追加：

```css
.toolbar {
  display: flex; align-items: center; justify-content: space-between;
  gap: 16px; margin-bottom: 14px;
}
.select-all { display: inline-flex; align-items: center; gap: 8px; color: var(--muted); }
.select-all input { width: 17px; height: 17px; accent-color: var(--primary); }
.rule-list { display: flex; flex-direction: column; gap: 10px; }
.rule-row {
  display: grid; grid-template-columns: 20px minmax(0, 1fr) auto auto;
  gap: 12px; align-items: center; padding: 16px 18px;
  background: var(--surface); border: 1px solid var(--border);
  border-radius: var(--radius); box-shadow: var(--shadow);
}
.rule-row.disabled { opacity: 0.55; }
.rule-row > input[type="checkbox"] { width: 18px; height: 18px; accent-color: var(--primary); }
.rule-title { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.rule-info p { margin: 6px 0 0; font-size: 12px; line-height: 1.5; }
.rule-size { font-weight: 600; white-space: nowrap; font-size: 13px; }
.rule-size .muted { font-weight: 400; }
.rule-row .btn.small { display: inline-flex; align-items: center; gap: 4px; }
.entries {
  grid-column: 1 / -1; border-top: 1px solid var(--border);
  margin-top: 10px; padding-top: 10px; display: flex; flex-direction: column;
  gap: 6px; max-height: 260px; overflow: auto;
}
.entry { display: flex; justify-content: space-between; gap: 16px; font-size: 12px; }
.entry-path { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 760px; }
.rotated { transform: rotate(180deg); }
```

- [ ] **Step 3: 构建并手动验证**

```bash
cd frontend
npm run build
cd ..
wails build
```

手动验证：

1. 概览页扫描后点击“系统垃圾”，进入 `/category/system`。
2. 规则列表显示大小、风险标记、回收站规则；点击“详情”展开路径与条目大小。
3. 勾选多个规则，底部操作栏总大小正确；确认弹窗列出所选规则。
4. 勾选回收站时弹窗出现不可恢复提示。
5. 非管理员下，Windows 临时文件等规则禁用并标记“需管理员”。

- [ ] **Step 4: 提交**

```bash
git add frontend
git commit -m "feat: 分类详情页与规则级清理确认

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 15: 大文件页面

**Files:**
- Modify: `frontend/src/views/LargeFilesView.vue`
- Modify: `frontend/src/styles/main.css`

**Interfaces:**
- Consumes: `ScanLargeFiles`、`DeleteFiles`、`OpenInExplorer`、`ListDrives`（Task 12）；`largefiles.Progress`、`largefiles.Result`、`cleaner.CleanReport`
- Produces: 大文件扫描、选择、删除、定位的完整页面。

- [ ] **Step 1: 实现大文件页面**

`frontend/src/views/LargeFilesView.vue`：

```vue
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { EventsOff, EventsOn } from "../../wailsjs/runtime/runtime";
import { CancelLargeFiles, DeleteFiles, ListDrives, OpenInExplorer, ScanLargeFiles } from "../../wailsjs/go/main/App";
import type { cleaner, largefiles } from "../../wailsjs/go/models";
import CleanReportCard from "../components/CleanReportCard.vue";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import { useAppStore } from "../stores/app";
import { formatBytes, formatCount, formatDate } from "../lib/format";

const store = useAppStore();
const drives = ref<string[]>([]);
const root = ref("C:\\");
const thresholdMB = ref(100);
const extensionFilter = ref("");
const scanning = ref(false);
const deleting = ref(false);
const progress = ref<largefiles.Progress | null>(null);
const result = ref<largefiles.Result | null>(null);
const selected = ref<Set<string>>(new Set());
const showConfirm = ref(false);
const errorMessage = ref("");
const report = ref<cleaner.CleanReport | null>(null);

onMounted(async () => {
  try {
    drives.value = await ListDrives();
    if (drives.value.length && !drives.value.includes(root.value)) {
      root.value = drives.value[0];
    }
  } catch (error) {
    errorMessage.value = String(error);
  }
  thresholdMB.value = store.config?.largeFileThresholdMB ?? 100;
  EventsOn("largefiles:progress", (payload: largefiles.Progress) => {
    progress.value = payload;
  });
});

onUnmounted(() => EventsOff("largefiles:progress"));

const filteredFiles = computed(() => {
  const files = result.value?.files ?? [];
  const extensions = extensionFilter.value
    .split(",")
    .map((item) => item.trim().toLowerCase().replace(/^\./, ""))
    .filter(Boolean);
  if (!extensions.length) return files;
  return files.filter((file) =>
    extensions.some((extension) => file.path.toLowerCase().endsWith("." + extension)),
  );
});
const filteredBytes = computed(() =>
  filteredFiles.value.reduce((total, file) => total + file.bytes, 0),
);
const selectedFiles = computed(() =>
  filteredFiles.value.filter((file) => selected.value.has(file.path)),
);
const selectedBytes = computed(() =>
  selectedFiles.value.reduce((total, file) => total + file.bytes, 0),
);
const allSelected = computed(() => {
  const files = filteredFiles.value;
  return files.length > 0 && files.every((file) => selected.value.has(file.path));
});

watch(filteredFiles, (files) => {
  const visible = new Set(files.map((file) => file.path));
  selected.value = new Set(Array.from(selected.value).filter((path) => visible.has(path)));
});

function toggle(path: string) {
  const next = new Set(selected.value);
  if (next.has(path)) next.delete(path);
  else next.add(path);
  selected.value = next;
}

function toggleAll() {
  if (!result.value) return;
  selected.value = allSelected.value
    ? new Set()
    : new Set(filteredFiles.value.map((file) => file.path));
}

async function scan() {
  errorMessage.value = "";
  scanning.value = true;
  progress.value = null;
  result.value = null;
  selected.value = new Set();
  report.value = null;
  try {
    result.value = await ScanLargeFiles({
      roots: [root.value],
      thresholdMB: Number(thresholdMB.value) || 100,
    });
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    scanning.value = false;
    progress.value = null;
  }
}

async function cancel() {
  try {
    await CancelLargeFiles();
  } catch (error) {
    errorMessage.value = String(error);
  }
}

function requestDelete() {
  if (selected.value.size) showConfirm.value = true;
}

async function confirmDelete() {
  errorMessage.value = "";
  deleting.value = true;
  try {
    report.value = await DeleteFiles(Array.from(selected.value));
    const removed = new Set(Array.from(selected.value));
    if (result.value) {
      result.value.files = result.value.files.filter((file) => !removed.has(file.path));
    }
    selected.value = new Set();
    showConfirm.value = false;
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    deleting.value = false;
  }
}

async function locate(path: string) {
  try {
    await OpenInExplorer(path);
  } catch (error) {
    errorMessage.value = String(error);
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>大文件</h1>
        <p class="muted">查找占用空间较大的文件，由你决定是否删除</p>
      </div>
    </header>

    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>

    <div class="toolbar-card">
      <label class="field grow">
        <span>扫描范围</span>
        <input v-model="root" list="drive-list" placeholder="C:\" />
        <datalist id="drive-list">
          <option v-for="drive in drives" :key="drive" :value="drive" />
        </datalist>
      </label>
      <label class="field">
        <span>最小文件 (MB)</span>
        <input v-model.number="thresholdMB" type="number" min="1" step="10" />
      </label>
      <label class="field">
        <span>扩展名筛选（可选）</span>
        <input v-model="extensionFilter" type="text" placeholder="mp4, iso" />
      </label>
      <button v-if="!scanning" class="btn primary" @click="scan">开始扫描</button>
      <button v-else class="btn ghost" @click="cancel">取消扫描</button>
    </div>

    <div v-if="result?.canceled" class="banner warning">扫描已取消。</div>

    <div v-if="scanning && progress" class="banner">
      <p class="ellipsis">{{ progress.currentPath || "正在准备..." }}</p>
      <p class="muted">
        已扫描 {{ formatCount(progress.scannedFiles) }} 个文件 ·
        {{ formatBytes(progress.scannedBytes) }}
      </p>
    </div>

    <div v-if="result" class="toolbar">
      <label class="select-all">
        <input type="checkbox" :checked="allSelected" @change="toggleAll" />
        全选
      </label>
      <span class="muted">
        {{ filteredFiles.length }} 个文件 · {{ formatBytes(filteredBytes) }}
        （共扫描 {{ formatCount(result.scannedFiles) }} 个文件，耗时 {{ result.durationMs }} ms）
      </span>
    </div>

    <div v-if="result && !filteredFiles.length" class="empty-state">
      <template v-if="result.files.length">没有符合扩展名筛选的文件。</template>
      <template v-else>没有超过 {{ thresholdMB }} MB 的文件。</template>
    </div>

    <table v-if="filteredFiles.length" class="data-table">
      <thead>
        <tr>
          <th class="check-col"></th>
          <th>文件</th>
          <th>大小</th>
          <th>修改时间</th>
          <th></th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="file in filteredFiles" :key="file.path">
          <td>
            <input
              type="checkbox"
              :checked="selected.has(file.path)"
              @change="toggle(file.path)"
            />
          </td>
          <td class="path-cell" :title="file.path">{{ file.path }}</td>
          <td>{{ formatBytes(file.bytes) }}</td>
          <td class="muted">{{ formatDate(file.modTime) }}</td>
          <td><button class="btn small ghost" @click="locate(file.path)">定位</button></td>
        </tr>
      </tbody>
    </table>

    <div v-if="selected.size" class="action-bar">
      <div>
        <strong>已选 {{ selected.size }} 个文件</strong>
        <span class="muted"> · {{ formatBytes(selectedBytes) }}</span>
      </div>
      <button class="btn danger" :disabled="deleting" @click="requestDelete">
        {{ deleting ? "正在删除..." : "删除选中文件" }}
      </button>
    </div>

    <CleanReportCard v-if="report" :report="report" />

    <ConfirmDialog
      :open="showConfirm"
      title="确认删除文件"
      confirm-text="永久删除"
      :busy="deleting"
      @cancel="showConfirm = false"
      @confirm="confirmDelete"
    >
      <p>将永久删除 {{ selected.size }} 个文件（{{ formatBytes(selectedBytes) }}），操作不可撤销。</p>
      <ul class="confirm-list">
        <li v-for="file in selectedFiles.slice(0, 8)" :key="file.path">
          <span class="entry-path" :title="file.path">{{ file.path }}</span>
          <strong>{{ formatBytes(file.bytes) }}</strong>
        </li>
      </ul>
      <p v-if="selectedFiles.length > 8" class="muted">另有 {{ selectedFiles.length - 8 }} 个文件未列出。</p>
    </ConfirmDialog>
  </section>
</template>
```

- [ ] **Step 2: 增加表格与表单样式**

在 `frontend/src/styles/main.css` 末尾追加：

```css
.toolbar-card {
  display: flex; align-items: flex-end; gap: 14px; flex-wrap: wrap;
  padding: 16px 18px; background: var(--surface); border: 1px solid var(--border);
  border-radius: var(--radius); margin-bottom: 16px; box-shadow: var(--shadow);
}
.field { display: flex; flex-direction: column; gap: 6px; font-size: 12px; color: var(--muted); }
.field.grow { flex: 1; min-width: 260px; }
.field input, .field select, .field textarea {
  min-width: 150px; padding: 8px 10px; border: 1px solid var(--border);
  border-radius: 8px; background: var(--surface-2); color: var(--text);
}
.field.grow input { width: 100%; }
.data-table {
  width: 100%; border-collapse: collapse; background: var(--surface);
  border: 1px solid var(--border); border-radius: var(--radius); overflow: hidden;
}
.data-table th, .data-table td {
  padding: 10px 12px; text-align: left; border-bottom: 1px solid var(--border); font-size: 13px;
}
.data-table th { color: var(--muted); font-weight: 500; background: var(--surface-2); }
.data-table tr:last-child td { border-bottom: none; }
.data-table .check-col { width: 34px; }
.data-table input[type="checkbox"] { width: 17px; height: 17px; accent-color: var(--primary); }
.path-cell { max-width: 520px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
```

- [ ] **Step 3: 构建并手动验证**

```bash
cd frontend
npm run build
cd ..
wails build
```

手动验证：

1. 进入“大文件”，选择磁盘、设置阈值后扫描，进度路径与计数更新。
2. 结果按大小降序显示；勾选后底部栏显示总大小。
3. 扩展名筛选输入 `bin` 只显示 `.bin` 文件，清空后恢复全部。
4. 点击“定位”打开资源管理器并选中文件。
5. 删除选中文件后弹出确认，完成后列表移除对应行并显示释放空间与跳过明细。
6. 用临时目录中创建的大文件验证删除成功。

- [ ] **Step 4: 提交**

```bash
git add frontend
git commit -m "feat: 大文件扫描与删除页面

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 16: 重复文件页面

**Files:**
- Modify: `frontend/src/views/DuplicatesView.vue`
- Modify: `frontend/src/styles/main.css`

**Interfaces:**
- Consumes: `ScanDuplicates`、`DeleteFiles`、`OpenInExplorer`、`ListDrives`；`duplicates.Progress/Result/Group`；`cleaner.CleanReport`
- Produces: 重复文件分组展示、手动勾选、删除与定位。

- [ ] **Step 1: 实现重复文件页面**

`frontend/src/views/DuplicatesView.vue`：

```vue
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { EventsOff, EventsOn } from "../../wailsjs/runtime/runtime";
import { CancelDuplicates, DeleteFiles, ListDrives, OpenInExplorer, ScanDuplicates } from "../../wailsjs/go/main/App";
import type { cleaner, duplicates } from "../../wailsjs/go/models";
import CleanReportCard from "../components/CleanReportCard.vue";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import { useAppStore } from "../stores/app";
import { formatBytes, formatCount } from "../lib/format";

const store = useAppStore();
const drives = ref<string[]>([]);
const root = ref("C:\\");
const minSizeMB = ref(1);
const scanning = ref(false);
const deleting = ref(false);
const progress = ref<duplicates.Progress | null>(null);
const result = ref<duplicates.Result | null>(null);
const selected = ref<Set<string>>(new Set());
const showConfirm = ref(false);
const errorMessage = ref("");
const report = ref<cleaner.CleanReport | null>(null);

onMounted(async () => {
  try {
    drives.value = await ListDrives();
    if (drives.value.length && !drives.value.includes(root.value)) {
      root.value = drives.value[0];
    }
  } catch (error) {
    errorMessage.value = String(error);
  }
  minSizeMB.value = store.config?.duplicateMinSizeMB ?? 1;
  EventsOn("duplicates:progress", (payload: duplicates.Progress) => {
    progress.value = payload;
  });
});

onUnmounted(() => EventsOff("duplicates:progress"));

const selectedFiles = computed(() => {
  const files: duplicates.FileRef[] = [];
  for (const group of result.value?.groups ?? []) {
    for (const file of group.files) {
      if (selected.value.has(file.path)) files.push(file);
    }
  }
  return files;
});
const selectedBytes = computed(() =>
  selectedFiles.value.reduce((total, file) => total + file.bytes, 0),
);

function toggle(path: string) {
  const next = new Set(selected.value);
  if (next.has(path)) next.delete(path);
  else next.add(path);
  selected.value = next;
}

function groupAllSelected(group: duplicates.Group) {
  return group.files.length > 0 && group.files.every((file) => selected.value.has(file.path));
}

function toggleGroup(group: duplicates.Group) {
  const next = new Set(selected.value);
  if (groupAllSelected(group)) {
    for (const file of group.files) next.delete(file.path);
  } else {
    for (const file of group.files) next.add(file.path);
  }
  selected.value = next;
}

async function scan() {
  errorMessage.value = "";
  scanning.value = true;
  progress.value = null;
  result.value = null;
  selected.value = new Set();
  report.value = null;
  try {
    result.value = await ScanDuplicates({
      roots: [root.value],
      minSizeMB: Number(minSizeMB.value) || 1,
    });
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    scanning.value = false;
    progress.value = null;
  }
}

async function cancel() {
  try {
    await CancelDuplicates();
  } catch (error) {
    errorMessage.value = String(error);
  }
}

function requestDelete() {
  if (selected.value.size) showConfirm.value = true;
}

async function confirmDelete() {
  errorMessage.value = "";
  deleting.value = true;
  try {
    report.value = await DeleteFiles(Array.from(selected.value));
    const removed = new Set(Array.from(selected.value));
    if (result.value) {
      for (const group of result.value.groups) {
        group.files = group.files.filter((file) => !removed.has(file.path));
      }
      result.value.groups = result.value.groups.filter((group) => group.files.length >= 2);
    }
    selected.value = new Set();
    showConfirm.value = false;
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    deleting.value = false;
  }
}

async function locate(path: string) {
  try {
    await OpenInExplorer(path);
  } catch (error) {
    errorMessage.value = String(error);
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>重复文件</h1>
        <p class="muted">按内容哈希找出重复副本，由你决定删除哪些</p>
      </div>
    </header>

    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>

    <div class="toolbar-card">
      <label class="field grow">
        <span>扫描范围</span>
        <input v-model="root" list="duplicate-drive-list" placeholder="C:\" />
        <datalist id="duplicate-drive-list">
          <option v-for="drive in drives" :key="drive" :value="drive" />
        </datalist>
      </label>
      <label class="field">
        <span>最小文件 (MB)</span>
        <input v-model.number="minSizeMB" type="number" min="1" step="1" />
      </label>
      <button v-if="!scanning" class="btn primary" @click="scan">开始扫描</button>
      <button v-else class="btn ghost" @click="cancel">取消扫描</button>
    </div>

    <div v-if="result?.canceled" class="banner warning">扫描已取消。</div>

    <div v-if="scanning && progress" class="banner">
      <p class="ellipsis">{{ progress.currentPath || "正在准备..." }}</p>
      <p class="muted">
        已扫描 {{ formatCount(progress.scannedFiles) }} 个文件 ·
        已哈希 {{ formatCount(progress.hashedFiles) }} 个文件
      </p>
    </div>

    <div v-if="result" class="toolbar">
      <span class="muted">
        发现 {{ result.groups.length }} 组重复文件，可释放
        {{ formatBytes(result.duplicateBytes) }}（共扫描 {{ formatCount(result.scannedFiles) }} 个文件）
      </span>
    </div>

    <div v-if="result && !result.groups.length" class="empty-state">
      没有发现大于 {{ minSizeMB }} MB 的重复文件。
    </div>

    <div class="dup-list">
      <div v-for="(group, index) in result?.groups ?? []" :key="group.hash + index" class="dup-group">
        <div class="dup-head">
          <label class="select-all">
            <input
              type="checkbox"
              :checked="groupAllSelected(group)"
              @change="toggleGroup(group)"
            />
            全选本组
          </label>
          <span class="muted">
            {{ group.files.length }} 个副本 · 每个 {{ formatBytes(group.size) }} ·
            可释放 {{ formatBytes(group.size * (group.files.length - 1)) }}
          </span>
        </div>
        <div v-for="file in group.files" :key="file.path" class="dup-file">
          <input
            type="checkbox"
            :checked="selected.has(file.path)"
            @change="toggle(file.path)"
          />
          <span class="entry-path" :title="file.path">{{ file.path }}</span>
          <button class="btn small ghost" @click="locate(file.path)">定位</button>
        </div>
      </div>
    </div>

    <div v-if="selected.size" class="action-bar">
      <div>
        <strong>已选 {{ selected.size }} 个副本</strong>
        <span class="muted"> · {{ formatBytes(selectedBytes) }}</span>
      </div>
      <button class="btn danger" :disabled="deleting" @click="requestDelete">
        {{ deleting ? "正在删除..." : "删除选中副本" }}
      </button>
    </div>

    <CleanReportCard v-if="report" :report="report" />

    <ConfirmDialog
      :open="showConfirm"
      title="确认删除重复文件"
      confirm-text="永久删除"
      :busy="deleting"
      @cancel="showConfirm = false"
      @confirm="confirmDelete"
    >
      <p>将永久删除 {{ selected.size }} 个文件（{{ formatBytes(selectedBytes) }}），操作不可撤销。</p>
      <p class="muted">请确认每组至少保留一个副本。</p>
      <ul class="confirm-list">
        <li v-for="file in selectedFiles.slice(0, 8)" :key="file.path">
          <span class="entry-path" :title="file.path">{{ file.path }}</span>
          <strong>{{ formatBytes(file.bytes) }}</strong>
        </li>
      </ul>
      <p v-if="selectedFiles.length > 8" class="muted">另有 {{ selectedFiles.length - 8 }} 个文件未列出。</p>
    </ConfirmDialog>
  </section>
</template>
```

- [ ] **Step 2: 增加重复文件样式**

在 `frontend/src/styles/main.css` 末尾追加：

```css
.dup-list { display: flex; flex-direction: column; gap: 12px; }
.dup-group {
  background: var(--surface); border: 1px solid var(--border);
  border-radius: var(--radius); overflow: hidden; box-shadow: var(--shadow);
}
.dup-head {
  display: flex; align-items: center; justify-content: space-between;
  gap: 16px; padding: 12px 16px; background: var(--surface-2);
  border-bottom: 1px solid var(--border);
}
.dup-file {
  display: grid; grid-template-columns: 18px minmax(0, 1fr) auto;
  gap: 10px; align-items: center; padding: 9px 16px;
  border-bottom: 1px solid var(--border);
}
.dup-file:last-child { border-bottom: none; }
.dup-file input { width: 17px; height: 17px; accent-color: var(--primary); }
```

- [ ] **Step 3: 构建并手动验证**

```bash
cd frontend
npm run build
cd ..
wails build
```

手动验证：

1. 在临时目录创建两组内容相同的文件（如 `a/b/c`），进入“重复文件”扫描该目录。
2. 结果按组显示副本数量、单个大小与可释放空间。
3. 勾选副本后底部栏总大小正确；“全选本组”与取消全选工作正常。
4. 删除后，剩余副本数少于 2 的组从列表消失。
5. 非重复或大小不同的文件不出现在结果中。

- [ ] **Step 4: 提交**

```bash
git add frontend
git commit -m "feat: 重复文件分组展示与删除页面

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 17: 设置页

**Files:**
- Modify: `frontend/src/views/SettingsView.vue`
- Modify: `frontend/src/styles/main.css`

**Interfaces:**
- Consumes: `useAppStore`（config、rules、saveConfig、elevate、admin）、`OpenLogFolder`
- Produces: 主题、内置规则开关、自定义目录、排除项、扫描阈值、权限与日志设置。

- [ ] **Step 1: 实现设置页**

`frontend/src/views/SettingsView.vue`：

```vue
<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { FolderOpen, Plus, ShieldAlert, ShieldCheck, Trash2 } from "lucide-vue-next";
import { OpenLogFolder } from "../../wailsjs/go/main/App";
import type { cleaner, config } from "../../wailsjs/go/models";
import { useAppStore } from "../stores/app";

const store = useAppStore();
const theme = ref("system");
const largeThreshold = ref(100);
const duplicateMin = ref(1);
const logRetention = ref(7);
const exclusionsText = ref("");
const disabled = ref<Set<string>>(new Set());
const enabledOverrides = ref<Set<string>>(new Set());
const customRules = ref<config.CustomRule[]>([]);
const newPath = ref("");
const newName = ref("");
const saving = ref(false);
const message = ref("");
const errorMessage = ref("");
const elevateError = ref("");

const categoryNames: Record<string, string> = {
  system: "系统垃圾",
  browser: "浏览器缓存",
  app: "应用缓存",
};

const builtinRules = computed(() => store.rules.filter((rule) => rule.builtin));
const groupedRules = computed(() =>
  ["system", "browser", "app"]
    .map((id) => ({
      id,
      name: categoryNames[id] ?? id,
      rules: builtinRules.value.filter((rule) => rule.category === id),
    }))
    .filter((group) => group.rules.length > 0),
);

function syncFromConfig() {
  const cfg = store.config;
  if (!cfg) return;
  theme.value = cfg.theme;
  largeThreshold.value = cfg.largeFileThresholdMB;
  duplicateMin.value = cfg.duplicateMinSizeMB;
  logRetention.value = cfg.logRetentionDays;
  exclusionsText.value = (cfg.exclusions ?? []).join("\n");
  disabled.value = new Set(cfg.disabledRules ?? []);
  enabledOverrides.value = new Set(cfg.enabledRules ?? []);
  customRules.value = (cfg.customRules ?? []).map((rule) => ({ ...rule }) as config.CustomRule);
}

watch(() => store.config, syncFromConfig, { immediate: true });

function isRuleEnabled(rule: cleaner.Rule) {
  return (
    !disabled.value.has(rule.id) &&
    (rule.enabledByDefault || enabledOverrides.value.has(rule.id))
  );
}

function toggleRule(rule: cleaner.Rule) {
  const nextDisabled = new Set(disabled.value);
  const nextEnabled = new Set(enabledOverrides.value);
  if (isRuleEnabled(rule)) {
    nextDisabled.add(rule.id);
    nextEnabled.delete(rule.id);
  } else {
    nextDisabled.delete(rule.id);
    if (!rule.enabledByDefault) {
      nextEnabled.add(rule.id);
    }
  }
  disabled.value = nextDisabled;
  enabledOverrides.value = nextEnabled;
}

function riskLabel(risk: string) {
  if (risk === "high") return "高风险";
  if (risk === "medium") return "中风险";
  return "低风险";
}

function addCustomRule() {
  message.value = "";
  errorMessage.value = "";
  const path = newPath.value.trim();
  if (!path) {
    errorMessage.value = "请填写自定义目录路径";
    return;
  }
  customRules.value = [
    ...customRules.value,
    {
      id: "",
      name: newName.value.trim() || "自定义目录",
      paths: [path],
      include: ["**/*"],
      exclude: [],
      deleteMode: "contents",
      risk: "medium",
      enabled: true,
    } as config.CustomRule,
  ];
  newPath.value = "";
  newName.value = "";
}

function removeCustomRule(index: number) {
  customRules.value = customRules.value.filter((_, itemIndex) => itemIndex !== index);
}

async function save() {
  saving.value = true;
  message.value = "";
  errorMessage.value = "";
  try {
    const saved = await store.saveConfig({
      theme: theme.value,
      disabledRules: Array.from(disabled.value),
      enabledRules: Array.from(enabledOverrides.value),
      customRules: customRules.value.map((rule) => ({ ...rule })),
      exclusions: exclusionsText.value
        .split(/\r?\n/)
        .map((line) => line.trim())
        .filter(Boolean),
      largeFileThresholdMB: Number(largeThreshold.value) || 100,
      duplicateMinSizeMB: Number(duplicateMin.value) || 1,
      logRetentionDays: Number(logRetention.value) || 7,
    });
    if (saved) syncFromConfig();
    message.value = "设置已保存";
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    saving.value = false;
  }
}

async function openLogs() {
  errorMessage.value = "";
  try {
    await OpenLogFolder();
  } catch (error) {
    errorMessage.value = String(error);
  }
}

async function elevate() {
  elevateError.value = "";
  try {
    await store.elevate();
  } catch (error) {
    elevateError.value = String(error);
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>设置</h1>
        <p class="muted">管理主题、清理规则、自定义目录与扫描参数</p>
      </div>
      <button class="btn primary" :disabled="saving" @click="save">
        {{ saving ? "保存中..." : "保存设置" }}
      </button>
    </header>

    <div v-if="message" class="banner">{{ message }}</div>
    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>

    <div class="settings">
      <section class="settings-section">
        <h2>外观</h2>
        <div class="settings-row">
          <div>
            <strong>主题</strong>
            <p class="muted">跟随系统或固定浅色/深色</p>
          </div>
          <label class="field">
            <select v-model="theme">
              <option value="system">跟随系统</option>
              <option value="light">浅色</option>
              <option value="dark">深色</option>
            </select>
          </label>
        </div>
      </section>

      <section class="settings-section">
        <h2>内置清理规则</h2>
        <div v-for="group in groupedRules" :key="group.id" class="rule-group">
          <p class="nav-title">{{ group.name }}</p>
          <div v-for="rule in group.rules" :key="rule.id" class="rule-toggle">
            <input
              type="checkbox"
              :checked="isRuleEnabled(rule)"
              @change="toggleRule(rule)"
            />
            <div>
              <strong>{{ rule.name }}</strong>
              <span class="badge">{{ riskLabel(rule.risk) }}</span>
              <span v-if="rule.requiresAdmin" class="badge admin">需管理员</span>
              <p class="muted">{{ rule.description }}</p>
            </div>
            <span class="muted">{{ rule.enabledByDefault ? "默认启用" : "默认关闭" }}</span>
          </div>
        </div>
        <p class="hint">中高风险规则建议保持默认关闭；开启前请确认其影响。</p>
      </section>

      <section class="settings-section">
        <h2>自定义清理目录</h2>
        <div v-if="!customRules.length" class="muted">还没有自定义目录。</div>
        <div v-for="(rule, index) in customRules" :key="rule.id + index" class="custom-rule">
          <input v-model="rule.name" type="text" placeholder="名称" />
          <input v-model="rule.paths[0]" type="text" placeholder="D:\Cache\Temp" />
          <label class="select-all">
            <input v-model="rule.enabled" type="checkbox" /> 启用
          </label>
          <button class="btn small ghost" @click="removeCustomRule(index)">
            <Trash2 :size="14" /> 删除
          </button>
        </div>
        <div class="add-rule">
          <input v-model="newName" type="text" placeholder="名称（可选）" />
          <input v-model="newPath" type="text" placeholder="目录路径，如 D:\Cache\Temp" />
          <button class="btn ghost" @click="addCustomRule"><Plus :size="15" /> 添加</button>
        </div>
        <p class="hint">
          支持环境变量（如 %TEMP%）。自定义目录不能位于 Windows、Program Files、
          ProgramData 等受保护目录内。
        </p>
      </section>

      <section class="settings-section">
        <h2>排除项</h2>
        <label class="field">
          <span>每行一个路径或通配符，扫描与清理都会跳过</span>
          <textarea v-model="exclusionsText" rows="5" placeholder="%USERPROFILE%\Downloads\keep&#10;D:\Projects\important"></textarea>
        </label>
      </section>

      <section class="settings-section">
        <h2>扫描参数</h2>
        <div class="settings-row">
          <div><strong>大文件阈值</strong><p class="muted">只列出大于该大小的文件</p></div>
          <label class="field">
            <input v-model.number="largeThreshold" type="number" min="1" />
            <span>MB</span>
          </label>
        </div>
        <div class="settings-row">
          <div><strong>重复文件最小大小</strong><p class="muted">小于该大小的文件不参与重复检测</p></div>
          <label class="field">
            <input v-model.number="duplicateMin" type="number" min="1" />
            <span>MB</span>
          </label>
        </div>
        <div class="settings-row">
          <div><strong>日志保留天数</strong><p class="muted">超过天数的清理日志自动删除</p></div>
          <label class="field">
            <input v-model.number="logRetention" type="number" min="1" />
            <span>天</span>
          </label>
        </div>
      </section>

      <section class="settings-section">
        <h2>权限与日志</h2>
        <div class="settings-row">
          <div>
            <strong>当前权限</strong>
            <p class="muted">
              <template v-if="store.admin"><ShieldCheck :size="14" /> 管理员模式</template>
              <template v-else><ShieldAlert :size="14" /> 普通权限</template>
            </p>
          </div>
          <button v-if="!store.admin" class="btn ghost" @click="elevate">以管理员身份重启</button>
        </div>
        <p v-if="elevateError" class="tiny muted">{{ elevateError }}</p>
        <div class="settings-row">
          <div><strong>清理日志</strong><p class="muted">记录每次删除与跳过原因</p></div>
          <button class="btn ghost" @click="openLogs"><FolderOpen :size="15" /> 打开日志目录</button>
        </div>
      </section>
    </div>

    <div class="settings-actions">
      <button class="btn primary" :disabled="saving" @click="save">
        {{ saving ? "保存中..." : "保存设置" }}
      </button>
    </div>
  </section>
</template>
```

- [ ] **Step 2: 增加设置页样式**

在 `frontend/src/styles/main.css` 末尾追加：

```css
.settings { display: flex; flex-direction: column; gap: 18px; }
.settings-section {
  background: var(--surface); border: 1px solid var(--border);
  border-radius: var(--radius); padding: 20px 22px; box-shadow: var(--shadow);
}
.settings-section h2 { font-size: 16px; margin-bottom: 14px; }
.settings-row {
  display: flex; align-items: center; justify-content: space-between;
  gap: 16px; padding: 10px 0; border-bottom: 1px solid var(--border);
}
.settings-row:last-child { border-bottom: none; }
.settings-row p { margin: 4px 0 0; font-size: 12px; }
.settings-row .field { flex-direction: row; align-items: center; gap: 8px; }
.rule-group { margin-bottom: 14px; }
.rule-group:last-child { margin-bottom: 0; }
.rule-toggle {
  display: grid; grid-template-columns: 18px minmax(0, 1fr) auto;
  gap: 10px; align-items: center; padding: 10px 0;
  border-bottom: 1px solid var(--border);
}
.rule-toggle:last-child { border-bottom: none; }
.rule-toggle p { margin: 4px 0 0; font-size: 12px; }
.rule-toggle input[type="checkbox"],
.custom-rule input[type="checkbox"] { width: 17px; height: 17px; accent-color: var(--primary); }
.custom-rule {
  display: grid; grid-template-columns: minmax(0, 1.2fr) minmax(0, 1.8fr) auto auto;
  gap: 10px; align-items: center; padding: 10px 0;
  border-bottom: 1px solid var(--border);
}
.custom-rule:last-child { border-bottom: none; }
.custom-rule input[type="text"] {
  width: 100%; padding: 7px 9px; border: 1px solid var(--border);
  border-radius: 8px; background: var(--surface-2); color: var(--text);
}
.add-rule { display: flex; gap: 10px; margin-top: 14px; flex-wrap: wrap; }
.add-rule input {
  flex: 1; min-width: 180px; padding: 8px 10px; border: 1px solid var(--border);
  border-radius: 8px; background: var(--surface-2); color: var(--text);
}
.hint { font-size: 12px; color: var(--muted); margin-top: 10px; }
.settings-actions {
  display: flex; justify-content: flex-end; gap: 10px;
  position: sticky; bottom: 16px; padding: 14px 0;
}
```

- [ ] **Step 3: 构建并手动验证**

```bash
cd frontend
npm run build
cd ..
wails build
```

手动验证：

1. 设置页显示主题、内置规则、自定义目录、排除项、扫描参数、权限与日志。
2. 关闭某条内置规则 → 保存 → 重新进入应用，规则仍为关闭，扫描结果不再包含该规则。
3. 在临时目录创建自定义目录 → 添加并保存 → 概览扫描后“应用缓存”详情出现自定义规则。
4. 添加排除项（指向临时目录子目录）→ 扫描/清理时该目录被跳过。
5. 自定义目录填 `C:\` 或 `C:\Windows` → 保存报错并显示中文原因。
6. 切换主题并保存 → 界面立即切换。
7. 点击“打开日志目录”打开资源管理器。

- [ ] **Step 4: 提交**

```bash
git add frontend
git commit -m "feat: 设置页与配置持久化

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## Task 18: 图标、版本信息、README 与最终验收

**Files:**
- Create: `tools/genicon/main.go`, `README.md`
- Modify: `build/windows/info.json`, `.gitignore`
- Generated: `build/appicon.png`, `build/windows/icon.ico`

**Interfaces:**
- Produces: 可发布的 `build/bin/TrashCleanup.exe`，带自定义图标、版本信息与使用文档。

- [ ] **Step 1: 编写图标生成工具**

`tools/genicon/main.go`：

```go
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
)

func fillRect(img *image.RGBA, x, y, w, h int, c color.Color) {
	draw.Draw(img, image.Rect(x, y, x+w, y+h), &image.Uniform{C: c}, image.Point{}, draw.Src)
}

func main() {
	const size = 256
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	bg := color.RGBA{R: 15, G: 155, B: 142, A: 255}
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	draw.Draw(img, img.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)

	fillRect(img, 104, 62, 48, 14, white)
	fillRect(img, 62, 84, 132, 16, white)
	fillRect(img, 74, 108, 108, 92, white)
	fillRect(img, 96, 126, 10, 54, bg)
	fillRect(img, 123, 126, 10, 54, bg)
	fillRect(img, 150, 126, 10, 54, bg)

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		panic(err)
	}
	if err := os.MkdirAll("build/windows", 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile("build/appicon.png", pngBuf.Bytes(), 0o644); err != nil {
		panic(err)
	}
	if err := writeICO("build/windows/icon.ico", pngBuf.Bytes()); err != nil {
		panic(err)
	}
	fmt.Println("图标已生成: build/appicon.png, build/windows/icon.ico")
}

func writeICO(path string, pngData []byte) error {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	buf.Write([]byte{0, 0, 0, 0})
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pngData)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(22))
	buf.Write(pngData)
	return os.WriteFile(path, buf.Bytes(), 0o644)
}
```

- [ ] **Step 2: 生成图标并更新版本信息**

```bash
go run ./tools/genicon
```

打开 Task 1 生成的 `build/windows/info.json`，保留文件原有键名，将其中的值改为：

```
CompanyName        -> DesolateYH
FileDescription    -> TrashCleanup Windows 垃圾清理
FileVersion        -> 0.1.0.0
InternalName       -> TrashCleanup
LegalCopyright     -> Copyright © 2026 DesolateYH
OriginalFilename   -> TrashCleanup.exe
ProductName        -> TrashCleanup
ProductVersion     -> 0.1.0.0
```

若模板文件包含 `fixed.file_version`，同时改为 `0.1.0.0`。若文件中没有对应键，不要自行新增；Wails 会使用 `wails.json` 中的默认版本信息。

- [ ] **Step 3: 确认忽略文件**

```bash
grep -q '^build/bin/' .gitignore || echo 'build/bin/' >> .gitignore
grep -q '^frontend/node_modules/' .gitignore || echo 'frontend/node_modules/' >> .gitignore
grep -q '^frontend/dist/' .gitignore || echo 'frontend/dist/' >> .gitignore
```

- [ ] **Step 4: 写 README**

`README.md`：

```markdown
# TrashCleanup

Windows 桌面垃圾清理工具，基于 Go + Wails + Vue 3。

## 功能

- 系统垃圾：用户/系统临时文件、缩略图与图标缓存、错误报告、Windows 更新缓存、日志、内存转储、回收站。
- 浏览器缓存：Chrome、Edge、Firefox（不动书签、历史记录、Cookie、密码）。
- 应用缓存：Discord、VS Code、npm、Go 构建缓存、pip。
- 大文件扫描：按阈值查找大文件，支持定位与删除。
- 重复文件：按大小 + 首块哈希 + 全文 SHA-256 分组，手动选择删除。
- 预览后确认清理；每次删除/跳过写入日志。
- 普通权限运行，需要管理员的项目可主动通过 UAC 提权。
- 规则可配置：启用/禁用内置规则、添加自定义目录、设置排除项。

## 安全说明

- 清理为**永久删除**，不进入回收站（回收站规则为清空回收站），操作不可撤销。
- 每次清理前会显示分类/规则明细与总大小，需要二次确认。
- 所有删除路径经过安全校验：禁止驱动器根目录、系统保护目录、重解析点/符号链接；被占用或无权限的文件会跳过并记录。
- 建议首次使用前先扫描预览，确认无误后再清理。

## 环境要求

- Windows 10 22H2+ / Windows 11，x64。
- WebView2 Runtime（Windows 11 自带；Windows 10 缺失时需安装）。
- 开发：Go 1.23+、Node.js 18+、Wails CLI v2。

## 开发

```bash
# 安装 Wails CLI（若未安装）
go install github.com/wailsapp/wails/v2/cmd/wails@latest

# 安装前端依赖
cd frontend && npm install && cd ..

# 开发模式（热更新）
wails dev

# 运行测试
go test ./...

# 构建便携版
wails build -clean
# 产物：build/bin/TrashCleanup.exe
```

## 数据目录

- 配置：`%AppData%\TrashCleanup\config.json`
- 日志：`%AppData%\TrashCleanup\logs\clean-YYYY-MM-DD.log`（默认保留 7 天）

## 已知限制

- 未做代码签名，首次运行可能出现 SmartScreen 提示。
- 浏览器/应用正在运行时，被占用的缓存文件会跳过，关闭程序后重新清理效果更好。
- 大文件/重复文件全盘扫描耗时较长，可缩小扫描范围。
- 微信/QQ 等含聊天媒体的数据目录未内置，需谨慎使用自定义目录。

## 测试建议

用临时目录作为自定义清理目录验证完整链路：

1. 创建 `%TEMP%\trashcleanup-fixture\cache` 与 `%TEMP%\trashcleanup-fixture\keep`，各放几个文件。
2. 设置页添加自定义目录指向 `cache`，排除项填 `keep`。
3. 扫描 → 勾选应用缓存中的自定义规则 → 清理。
4. 确认 `cache` 内容被删除、`cache` 目录本身保留、`keep` 未受影响。
```

- [ ] **Step 5: 全量测试与构建**

```bash
cd frontend
npm run build
cd ..
go test ./...
go vet ./...
wails build -clean
ls -l build/bin/TrashCleanup.exe
```

Expected: 所有 Go 测试 PASS；`go vet` 无输出；前端类型检查与构建成功；exe 生成。

若 `go vet` 报告 `fmt` 格式化或未使用变量，按提示修正后重跑，不要跳过。

- [ ] **Step 6: 最终手动验收**

在仓库根目录创建验收用临时数据：

```bash
FIXTURE="$TEMP/trashcleanup-fixture"
rm -rf "$FIXTURE"
mkdir -p "$FIXTURE/cache/sub" "$FIXTURE/keep"
printf 'cache-a' > "$FIXTURE/cache/a.tmp"
printf 'cache-b' > "$FIXTURE/cache/sub/b.tmp"
printf 'keep-me' > "$FIXTURE/keep/important.txt"
mkdir -p "$FIXTURE/dupes"
printf 'same-content' > "$FIXTURE/dupes/one.txt"
printf 'same-content' > "$FIXTURE/dupes/two.txt"
printf 'different' > "$FIXTURE/dupes/three.txt"
head -c 2097152 /dev/zero > "$FIXTURE/dupes/big-one.bin"
cp "$FIXTURE/dupes/big-one.bin" "$FIXTURE/dupes/big-two.bin"
head -c 2097152 /dev/zero > "$FIXTURE/large.bin"
```

运行 exe，依次确认：

1. 设置页添加自定义目录 `%TEMP%\trashcleanup-fixture\cache`，排除项填 `%TEMP%\trashcleanup-fixture\keep`，保存成功。
2. 概览扫描 → 应用缓存详情出现自定义规则且大小正确；清理后 `cache` 目录保留、内容删除、`keep` 未受影响。
3. 大文件页扫描 `%TEMP%\trashcleanup-fixture`，阈值 1MB，能看到 `large.bin`；定位按钮打开资源管理器；删除后文件消失。
4. 重复文件页扫描同一目录，最小 1MB，能看到 `big-one.bin` 与 `big-two.bin` 分为一组；`one.txt` / `two.txt` 因小于 1MB 不参与检测。
5. 非管理员状态点击“提权”：出现 UAC；取消后应用仍可使用。
6. 清理后打开日志目录，确认存在 `deleted` 记录；尝试删除被占用文件时存在 `skipped` 记录。
7. 切换深浅色主题并重启应用，主题保持。
8. 配置损坏测试（可选）：关闭应用，把 `%AppData%\TrashCleanup\config.json` 改成非法 JSON，重启后应用正常启动并显示配置已重置警告。
9. 回收站规则需用户确认后手动验证；测试前请确保回收站内容可丢失。

- [ ] **Step 7: 提交**

```bash
git add tools build README.md .gitignore
git commit -m "chore: 应用图标、版本信息、README 与最终验收

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

## 计划完成标准

- `go test ./...` 全部通过。
- `go vet ./...` 无输出。
- `npm run build` 与 `wails build -clean` 成功。
- 上述手动验收清单全部通过。
- 设计文档中的 V1 能力均有对应实现，且没有超出范围（无注册表清理、无软件卸载、无定时任务、无托盘常驻）。
