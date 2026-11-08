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

# 构建前端静态资源（main.go 通过 go:embed 嵌入 frontend/dist，测试前必须先构建）
cd frontend && npm run build && cd ..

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
- 依赖 WebView2 Runtime；如果系统缺失 WebView2，应用无法启动，需要先安装。
- 浏览器/应用正在运行时，被占用的缓存文件会跳过，关闭程序后重新清理效果更好。
- 大文件/重复文件全盘扫描耗时较长，可缩小扫描范围。
- 硬链接会被识别为重复文件；删除硬链接本身不会释放磁盘空间，请勿删除仍被引用的链接。
- 微信/QQ 等含聊天媒体的数据目录未内置，需谨慎使用自定义目录。

## 测试建议

用临时目录作为自定义清理目录验证完整链路：

1. 创建 `%TEMP%\trashcleanup-fixture\cache` 与 `%TEMP%\trashcleanup-fixture\keep`，各放几个文件。
2. 设置页添加自定义目录指向 `cache`，排除项填 `keep`。
3. 扫描 → 勾选应用缓存中的自定义规则 → 清理。
4. 确认 `cache` 内容被删除、`cache` 目录本身保留、`keep` 未受影响。
