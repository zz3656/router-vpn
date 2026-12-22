# RouterVPN 一键安装到 VPS

## 使用方式

在本地仓库目录执行（需要能用 root SSH 登录 VPS，密钥或密码交互均可）：

```sh
./scripts/install-vps.sh root@VPS_IP
```

自定义公网地址和首次安装的面板端口：

```sh
./scripts/install-vps.sh root@VPS_IP --host vpn.example.com --panel-port 28473
```

指定现成二进制、不自动构建：

```sh
./scripts/install-vps.sh root@VPS_IP --binary ./dist/router-vpn
```

如果本机需要绑定源地址绕过代理 TUN，可追加 SSH 选项：

```sh
SSH_OPTS="-b 172.16.0.2 -o StrictHostKeyChecking=accept-new" \
  ./scripts/install-vps.sh root@VPS_IP
```

脚本默认使用 `dist/router-vpn`；不存在时会用项目内 `.toolchain/go/bin/go` 或系统 `go` 自动构建 Linux amd64 二进制。

## 脚本做了什么

1. 本地构建 `dist/router-vpn`（如需要）
2. 通过 SSH 上传二进制和 `scripts/install-vps-remote.sh` 到 VPS 的 `/tmp/router-vpn-install/`
3. 在 VPS 上：
   - 安装缺失依赖：openvpn、strongswan、xl2tpd、ppp、wireguard-tools、iptables、openssl、ca-certificates
   - 安装二进制到 `/opt/router-vpn/router-vpn`（已有旧版会自动备份）
   - 无 `state.json`：执行 `router-vpn init` 生成证书/密钥/管理员密码/服务单元
   - 有 `state.json`：自动进入升级模式，保留用户/计费配置
   - 启用并检查 `router-vpn-nat`、`router-vpn`、`router-vpn-openvpn`、`wg-quick@wg0`、`strongswan-starter`、`xl2tpd`
   - 等待面板端口可连接并输出服务状态
4. 清理 VPS 上的 `/tmp/router-vpn-install/`

首次安装时，初始化输出及管理员初始密码同时保存在 VPS 的 `/root/router-vpn-init.txt`（权限 `0600`）。

## 首次安装后的收尾

- 云厂商安全组放行：
  - TCP：面板端口（默认 `8080`）
  - UDP：OpenVPN / L2TP / WireGuard / IPsec 端口（默认 `1194`、`1701`、`51820`、`500`、`4500`）
- 登录面板修改公网地址、DNS、端口，创建用户
- 长期公网使用建议配置域名和 HTTPS 反向代理
- 如本机 UFW 开启，NAT 服务会自动尝试放行面板和 VPN 端口

## 远程脚本单独使用

也可以在 VPS 上直接运行上传后的 `install-vps-remote.sh`：

```sh
bash install-vps-remote.sh --host VPS_IP --binary /tmp/router-vpn [--panel-port 28473]
```

重复运行是幂等的：已有 state 时只替换二进制并重启面板服务，不重启正在运行的 OpenVPN/L2TP/WireGuard 守护进程。
