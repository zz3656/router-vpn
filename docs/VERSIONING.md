# 版本号规范

RouterVPN 使用三段式版本号：`MAJOR.MINOR.PATCH`，默认版本为 `1.0.0`。

- **PATCH（最后一位）**：小更新、问题修复、文档与样式调整等
- **MINOR（中间一位）**：新增功能、新的页面/接口/配置项，保持向后兼容
- **MAJOR（第一位）**：破坏性更新，例如配置格式或 API 行为不兼容、需要手工迁移

## 自动发布流程

每次推送到 `main`，`.github/workflows/release.yml` 会自动执行：

1. 读取上一个 `vX.Y.Z` tag 到当前 `HEAD` 的提交
2. 根据提交类型计算下一个版本并更新 `internal/app/version.go`（仅有 `docs:`/`chore:`/`test:` 等非 feat/fix 提交时直接 `skip=true`，跳过第 2–5 步，不发版）
3. 运行 `go test ./...`
4. 交叉编译 Linux amd64 二进制，构建时用 `-X router-vpn/internal/app.version=<新版本>` 写入版本
5. 提交版本升级（标题带 `chore(release): vX.Y.Z [skip ci]`），创建对应 GitHub Release 并上传 `router-vpn-linux-amd64` 与 `.sha256`

版本递增规则：

| 提交情况 | 版本变化 |
|---|---|
| 带 `!` 的类型前缀；或 `feat:`/`fix:` 提交的说明包含 `BREAKING CHANGE` 或“破坏性变更/更新/改动”等字样 | MAJOR +1，MINOR/PATCH 归零 |
| `feat:` / 含“新增”“增加”“支持”、`add`/`feature` 等 | MINOR +1，PATCH 归零 |
| `fix:` | PATCH +1 |
| 仅 `docs:` / `chore:` / `test:` 等“其他更新”（无 feat/fix/破坏性） | **不发版**（`skip=true`，`internal/app/version.go` 不变；这些提交留到下一次 feat/fix 版本一起写入 Release Notes） |

克制发版：文档、README、注释、脚本清理等只写 `docs:` / `chore:` 的推送不会递增版本号也不会创建 Release；下一次 `feat:` / `fix:` 提交会按上一个 tag 以来全部提交计算版本并把期间的 docs/chore 归入「其他更新」。

防误触发：`docs:`/`chore:`/`test:` 等文档类提交的正文字样不参与大版本判定（仅类型后缀 `!` 才算）；自动生成的 `chore(release): … [skip ci]` 版本提交不会进入 Release Notes。

建议提交信息使用 conventional commits，便于自动分类：

```text
feat: 新增某功能
fix: 修复某问题
feat!: 不兼容的功能变更
```

## Release Notes 规则

Release 说明只写入实际有内容的分类，没有变更的分类不会出现：

- `## 破坏性变更`
- `## 新增与更新`
- `## 修复内容`
- `## 其他更新`

每条记录包含提交标题和短哈希；提交正文中的中文逐条说明会作为子条目写入，因此面向用户的提交必须写清更新了什么、修复了什么、解决了什么问题。分类和版本计算逻辑在 `scripts/ci-release.py`。

## 版本号显示位置

- 登录页面底部
- 登录后侧栏底部“版本”
- `GET /api/version`（无需登录；成功响应统一包在 `{"data": …}` 里，见 `docs/api-contract.md`）
- `GET /api/status` 的 `version` 字段（同样在 `data` 里）

## 面板内更新

- 面板每天本地时间 `00:00` 自动请求 GitHub `releases/latest`，并将结果缓存到 `/var/lib/router-vpn/update.json`；若 00:00 时面板未运行，启动后会补检一次
- “设置 → 版本更新”显示当前版本、最新版本、上次/下次检查时间与 GitHub Release 原始更新说明
- 点击“立即更新”后，面板下载最新 Release 的 `router-vpn-linux-amd64`，校验 ELF 文件头与 GitHub 提供的 sha256 摘要，备份旧二进制并原子替换
- 替换完成后只重启 `router-vpn.service`（面板），不重启 OpenVPN/L2TP/WireGuard，不影响在线 VPN 会话
- 检查频率固定为每 24 小时一次；面板不主动提交任何数据到 GitHub

## 本地构建

本地直接构建时默认使用 `internal/app/version.go` 中的版本，也可覆盖：

```sh
go build -trimpath -ldflags '-s -w -X router-vpn/internal/app.version=1.2.3' -o dist/router-vpn ./cmd/router-vpn
```
