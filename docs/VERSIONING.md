# 版本号规范

RouterVPN 使用三段式版本号：`MAJOR.MINOR.PATCH`，默认版本为 `1.0.0`。

- **PATCH（最后一位）**：小更新、问题修复、文档与样式调整等
- **MINOR（中间一位）**：新增功能、新的页面/接口/配置项，保持向后兼容
- **MAJOR（第一位）**：破坏性更新，例如配置格式或 API 行为不兼容、需要手工迁移

## 自动发布流程

每次推送到 `main`，`.github/workflows/release.yml` 会自动执行：

1. 读取上一个 `vX.Y.Z` tag 到当前 `HEAD` 的提交
2. 根据提交类型计算下一个版本并更新 `version.go`
3. 运行 `go test ./...`
4. 交叉编译 Linux amd64 二进制，构建时用 `-X main.version=<新版本>` 写入版本
5. 提交版本升级（标题带 `chore(release): vX.Y.Z [skip ci]`），创建对应 GitHub Release 并上传 `router-vpn-linux-amd64` 与 `.sha256`

版本递增规则：

| 提交情况 | 版本变化 |
|---|---|
| 带 `!` 的类型前缀、`BREAKING CHANGE` 或说明包含“破坏性” | MAJOR +1，MINOR/PATCH 归零 |
| `feat:` / 含“新增”“增加”“支持”、`add`/`feature` 等 | MINOR +1，PATCH 归零 |
| `fix:` / `docs:` / `chore:` / 其他更新 | PATCH +1 |

建议提交信息使用 conventional commits，便于自动分类：

```text
feat: 新增某功能
fix: 修复某问题
feat!: 不兼容的功能变更
```

## Release Notes 规则

Release 说明只写入实际有内容的分类，没有变更的分类不会出现：

- `## 破坏性变更`
- `## 新增功能`
- `## 修复 Bug`
- `## 其他更新`

每一条来自本次发布包含的提交标题和短哈希。分类和版本计算逻辑在 `scripts/ci-release.py`。

## 版本号显示位置

- 登录页面底部
- 登录后侧栏底部“版本”
- `GET /api/version`（无需登录）
- `GET /api/status` 的 `version` 字段

## 本地构建

本地直接构建时默认使用 `version.go` 中的版本，也可覆盖：

```sh
go build -trimpath -ldflags '-s -w -X main.version=1.2.3' -o dist/router-vpn .
```
