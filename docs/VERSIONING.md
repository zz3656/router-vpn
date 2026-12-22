# 版本号规范

RouterVPN 使用三段式版本号：`MAJOR.MINOR.PATCH`，当前默认版本为 **1.0.0**。

- **PATCH（最后一位）**：小更新、问题修复、文案/样式微调、不改变使用方式的小改进
  - 示例：`1.0.0` → `1.0.1`
- **MINOR（中间一位）**：新增功能、新的页面/接口/配置项，保持向后兼容
  - 示例：`1.0.1` → `1.1.0`
- **MAJOR（第一位）**：破坏性更新，例如配置格式不兼容、API 行为不兼容、必须手工迁移
  - 示例：`1.1.0` → `2.0.0`

## 如何更新版本

1. 修改根目录 `version.go` 中的默认版本：
   ```go
   var version = "1.0.0"
   ```
2. 构建时也可以覆盖（可选）：
   ```sh
   go build -trimpath -ldflags "-s -w -X main.version=1.0.1" -o dist/router-vpn .
   ```
3. 版本号会出现在：
   - 登录页面底部
   - 登录后侧栏底部“版本”
   - `GET /api/version`（无需登录）
   - `GET /api/status` 的 `version` 字段
4. 提交时在 commit message 中说明版本变化，例如 `Release v1.0.1: fix ...`。

## 当前版本历史

- `1.0.0`：初始正式版本，包含 OpenVPN / L2TP/IPsec / WireGuard、计费与流量统计、自定义端口、日志、LZO 开关、UI 主题与一键安装脚本。
