# 本地预览环境

只用于开发/UI 验证，**不是生产配置**，其中的密码、密钥、PSK 全是假值。

- `state.example.json`：预览面板的状态样例（管理员 `admin` / 密码 `smoke-pass-123`，含一个启用用户 `alice` 和一个停用用户 `bob`；全部是假凭据）
- `state.json`：本地运行时副本（已 gitignore）。`run-preview.sh` 发现缺失时会自动从 `state.example.json` 复制一份，首次加载会把明文密码迁移成哈希并改写这个本地副本
- `openvpn-status.txt`：OpenVPN status-version 1 样例，用于验证会话解析
- `run-preview.sh`：以当前用户启动预览实例，默认 `http://127.0.0.1:18080/`

```sh
./dev/run-preview.sh
```

脚本通过 `ROUTER_VPN_BIN` 指向 `dist/router-vpn`，监听地址可用 `ROUTER_VPN_LISTEN` 覆盖。

## 部署

`deploy.sh` 需要 root，把 `dist/router-vpn` 原子替换到 `/opt/router-vpn/router-vpn`，
然后只重启 `router-vpn.service`（不碰 OpenVPN/L2TP/WireGuard 守护进程）：

```sh
sudo ./dev/deploy.sh
# 或在桌面授权：pkexec ./dev/deploy.sh
```

忘记管理员密码时只重置 state 里的管理员凭据并重启面板服务（需要 root）：

```sh
sudo ./dev/reset-password.sh '新密码'
# 或随机生成密码并打印
sudo ./dev/reset-password.sh
```

## 免密部署助手（一次性安装）

日常反复构建/部署时，不必每次都由人工输入 sudo 密码。执行一次：

```sh
sudo ./dev/install-admin-helper.sh
```

它会安装 root 所有的 `/usr/local/sbin/router-vpn-admin`，并在 `/etc/sudoers.d/router-vpn-admin`
中只授权当前用户免密运行该助手。之后可以：

```sh
sudo -n /usr/local/sbin/router-vpn-admin deploy            # 安装 dist/router-vpn 并重启/检查面板
sudo -n /usr/local/sbin/router-vpn-admin restart-panel
sudo -n /usr/local/sbin/router-vpn-admin restart-l2tp
sudo -n /usr/local/sbin/router-vpn-admin restart-openvpn
sudo -n /usr/local/sbin/router-vpn-admin restart-wireguard
sudo -n /usr/local/sbin/router-vpn-admin reset-password '新密码'
sudo -n /usr/local/sbin/router-vpn-admin status
```

注意：`deploy` 会安装项目目录里当前用户可写的 `dist/router-vpn`，因此该授权等同于允许该用户以 root 运行面板代码；只适合单人管理的可信主机。


## UI 检查脚本

- `node dev/ui-regression.mjs`：无依赖 Chrome CDP 截图对比（基线保存在本地 `docs/ui-baseline/`，不入库；首次运行或加 `UPDATE_UI_BASELINE=1` 时生成。需要本机 Chrome 和运行中的面板；默认允许每通道 ≤3 色阶、0.1% 像素差异，可用 `UI_PIXEL_TOLERANCE` / `UI_MAX_DIFF_RATIO` 调整）。
  - `UPDATE_UI_BASELINE=1 node dev/ui-regression.mjs` 更新基线。
- `UI_BASE_URL=... UI_ADMIN_USER=... UI_ADMIN_PASSWORD=... node dev/ui-live-smoke.mjs`：真实后端逐页 UI 冒烟（桌面 + 移动，检查 JS 错误与横向溢出）。
