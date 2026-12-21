# VPS 部署记录（23.106.136.88）

部署日期：2026-12-21（CST），部署源码为本地 `~/projects/router-vpn` 当前版本。

## 主机环境

- 公网地址：`23.106.136.88`（eth0 直绑公网 IPv4）
- 系统：Ubuntu 26.04.1 LTS，内核 `7.0.0-15-generic`，x86_64
- 资源：2 vCPU / 2 GB RAM / 38 GB 磁盘（可用约 34 GB）
- 管理系统：systemd；SSH 由 sshd 提供
- 预存问题：`networking.service` 在开机时因镜像中的 `eth1` 配置失败，但 `eth0` 由 dhclient 正常配置并联网，与本项目无关

## 安装步骤

```sh
apt-get update
apt-get install -y openvpn strongswan-charon strongswan-starter strongswan-swanctl \
  xl2tpd ppp wireguard-tools iptables openssl ca-certificates

install -m 0755 dist/router-vpn /opt/router-vpn/router-vpn
ROUTER_VPN_PUBLIC_HOST=23.106.136.88 /opt/router-vpn/router-vpn init

systemctl enable --now router-vpn-nat.service router-vpn.service \
  router-vpn-openvpn.service wg-quick@wg0.service strongswan-starter.service xl2tpd.service
```

已安装版本：OpenVPN 2.7.0、strongSwan 6.0.4、xl2tpd 1.3.20、ppp 2.5.2、wireguard-tools 1.0.20250521、iptables 1.8.11。

## 运行状态

- 面板：`http://23.106.136.88:8080/`（管理员 `admin`，初始化随机密码仅在部署输出中提供，不写入仓库）
- 监听端口：
  - TCP 8080：面板
  - UDP 1194：OpenVPN
  - UDP 500 / 4500：strongSwan IKEv1
  - UDP 1701：xl2tpd
  - UDP 51820：WireGuard
- systemd：`router-vpn-nat`、`router-vpn`、`router-vpn-openvpn`、`wg-quick@wg0`、`strongswan-starter`、`xl2tpd` 全部 active + enabled
- `router-vpn init` 生成的受管配置位于 `/etc/router-vpn/openvpn/`、`/etc/wireguard/wg0.conf`、`/etc/ipsec.conf`、`/etc/xl2tpd/xl2tpd.conf`、`/etc/ppp/options.xl2tpd`、`/etc/ppp/ip-up.d/router-vpn`；状态文件 `/var/lib/router-vpn/state.json` 权限 0600。
- 已启用 IPv4 转发与三条 MASQUERADE 规则（10.8.0.0/24、10.66.0.0/24、10.77.0.0/24 → eth0）。

## 已完成的验证

- 从外部直连访问 `http://23.106.136.88:8080/` 返回 200，登录 API 返回 200。
- 面板 `public_host=23.106.136.88`，`/api/problems` 为空，`/api/users` 为空数组，`/api/sessions` 为空数组。
- 创建临时用户 `test` 后，OpenVPN 配置下载包含 `remote 23.106.136.88 1194`，WireGuard 配置包含 `Endpoint = 23.106.136.88:51820` 与 `10.66.0.2/24`；服务端 `wg show wg0` 出现对应对端，`chap-secrets` 与 ppp 钩子生效。
- 用 OpenVPN 2.7 客户端以 `--dev null` 方式从本机通过公网 UDP 1194 连接：TLS 握手成功、用户认证成功、获得 `10.8.0.2`，`PUSH_REPLY` 含 DNS 与 `10.8.0.2/24`、`Initialization Sequence Completed`；会话在面板 `/api/sessions` 中可见（状态文件每 5 秒刷新）。
- 测试完成后已通过面板 API 删除 `test` 用户并重启 OpenVPN，确认 `wg0` 无残留 peer、`chap-secrets` 无 test 条目、`/api/sessions` 与 `/api/problems` 均为空。
- `/etc/ppp/options.xl2tpd` 已包含 `lcp-echo-interval 0`/`lcp-echo-failure 0`，`/etc/ipsec.conf` 含 `uniqueids=yes`，`/etc/ppp/ip-up.d/router-vpn` 已安装。
- OpenVPN 服务端证书 SAN：`172.16.0.2`、`23.106.136.88`。

## 部署中顺手修复的问题

- OpenVPN 状态文件增加 5 秒刷新间隔（`status /var/lib/router-vpn/openvpn-status.txt 5`），否则面板在线会话要等默认 60 秒才更新；需重启 OpenVPN 才加载，已在 VPS 重启并验证。
- `/api/users` 空列表由 `null` 改为 `[]`。
- 服务端 OpenVPN 增加 `compress migrate`：爱快 OpenVPN 2.4.7 连接后默认带 LZO 压缩帧，服务端日志出现 `IP packet with unknown IP version=15 seen`，隧道能建立但数据不通（`tun0` RX 为 0）。`migrate` 会按客户端能力推送 `compress stub-v2` 兼容；修改后需重启 `router-vpn-openvpn.service`。
- 增加 OpenVPN management UNIX socket（`/var/run/router-vpn-openvpn.sock`），面板“连接”页的 OpenVPN 会话支持逐条点击“断开”；用户停用/删除/改密会同时踢掉其 OpenVPN 会话。`/api/status` 返回 `openvpn_ca`，设置页和用户详情提供“一键复制 CA”（同时保留下载 CA）。

## 已知限制 / 后续

- 面板当前是明文 HTTP，建议后续绑定域名并加 Caddy/Nginx HTTPS 后再长期公网使用。
- OpenVPN 服务端为兼容爱快保持 `ping 10`（不设 `ping-restart`），客户端异常断线（不是正常收到退出通知）后会话可能暂时残留在状态文件/地址池中；在面板“连接”列表点击 OpenVPN 行的“断开”可立即清理（通过 OpenVPN 管理接口 `client-kill`），停用/删除/改密用户也会触发 OpenVPN 会话清理。`router-vpn-openvpn.service` 重启同样会清空全部会话。
- 本轮只实测了 OpenVPN 公网链路；WireGuard/L2TP 仅验证了服务监听、配置生成与面板状态，实际客户端握手需用路由器/客户端侧再测。
- 本机网络经过 Clash TUN，外部直连验证需绑定源地址（如 `curl --interface 172.16.0.2`），否则端口探测结果不可信。
