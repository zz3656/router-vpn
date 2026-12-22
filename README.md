# RouterVPN

当前版本：**v1.0.0**（版本规则见 `docs/VERSIONING.md`）

一个面向爱快、RouterOS 等路由器客户端的轻量 VPN 服务端与管理面板，纯 Go 标准库实现，嵌入式前端无需 Node 构建即可运行。

当前版本支持：

- **OpenVPN**：自定义 UDP 端口（默认 1194），CA + 用户名/密码认证，不要求 tls-crypt（兼容爱快 OpenVPN 客户端），支持 LZO 压缩开关。
- **L2TP/IPsec**：可自定义 UDP 端口（默认 1701）+ IKEv1/500/4500，PSK + 用户名/密码，IKE 提议包含 `modp3072`（兼容爱快），带 DPD 保活参数。
- **WireGuard**：自定义 UDP 端口（默认 51820），每个用户独立密钥和 IP。
- **管理面板**：登录会话与 CSRF 校验、概览实时监控（接口吞吐、系统资源趋势、连接趋势、接口状态）、用户管理（新增/编辑/停用/重置密码/WG 密钥/流量与计费）、服务启停/重启/自定义端口与开机自启、独立连接页与分类事件日志、设置页（公网地址/DNS/面板监听端口）、路由器接入指南。
- **账号权限与拨号限制**：每个用户可单独开通 OpenVPN、L2TP/IPsec、WireGuard（`allowed_services`）；支持最大同时拨号数（`max_sessions`），超出时自动断开较早会话并写事件日志。
- **计费与流量统计**：独立计费规则页（周期、流量配额、上/下行带宽、流量单价模板）；在线连接实时速率、本次连接与本期累计流量；自然周/月/季度/年及一次性流量套餐；80% 配额告警、用尽自动停用、新周期自动恢复；`tc` 带宽限制；按流量单价扣减余额、余额不足自动停用。
- **易用性增强**：用户批量操作、Ctrl/Cmd+K 全局搜索、抽屉未保存修改保护、端口与密码随机生成、面板端口可修改并自动放行防火墙、三套主题（浅色/深色/纯黑）与响应式移动端布局。
- **安装与升级**：提供 `scripts/install-vps.sh` 一键安装/升级脚本；支持 systemd 管理全部服务，升级时只重启面板不中断 VPN 会话。

尚未包含的协议：IKEv2、PPTP、SSTP。PPTP 已过时且在 Ubuntu 26.04 官方源中不可用。

## GitHub 在线安装 / 更新

仓库已公开，可直接在 VPS 上执行一条命令完成首次安装或升级：

```sh
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh \
  | sudo bash -s -- --host VPS_IP
```

首次安装可追加 `--panel-port 28473`，例如：

```sh
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh \
  | sudo bash -s -- --host VPS_IP --panel-port 28473
```

脚本会自动从 GitHub 获取最新 Release 的预编译 Linux amd64 二进制（资产名 `router-vpn-linux-amd64`）和 `main` 分支上的远程安装脚本，完成依赖安装、首次初始化或升级（已有 `state.json` 时只替换二进制并重启面板）。

如果所在网络访问 GitHub API 受限或触发了未认证请求的频率限制，可以临时设置 `GITHUB_TOKEN` 环境变量提高限额，但不是必需。

发布新版本时需上传同名 Release 资产：

```sh
cp dist/router-vpn dist/router-vpn-linux-amd64
gh release create v1.0.1 dist/router-vpn-linux-amd64 --title v1.0.1 --generate-notes
```

详细说明见 `docs/vps-install.md`。

## 当前部署

- 局域网实验环境：服务端 `172.16.0.2`，面板 `http://172.16.0.2:8080/`
- 当前公网测试 VPS：服务端 `66.245.217.150`，面板 `http://66.245.217.150:8080/`（部署与实测记录见 `docs/vps-deployment.md`）
- 面板认证：管理员账号 `admin` + 密码登录，Cookie 会话（12 小时），状态变更带 CSRF 校验
- 运行方式：systemd 管理

## 代码与运行结构

