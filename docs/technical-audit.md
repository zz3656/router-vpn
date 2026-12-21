# RouterVPN 技术审计与迭代路线

日期：2026-12-21

## 调研对象与取舍

对比了 W-UI（`AbolfazlTafakori/w-ui`）和 wg-easy 的功能模型：

- W-UI 面向订阅/计费：配额、到期、设备数、订阅链接、客户端 App、nftables 内核配额、Telegram 机器人、备份/恢复、多接口/多出口。RouterVPN 当前阶段先做“面向路由器的轻量单机运维面板”，但“订阅/计费/配额”已明确作为基础功能稳定后的下一阶段目标保留；其中 nftables 内核级配额执行思路值得后续直接借鉴。
- wg-easy 面向 WireGuard 单协议：多语言、2FA、OAuth、Prometheus 指标、按客户端流量曲线、二维码、一次性链接。RouterVPN 已覆盖多协议配置下载；后续可补指标导出、二维码、只读监控账号，优先级低于稳定性与故障可观测性。

## 本轮已落地

- 修复 OpenVPN status v2/v3 真实格式（`HEADER,CLIENT_LIST,...`）解析，状态文件升级后不再丢失在线会话。
- L2TP 稳定性：定位到爱快客户端不回复服务端 LCP echo-request，`lcp-echo-failure 4` 使会话约 2 分钟被服务端断开并触发无限重拨重连；已关闭服务端 LCP echo 失败（`lcp-echo-interval 0` / `lcp-echo-failure 0`），增加 `/etc/ppp/ip-up.d/router-vpn` 在新会话建立时终止旧 pppd，strongSwan 改为 `uniqueids=yes`，面板定时清理无 XFRM SA 的残留 ppp。
- 用户管理：停用、删除、修改密码时主动断开该用户的活动 L2TP 会话；会话页展示 L2TP 流量与连接时间，并支持手动断开 L2TP 会话（`POST /api/sessions/close`）。
- 可观测性：事件日志持久化到 `/var/lib/router-vpn/events.json`（0600，最多 200 条，面板重启保留）；问题检测新增 NAT/转发规则缺失；启动与协议操作时重启 `router-vpn-nat.service` 以修复被清空的防火墙规则。
- OpenVPN 服务端配置：`data-ciphers AES-256-GCM:AES-128-GCM:AES-256-CBC:AES-128-CBC`；保留 `ping 10` 而**不设** `keepalive`/`ping-restart`——实测爱快 OpenVPN 2.4.7 空闲时不回复服务端 ping，`keepalive 10 60` 会触发 `Inactivity timeout (--ping-restart)` 每约 2 分钟踢掉正常会话，已回退。历史日志显示旧配置下 iKuai 会话约 2 小时会因 `tls-error` 重连，仍待处理。
- 工程与自动化：启动时幂等重写受管守护进程配置；`dev/reset-password.sh`；root 所有的 `/usr/local/sbin/router-vpn-admin` + 一次性 sudoers 授权，支持无人值守的 `deploy`、`restart-panel`、`restart-l2tp`、`restart-openvpn`、`restart-wireguard`、`reset-password`、`status`。

## 仍待验证 / 后续优先级

P1（稳定性与真实环境验证）：

1. 爱快重新拨号后验证 L2TP 会话持续时间、是否不再出现 `Serial link appears to be disconnected` 周期掉线、是否仅保留一个 ppp 会话。
2. 用真实客户端验证 OpenVPN 与 WireGuard 下载配置可用，并检查会话页数据（OpenVPN v3 状态文件、WG 握手、L2TP 流量）。
3. OpenVPN 在线会话强制断开：当前仅新连接受禁用/改密影响；可开启 OpenVPN management 接口实现 `kill`，或在用户停用时按需重启 OpenVPN（会断开该协议所有客户端）。

P2（运维能力）：

4. 系统历史持久化（分钟级序列落盘，支持 48h/7d，当前仅内存 24h）。
5. 配置备份/恢复（导出/导入 state，校验 schema 与权限）和自动备份轮转。
6. Prometheus 指标端点（只读、token 鉴权）与更细的接口/会话吞吐。
7. WireGuard 配置二维码/一键复制；接口表合并地址池水位视图。

P3（安全增强，保持单机轻量）：

8. 可选内置 HTTPS 或文档化 Caddy/Nginx 反代模板；HTTPS 下已自动加 Secure Cookie/HSTS。
9. 管理员改名、2FA/单次登录令牌、审计日志中包含来源 IP。
10. OpenVPN 服务端证书在 `public_host` 变更后自动重签（保持同一 CA，客户端无需重新导入 CA）。

## 下一阶段（基础功能稳定后）

- **订阅**：每个用户生成可更新的订阅链接（协议配置集合，可选二维码/Clash/通用格式），支持吊销/轮换。
- **计费**：套餐、有效期、价格与支付/续费记录，先做轻量手工记账与到期提醒，不一开始就引入复杂支付渠道。
- **配额**：按用户/套餐统计流量并在达到上限后限制或停用；优先评估 nftables `quota` 内核强制（借鉴 W-UI），同时保留轮询降级，避免监控进程在数据路径上造成超额。
- 设计顺序：先稳定协议与配置一致性 → 引入用户/套餐/订阅数据模型（考虑从 state.json 迁移到 SQLite）→ 计费与配额执行 → 客户端订阅入口与通知。

## 明确不做

- PPTP：Ubuntu 26.04 官方源不可用且协议已过时。
- 短期不引入浏览器端复杂支付网关与独立客户端 App；先把单机面板的订阅、计费、配额主链路做可靠。
