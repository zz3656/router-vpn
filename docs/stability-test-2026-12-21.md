# 本地稳定性测试记录

日期：2026-12-21 22:15–22:28（CST），服务端 172.16.0.2，爱快客户端 172.16.254.252。

## 方法

- OpenVPN 端到端：通过 `/api/users/test/openvpn` 生成真实客户端配置，使用 OpenVPN 2.7 `dev null` 模式在本机完成 TLS/用户名密码认证（不创建 tun、不改路由），验证服务端认证、地址池、status-version 3 状态文件解析和 `/api/sessions`。
- 线上客户端：爱快同时启用 OpenVPN 2.4.7 与 L2TP 客户端连接本机；每次部署后通过 `/api/sessions`、`/api/problems`、`/api/system` 及 `journalctl -u router-vpn-openvpn -u xl2tpd -u strongswan-starter` 采样。
- 采样周期 15–20 秒，连续约 5 分钟；另回溯 22:16 起完整日志统计。

## 结果

- **OpenVPN 本机测试**：认证成功，服务端分配 `10.8.0.2`，`/api/sessions` 正确显示 protocol/username/tunnel_ip/remote/since/bytes；客户端退出后服务端按现有规则清理。
- **OpenVPN + 爱快**：`keepalive 10 60` 会导致 iKuai 会话约 2 分钟被服务端以 `Inactivity timeout (--ping-restart)` 断开（已回退为 `ping 10`）。22:23:17 回退部署后，爱快 OpenVPN 于 22:24:00 建立并持续保持到 22:28 之后，无 `ping-restart` 断开。历史日志另显示旧配置下约 2 小时会出现 `SIGUSR1[soft,tls-error]` 重连，待后续处理。
- **L2TP**：22:16–22:28 共建立 10 个 L2TP 调用；`Serial link appears to be disconnected` 计数为 **0**，`xl2tpd` 主动终止 pppd 计数为 **0**，说明服务端不再因 LCP echo 超时踢会话。每次爱快发起新拨号时，`/etc/ppp/ip-up.d/router-vpn` 钩子关闭旧的同名 IP pppd，`/api/sessions` 始终只显示一个 L2TP 会话，`/api/problems` 无重复会话告警。
- **爱快重拨节律**：L2TP 服务端记录的建立时间为 22:16:18、22:19:18、之后约每 69 秒一次（22:20:27、22:21:36、22:22:45、22:23:55、22:25:04、22:26:13、22:27:23、22:28:32）。服务端未断开它，属于客户端发起的新拨号，符合爱快“间隔时长重拨”设置为 1 分钟的表现；需在爱快 L2TP 客户端检查/关闭该选项后再测。
- **面板稳定性**：采样期间 CPU 0.4–1.8%（偶发 4.9% 为操作峰值），内存使用约 12.7%，面板进程 RSS 12–18 MB，goroutine 5–7，全部协议服务 active，`/api/problems` 为空。

## 待验证

1. 关闭爱快 L2TP 客户端的间隔/定时重拨后，连续观察 10 分钟以上是否保持单一长会话。
2. OpenVPN 长稳：观察是否在约 2 小时出现 `tls-error`；如复现，评估服务端/客户端 `reneg-sec` 与 OpenVPN 2.4.7 兼容性。
3. 真实流量路径（经 VPN 访问内网/外网、NAT）尚未在此轮验证。