- 源码：`/home/ceasar/projects/router-vpn`（旧路径 `/home/ceasar/router-vpn` 保留为符号链接）
- 运行二进制：`/opt/router-vpn/router-vpn`
- 状态文件：`/var/lib/router-vpn/state.json`（含管理员密码、用户密码和密钥，权限 0600）
- 流量账本：`/var/lib/router-vpn/usage.json`（按用户和计费周期持久累计，权限 0600，不在仓库中）
- 带宽限速脚本：`/opt/router-vpn/bandwidth.sh`（面板按在线受限用户生成并执行 `tc` 规则；临时设备清单 `/run/router-vpn-bandwidth.devs`）
- OpenVPN 配置：`/etc/router-vpn/openvpn/`
- WireGuard 配置：`/etc/wireguard/wg0.conf`
- L2TP/IPsec 配置：`/etc/ipsec.conf`、`/etc/ipsec.secrets`、`/etc/xl2tpd/xl2tpd.conf`、`/etc/ppp/options.xl2tpd`、`/etc/ppp/chap-secrets`

systemd 单元：

- `router-vpn.service`：面板
- `router-vpn-nat.service`：IP 转发和 NAT
- `router-vpn-openvpn.service`：OpenVPN
- `wg-quick@wg0.service`：WireGuard
- `strongswan-starter.service` / `xl2tpd.service`：L2TP/IPsec

## 路由器侧配置

### OpenVPN

1. 下载用户对应的 `.ovpn` 配置（面板中的 “OpenVPN 配置”）。
2. 认证方式选择账号认证。
3. 不要填写 tls-crypt / tls-auth 密钥。
4. CA 使用配置内附带的，或者面板的 “下载 OpenVPN CA”。
5. 服务端不推送默认路由。爱快 OpenVPN 客户端的“线路检测”会通过隧道访问检测目标，只加 `10.8.0.0/24` 时检测失败会让爱快在几秒后停掉数据面：请在“添加路由”中填写 `0.0.0.0/0`（全隧道），或将线路检测目标改为隧道内可达地址并同时添加对应路由；同一台爱快上不要同时启用带默认路由的 L2TP 和 OpenVPN 客户端（会互相抢占默认路由）。

### L2TP/IPsec

- 服务器：`172.16.0.2`
- 预共享密钥（PSK）：在面板“用户详情 → 接入地址”或“设置”页内查看
- 用户名/密码：面板用户列表中的账号
- IKE 提议已包含 `AES128/SHA256/MODP3072`、`AES128/SHA256/MODP2048` 等常用组合。

### WireGuard

导入面板下载的 `.conf`。客户端 AllowedIPs 默认是 `0.0.0.0/0`，在路由器上按需要改成策略路由使用的网段。

## 开发说明

纯 Go 标准库实现，无第三方 Go 依赖；前端为嵌入到二进制的 HTML + 按模块拆分的原生 JS/CSS（无需 npm 构建）。

当前 UI 设计约束见 `PRODUCT.md` 与 `DESIGN.md`。V2 的页面为：

