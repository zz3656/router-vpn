# 本地预览与 UI 验证

只用于开发/UI 验证，**不是生产配置**，其中的密码、密钥、PSK 全是假值。

- `state.example.json`：预览面板的状态样例（管理员 `admin` / 密码 `smoke-pass-123`，含一个启用用户 `alice` 和一个停用用户 `bob`；全部是假凭据）
- `state.json`：本地运行时副本（已 gitignore）。`run-preview.sh` 发现缺失时会自动从 `state.example.json` 复制一份，首次加载会把明文密码迁移成哈希并改写这个本地副本
- `openvpn-status.txt`：OpenVPN status-version 1 样例，用于验证会话解析
- `run-preview.sh`：以当前用户启动预览实例，默认 `http://127.0.0.1:18080/`
- `ui-fixture.js` / `ui-regression.mjs` / `ui-live-smoke.mjs` / `ui-modules.mjs`：无依赖 Chrome CDP 的 UI 截图回归与页面冒烟（`ui-modules.mjs` 动态 import 页面 ES modules，测试内挂在 `window.__rv`）

```sh
./dev/run-preview.sh
```

脚本通过 `ROUTER_VPN_BIN` 指向 `dist/router-vpn`，监听地址可用 `ROUTER_VPN_LISTEN` 覆盖。

## UI 检查脚本

- `node dev/ui-unit-tests.mjs`：`web/assets/js/pure.js`（ES module）纯函数单测（限速换算 / 协议摘要 / 概览结论 / 入口校验等；CI 会跑）
- `node dev/ui-regression.mjs`：无依赖 Chrome CDP 截图对比（基线保存在本地 `docs/ui-baseline/`，不入库；首次运行或 `UPDATE_UI_BASELINE=1` 时生成。需要本机 Chrome 和运行中的面板；默认允许每通道 ≤3 色阶、0.1% 像素差异，可用 `UI_PIXEL_TOLERANCE` / `UI_MAX_DIFF_RATIO` 调整）
  - `UPDATE_UI_BASELINE=1 node dev/ui-regression.mjs` 更新基线。
- `UI_BASE_URL=... UI_ADMIN_USER=... UI_ADMIN_PASSWORD=... node dev/ui-live-smoke.mjs`：真实后端逐页 UI 冒烟（桌面 + 移动，检查 JS 错误与横向溢出，含升级提示/忽略、WireGuard 配置弹窗、地址池水位（概览卡片与服务页水位条）、备份导入弹窗、单次登录令牌弹窗与登录模式切换等交互）
- `node dev/ui-audit.mjs`：107 场景截图与量化审计（字段三档宽度 `fieldViolations`、按钮高度/字号直方图、console 错误；需运行中的面板与 Chrome）

## 仅本地保留（已 gitignore，不入库）

本机部署与运维脚本（`deploy.sh`、`reset-password.sh`、`install-admin-helper.sh`、`router-vpn-admin`）只在本机使用，不推送到 GitHub。
