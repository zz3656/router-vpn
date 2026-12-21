# 本地预览环境

只用于开发/UI 验证，**不是生产配置**，其中的密码、密钥、PSK 全是假值。

- `state.json`：预览面板的状态文件，管理员 `admin` / 密码 `smoke-pass-123`，含一个启用用户 `alice` 和一个停用用户 `bob`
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