- 概览：顶部运行状态与快捷操作（管理服务/历史趋势/日志/设置/重启全部 VPN）、问题横幅、资源趋势（CPU/RAM/Swap/存储）、接口吞吐、TCP/UDP 连接、主机/面板摘要、接口表、在线会话、最近事件
- 问题横幅：每个页面顶部显示 `/api/problems` 汇总的待关注项（协议服务停止/异常、WAN 缺失或离线、NAT 转发规则缺失、存储/内存阈值、同一用户重复 L2TP 会话、地址池将满），带跳转入口，全部正常时隐藏
- 历史趋势弹窗：`/api/system/history?range=5m|30m|1h|6h|24h`，展示 CPU、内存/Swap、网络吞吐、TCP/UDP 连接、存储、系统负载、面板内存 7 张图；2 秒原始序列保留 1 小时，1 分钟平均序列保留 24 小时（内存内，进程重启后重新开始）
- 用户：搜索/筛选、新增、停用、重置密码、重新生成 WG 密钥、删除、配置下载；停用、删除、改密或取消某协议开通会立即断开对应用户的活动 L2TP 会话和 OpenVPN 会话（取消 WireGuard 通过 `wg syncconf` 移除 peer）。添加用户时必须勾选至少一项开通服务并设置最大同时拨号数（默认 1）；用户列表在用户名下显示已开通服务徽标与拨号上限。用户行提供独立的“计费”按钮（直接打开并定位到“流量与计费规则”，不需要在详情里向下寻找）和“详情”按钮；详情中可修改“开通服务与拨号限制”、下载已开通服务的配置；计费区域显示当前周期起止、双向累计/配额进度、预付费余额，可设置自然月/自定义周期（起始日期）、每周期配额、上/下行限速、流量单价，并支持管理员手工充值。
- 服务：OpenVPN / L2TP/IPsec / WireGuard 的启停、重启与故障提示
- 连接：在线隧道协议筛选，表格分列显示**来源 IP**、**来源端口**、**连接时间**、**在线时长**（`remote_ip`/`remote_port`/`online_seconds`）、**实时速率**（`rx_rate`/`tx_rate`，B/s）、**本次连接累计**（`bytes_rx`/`bytes_tx`，重连归零）和**本期累计**（`period_rx_bytes`/`period_tx_bytes`，来自持久账本，含本次连接、重连不清零；旧版账本低于本次连接计数时会在下一轮采样自动补齐），有配额时显示本期累计/配额；L2TP 会话和 OpenVPN 会话都可手动断开（L2TP 断开 ppp 接口；OpenVPN 通过 `/var/run/router-vpn-openvpn.sock` 管理接口 `client-kill`，路由器随后会自动重拨）
- 日志：按级别、分类和关键词筛选事件，包含客户端上下线记录（OpenVPN/L2TP/WireGuard 上线、下线及自动断开重复 OpenVPN 会话）；事件同时写入服务端 journal（`journalctl -u router-vpn`，`event[info][client]: ... | protocol=... user=... tunnel=...`），并持久化到 `/var/lib/router-vpn/events.json`（0600，最多保留 1000 条，面板重启后仍在）。事件带 `category`（system/auth/client/user/service/billing/settings）与结构化 `details`，支持 API `category`/`level` 过滤；管理端非 GET API 与 5xx 响应另记 `access[api]` 访问日志，详见 `docs/logging.md`。
- 设置：公网访问地址、DNS、L2TP PSK、WireGuard 公钥、CA（支持一键复制 PEM 或下载文件）、管理员密码和路由器接入指南

概览的 `/api/system` 每 2 秒采样一次，保留最近 90 个采样点（约 3 分钟）；资源卡、吞吐/连接图、实时速率、主机摘要和接口表随页面停留在线刷新。在线会话与每会话实时流量（`rx_rate`/`tx_rate`，字节/秒）同样每 2 秒刷新；服务状态、用户和事件列表每 10 秒静默刷新一次；吞吐和连接图支持悬停查看采样点时间与数值。接口流量监控只展示 WAN 与在线接口，不展示 Linux 残留的 down VPN 接口；采样来自 `/proc/stat`、`/proc/meminfo`、`/proc/net/sockstat`、`/proc/net/dev`、`/sys/class/net`，磁盘占用通过 Linux `statfs` 获取，面板内存/协程来自 Go runtime。

在线会话的采集方式：OpenVPN 读取状态文件并兼容 status-version 1/2/3（新生成的 `server.conf` 写入 `status ... 2` 与 `status-version 3`，需 OpenVPN 重启后生效，状态文件每 2 秒刷新一次，匹配面板实时流量刷新节拍；v2/v3 的 `HEADER`/`CLIENT_LIST` 前缀行会按表头列名解析，并支持制表符和逗号两种分隔；v1 的 `CLIENT_LIST` 没有虚拟 IP 列，会从 `ROUTING TABLE` 的 `Virtual Address` 按 Common Name/Real Address 回填隧道 IP）；WireGuard 取 `wg show wg0 dump` 中 180 秒内握手的对端；L2TP 取 `ip -4 -o addr show` 的 `ppp*` 接口，隧道 IP 用对端分配的地址，来源地址优先取 `ip l2tp show session/tunnel`，当 `force userspace = yes` 导致内核 L2TP 表为空时，按 `/run/pppN.pid` 对应 pppd PID 匹配 `journalctl -u xl2tpd` 中最近的 `Call established with IP, PID: N` 记录，因此在线列表和上下线日志都能显示 L2TP 公网来源地址。

后台会话监控（`session_watch.go`，每 2 秒）做三件事：① 对比前后两次在线会话，向事件日志和服务端 journal 写入「客户端上线/下线」记录（含用户名、隧道 IP、来源地址或接口名）；面板启动时已在线会话会立即补记上线，L2TP 会话键包含建立时间（`Since`），同一 `ppp` 接口重拨也会记录上下线；② 用上次采样的字节计数差计算每会话实时速率（`/api/sessions` 的 `rx_rate`/`tx_rate`，字节/秒）；计数器未刷新时沿用上次速率最多 6 秒避免 0 B/s 闪烁，空闲超时后归零并在下次突发流量时重新起算；采样间隔小于 0.5 秒时沿用上次速率，避免抖动；③ 同一用户名出现多个 OpenVPN 会话时，通过管理接口 `client-kill` 断开较旧的会话，日志记为「自动断开重复会话」，面板恢复为单一 OpenVPN 会话（不同用户名不受影响）。同一轮监控还会把各协议字节计数增量写入持久流量账本、执行配额/余额结算与自动停用/恢复，并在受限用户的在线接口或限速配置变化时重新下发 `tc` 规则。首次发现的在线会话会把其当前累计计数计入本期账本（含面板启动前已产生的本次连接流量），且每轮保证账号本期累计不小于任一在线会话的本次连接累计（自动修复旧账本的基线缺口）。

首页信息架构参考并整合了 W-UI 的概览优点（资源卡 + 迷你趋势、跨接口吞吐与累计/峰值、TCP/UDP 连接曲线、主机/面板摘要、接口表），保留 RouterVPN 的浅色蓝色运维风格。详细调研与取舍见 `docs/w-ui-research/RESEARCH.md`。

界面支持 **浅色 / 深色 / 纯黑** 三套主题，顶栏主题按钮循环切换并写入 `localStorage`；默认浅色。主题会同步覆盖导航、表格、表单、抽屉、弹窗、状态徽标以及 Canvas 图表配色。

V2 设置保存说明：

- 公网地址或 DNS 变更会写入 state（当前 schema 8）并重写 OpenVPN/L2TP/WireGuard 配置。
- DNS 变更会重启运行中的 OpenVPN；公网地址变更会重启运行中的 L2TP/IPsec，现有客户端需要重连。
- 公网地址变更不会自动重新签发 OpenVPN 服务端证书。
- 即使设置值未变化，保存也会重写受管配置文件（幂等），用于修复上次写入部分失败后的配置漂移。

流量累计与计费说明（schema 8，实施记录见 `docs/billing-implementation.md`）：

- **预置规则**：首次升级到 schema 6/7（或全新安装）会自动预置 4 条可编辑规则：`100G 流量包`（100 GB，`cycle_mode=none`，不限时间，用完自动停用，不限速）、`500G 流量包`（500 GB，`cycle_mode=none`，不限时间，用完自动停用，不限速）、`包月不限量（限速）`（自然月不限流量，上行 1024 kbit/s、下行 4096 kbit/s）、`包季不限量（限速）`（自然季度不限流量，上行 1024 kbit/s、下行 4096 kbit/s）。已存在自定义规则的状态不会追加；现有用户不会自动套用预置规则，仍保持自定义/不限量，需在添加用户或用户“计费”里手动选择套用。
- **套餐类型**：套餐分两类。**流量套餐**（`cycle_mode=none`）不限时间，全部流量永久累计，用完为止；**周期套餐**支持自然周（`week`，周一开始）、自然月（`month`）、自然季度（`quarter`，按 Jan-Mar/Apr-Jun/Jul-Sep/Oct-Dec 划分）、自然年（`year`），每个自然周期独立累计、周期切换后重新计量。旧的 `custom` 自定义天数仍保留用于兼容已有规则/用户，界面只对已有自定义项显示“自定义天数（旧）”。

- **计费规则页**：左侧导航“计费”维护规则，每条规则包含名称、说明、自然月/自定义周期、每周期流量配额、上/下行带宽限制和流量单价。`POST /api/billing/rules` 新建、`PUT /api/billing/rules/<id>` 编辑、`DELETE /api/billing/rules/<id>` 删除（仍有用户套用时返回 409）。
- **添加用户**：添加用户抽屉中的“计费规则”下拉框可选择一条规则（或“不套用规则”），创建时即把规则复制到该用户并记录 `billing_rule_id`；显示规则字段摘要。用户列表中“本期流量”会按套用后的配额计算。
- **用户套用/改派**：用户行的“计费”按钮或用户详情的“流量与计费规则”里，可在“套用计费规则”下拉框选择规则或切换为“自定义（不套用规则）”。套用规则时下方周期/配额/带宽/单价字段锁定显示规则值；选择自定义后解锁可单独编辑。直接调用 API 修改单个用户计费字段会自动取消规则关联，避免后续规则修改覆盖手工值。
- **规则编辑同步**：修改规则会同步所有仍在套用该规则的用户（保留自定义周期的起始日，不重开当前周期）；删除规则前必须先把用户改派到其它规则或取消套用。余额仍按用户在“计费”中手工充值；规则不含余额。

- 在线连接页的“本次连接”累计来自协议计数器，重连会归零；“本期累计”写入 `/var/lib/router-vpn/usage.json`（0600），按账号和计费周期持久保存，重连/重拨/面板重启不清零。历史累计可从 `GET /api/usage` 读取。
- 周期支持自然月（默认按 `Asia/Shanghai`，可用 `ROUTER_VPN_BILLING_TZ` 覆盖）和自定义天数（起始日 + 每 N 天滚动）。流量按双向 `rx + tx` 计；界面/单价的 1 GB 按 `1024³` 字节（GiB）计算。
- 每用户可设置每周期流量配额、上行/下行 kbit/s 限速、流量单价（元/GB）。配额达到 80% 写警告事件、达到 100% 自动停用账号（断开现有 OpenVPN/L2TP 会话并拒绝后续认证）；新周期自动恢复因配额停用的用户。余额只对设置了单价、且产生费用的账号扣减，余额不足自动停用；管理员在用户详情手工充值后恢复。
- 每用户可设置 `allowed_services`（`openvpn`/`l2tp`/`wireguard`，至少一项）与 `max_sessions`（OpenVPN+L2TP 同时在线会话上限，0 = 不限制，新账号默认 1，范围 0-100）。空/缺省的 `allowed_services` 表示旧账号兼容的全部服务；取消某协议开通会立即从认证/对端配置移除并断开该协议现有会话；配置下载接口对未开通服务返回 403。超过 `max_sessions` 时由 2 秒会话监控保留最新会话、断开较早的 OpenVPN/L2TP 会话并记录事件（WireGuard 按服务权限和单一密钥管理，不计入拨号上限）。
- 已有用户升级后新字段为空/0，默认不限量、不限速、不按金额扣费；`state.json` 中 `schema` 升为 8（schema 8 新增每用户 `allowed_services` 与 `max_sessions`，旧用户两项为空/0 时保持全部服务与原有拨号行为）。
- 带宽限制由面板生成 `/opt/router-vpn/bandwidth.sh` 并执行 `tc`：下行用 HTB 按目的隧道 IP 分类，上行用 ingress police 按源隧道 IP 限速；仅对当前在线受限会话生效，重新连接后下一轮 2 秒监控自动重新下发。依赖系统安装 `tc`（iproute2），按单条活动隧道生效，不跨协议聚合限速。
- 账本每 2 秒从协议计数器增量结算；新会话首次采样会计入当前累计计数，面板重启后游标保留在 `usage.json` 中。若 `usage.json` 被删除/损坏，会从当前在线会话计数重新建立基线（当前会话流量会计入，但其他历史周期累计会丢失）。`events.json` 保留计费设置修改、充值、配额/余额告警和自动停用/恢复记录。
- 暂未实现在线支付、发票、自动套餐续费和复杂月度日历（如“每月第几个工作日”）；当前由管理员手工充值/调整余额。

用户地址分配说明：

- WireGuard（`10.66.0.0/24`）和 L2TP（`10.77.0.0/24`）从 `.2` 到 `.254` 分配，永远选择当前最低的空闲地址；删除用户后会立即释放并复用地址，不再只增不减。
- `wg_next_ip` / `l2tp_next_ip` 仅作为兼容旧 state 的高水位记录保留，不再作为分配依据。

登录与会话安全：

- 同一客户端 IP 在 5 分钟内连续失败 10 次会触发 5 分钟锁定，期间返回 HTTP 429 和 `Retry-After`（错误信息里也会显示等待秒数）；成功登录会清除失败计数；锁定状态保存在面板内存中，重启后清空。
- 限流按 TCP 直连对端 IP 计算，不信任 `X-Forwarded-For`。若面板挂在反向代理后面，所有请求会共享代理 IP，需要按代理层限流或调整部署。
- 面板 HTTP 服务设置读头/读/写/空闲超时，收到 SIGTERM/SIGINT 会优雅关闭；响应头包含 CSP、`Permissions-Policy`，HTTPS（含 `X-Forwarded-Proto: https`）时追加 HSTS。
- `state.json` 写入会 `fsync` 临时文件并原子重命名；用户配置写入失败时会回滚内存和磁盘状态，避免“状态已改、配置未生效”。
- 面板以 root 启动时会按 state 幂等重写受管守护进程配置（OpenVPN/L2TP/IPsec/WireGuard），用于把模板修复同步到已有安装；不会主动重启 VPN 守护进程。启动时还会重启一次 `router-vpn-nat.service` 以重新确保 NAT 规则存在。
- OpenVPN 服务端配置使用 `compress migrate` 兼容爱快 2.4.7 默认 LZO；不设置 `keepalive`/`ping-restart`（实测爱快 2.4.7 不回复服务端 ping，`keepalive 10 60` 会在约 2 分钟时断开正常会话；当前依赖客户端会话监控清理重复会话）。`data-ciphers AES-256-GCM:AES-128-GCM:AES-256-CBC:AES-128-CBC` 已显式配置。爱快客户端的线路检测必须能经隧道访问检测目标：路由仅填写 `10.8.0.0/24` 时检测失败会导致数据在数秒后停止；测试中填写 `0.0.0.0/0`（全隧道）后内网 OpenVPN 会话保持单一、网关/公网 ping 连续正常。
- 问题检测会读取 `iptables -t nat -S POSTROUTING` 与 `iptables -S FORWARD`，NAT/转发规则被清掉时给出 `nat.missing` 错误；重新部署/重启面板会重跑 NAT 服务。`/opt/router-vpn/nat.sh` 在检测到 UFW 处于 active 时会自动放行面板 8080/tcp 与 OpenVPN 1194/udp、L2TP 1701/udp、IKE 500/udp 与 4500/udp、WireGuard 51820/udp；面板以 root 启动时会同步重写该脚本并重启 `router-vpn-nat.service`。脚本同时为 `10.8.0.0/24`、`10.66.0.0/24`、`10.77.0.0/24` 添加 `ip rule ... lookup main pref 8000-8002`，避免宿主机上的 Clash/Mihomo 等策略路由把 VPN 转发流量劫持到代理 TUN 导致公网访问超时。

L2TP 兼容与清理说明：

- 爱快等 L2TP 客户端不回复服务端 PPP LCP echo-request，原来的 `lcp-echo-failure 4` 会让每个会话约 2 分钟后被服务端断开并触发无限重拨。生成的 `/etc/ppp/options.xl2tpd` 现在显式写入 `lcp-echo-interval 0`、`lcp-echo-failure 0`。
- xl2tpd 全局配置写入 `force userspace = yes`，让 pppd 走用户态 pty 模式（`pppX <--> /dev/pts/N`），避开 Ubuntu 26.04 内核 `pppol2tp` LNS 模式下数据面不通/断流的问题。
- `/etc/ppp/ip-up.d/router-vpn` 钩子在新 ppp 接口完成 IPCP 时，终止同一对端 IP 的旧 `pppd` 进程（只结束 ifindex 更小的旧接口），避免重拨瞬间两个 ppp 接口争抢同一用户地址造成回程路由错乱。
- strongSwan 配置改为 `uniqueids=yes`，同一对端重新拨号时替换旧 IKE SA；失效客户端由面板每 30 秒检查一次 XFRM SA，连续 3 次（约 90 秒）确认对端已无 IPsec SA 后发送 SIGTERM 清理残留 pppd。
- 如果调整了 strongSwan 配置模板（例如从旧版本升级到 `uniqueids=yes`），需要重启一次 `strongswan-starter.service` 和 `xl2tpd.service` 才会加载 `ipsec.conf`；ppp 选项和 ip-up 钩子在下次拨号时自动生效。

本地构建（macOS 交叉编译 Linux；本机 Ubuntu 可直接用项目内的用户态 Go 工具链 `.toolchain/go/bin`，无需 sudo）：

```sh
export PATH="$PWD/.toolchain/go/bin:$PATH"
go vet ./...
go test ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o dist/router-vpn .
```

测试覆盖 OpenVPN 状态文件（status-version 1/2/3，含 v2/v3 的 `HEADER,CLIENT_LIST` 真实前缀格式）解析、L2TP 会话地址与远端
地址、设置与主机名校验、状态迁移、配置生成、安全响应头（CSP/Permissions-Policy/HSTS）与登录 Cookie、登录限流与锁定、地址池回收复用、计费周期/流量成本/持久账本/配额与余额自动停用恢复/充值，以及带宽规则和 `tc` 脚本生成。

本地预览（不写系统目录，以当前用户运行 `dist/router-vpn`，用 `dev/` 下的假数据）：

```sh
./dev/run-preview.sh
```

日常免密部署（一次性安装 root 所有的 `/usr/local/sbin/router-vpn-admin`，之后 `sudo -n /usr/local/sbin/router-vpn-admin deploy` 即可）：

```sh
sudo ./dev/install-admin-helper.sh
```

默认监听 `http://127.0.0.1:18080/`（管理员 `admin` / `smoke-pass-123`，仅限本地预览），
可用 `ROUTER_VPN_LISTEN` 覆盖。非 root 启动时 `systemctl start router-vpn-nat.service`
会等待 polkit 约 15 秒后才继续，属预期现象。说明见 `dev/README.md`。

一键安装到全新 VPS（本地执行，自动构建/上传二进制、安装依赖、init、启用服务，详见 `docs/vps-install.md`）：

```sh
./scripts/install-vps.sh root@VPS_IP --host VPS_IP [--panel-port 28473]
```

已有安装再次执行会自动进入升级模式，只替换二进制并重启面板，不重启 VPN 守护进程。详见 `docs/vps-install.md`。

初始化生成 CA、WireGuard 密钥、PSK、管理员账号：

```sh
sudo /opt/router-vpn/router-vpn init
```

启动面板：

```sh
sudo systemctl enable --now router-vpn.service
```

## 安全说明

这是内网测试/早期版本：

- 面板已使用登录会话、HttpOnly Cookie 与 CSRF 校验；当前仍走 HTTP，面向公网前应加 HTTPS（Caddy/Nginx）。
- 密码协议需要明文保存密码（L2TP/CHAP 需要）；状态文件权限为 0600，仅 root 可读。
- 管理员会话保存在进程内存中，面板重启后需要重新登录。
- 公网部署前请在“设置”页修改 `public_host`/DNS，并按需要重新签发 OpenVPN 服务端证书；当前默认是局域网地址 `172.16.0.2`。
- 管理员初始密码是 `init` 时随机生成的，没有固定默认值。忘记密码时用 `sudo ./dev/reset-password.sh [新密码]` 重置（只重启面板服务，不影响 VPN 客户端）；不给参数会生成随机密码并打印。
