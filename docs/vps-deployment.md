# VPS 部署与实测记录（66.245.217.150）

部署日期：2026-12-21～22（CST），源码为本地 `~/projects/router-vpn` 最新版本；`23.106.136.88` 仍在**生产环境使用且可达**（2026-12-22 复测 ping 0% 丢包、面板 8080 HTTP 200），本文的测试 VPS `66.245.217.150` 为另行部署的测试机。

## 主机环境

- 公网地址：`66.245.217.150`（enp1s0，`66.245.217.150/23`，默认网关 `66.245.216.1`）
- 系统：Ubuntu 26.04.1 LTS，内核 `7.0.0-48-generic`，x86_64
- 资源：1 vCPU、950 MB 内存、约 2.4 GB Swap、23 GB 磁盘（可用约 16 GB）
- 镜像默认启用 UFW，只放行 22/tcp；`router-vpn-nat.service` 会检测 UFW 处于 active 时自动放行 8080/tcp、1194/udp、1701/udp、500/udp、4500/udp、51820/udp（面板启动时也会重写并重启 NAT 单元）。
- Ubuntu 26.04 自带 AppArmor 的 `wg` 配置档默认只允许读取 `/etc/wireguard/` 等路径；不要把 WireGuard 配置文件放在 `/tmp` 后再执行 `wg setconf`（服务端配置在 `/etc/wireguard/wg0.conf`，不受影响）。

## 安装步骤

```sh
apt-get update
apt-get install -y openvpn strongswan-charon strongswan-starter strongswan-swanctl \
  xl2tpd ppp wireguard-tools iptables openssl ca-certificates

install -m 0755 dist/router-vpn /opt/router-vpn/router-vpn
ROUTER_VPN_PUBLIC_HOST=66.245.217.150 /opt/router-vpn/router-vpn init

systemctl enable --now router-vpn-nat.service router-vpn.service \
  router-vpn-openvpn.service wg-quick@wg0.service strongswan-starter.service xl2tpd.service
```

已安装版本：OpenVPN 2.7.0、strongSwan 6.0.4、xl2tpd 1.3.20、ppp 2.5.2、wireguard-tools 1.0.20250521、iptables 1.8.11。

## 运行状态

- 面板：`http://66.245.217.150:8080/`（管理员 `admin`，初始化随机密码只在部署输出中提供，不写入仓库）
- 监听端口：
  - TCP 8080：面板
  - UDP 1194：OpenVPN
  - UDP 500 / 4500：strongSwan IKEv1
  - UDP 1701：xl2tpd
  - UDP 51820：WireGuard
- systemd：`router-vpn-nat`、`router-vpn`、`router-vpn-openvpn`、`wg-quick@wg0`、`strongswan-starter`、`xl2tpd` 全部 active + enabled
- 受管配置：`/etc/router-vpn/openvpn/server.conf`（`keepalive 10 60`、`compress migrate`、`management /var/run/router-vpn-openvpn.sock unix`、`status ... 5`）、`/etc/wireguard/wg0.conf`、`/etc/ipsec.conf`（`uniqueids=yes`）、`/etc/xl2tpd/xl2tpd.conf`、`/etc/ppp/options.xl2tpd`（`lcp-echo-interval 0`/`lcp-echo-failure 0`）、`/etc/ppp/ip-up.d/router-vpn`；state 权限 0600。
- IPv4 转发已开启，`10.8.0.0/24`、`10.66.0.0/24`、`10.77.0.0/24` 的 MASQUERADE 规则出接口为 `enp1s0`。
- UFW 规则已验证包含 8080/tcp、1194/udp、1701/udp、500/udp、4500/udp、51820/udp。

## 实测结果（2026-12-21/22）

1. **面板公网可达性**：从本机经真实出口访问 `http://66.245.217.150:8080/` 返回 200，管理员 API 登录成功；`/api/status` 返回 `public_host=66.245.217.150`、CA 长度 1143、三个协议服务 running；`/api/problems` 为空。
2. **OpenVPN 公网握手/认证**：临时用户 `e2etest` 下载的 `.ovpn` 指向 `66.245.217.150:1194`；本机 OpenVPN 2.7 客户端通过公网 UDP 1194 完成 TLS + 用户名密码认证，获得 `10.8.0.2`，`PUSH_REPLY` 含 DNS/route-gateway/ifconfig AES-256-GCM；面板 `/api/sessions` 可见该会话。
3. **OpenVPN 数据面 + iKuai 压缩兼容**：在 VPS 本机创建独立 network namespace，以其作为客户端（`comp-lzo adaptive` 模拟 iKuai 压缩帧）经 `10.200.0.1:1194` 连接服务端：
   - 客户端日志收到 `PUSH_REPLY,...,compress stub-v2,...`，`compression: 'stubv2'`，无 `IP packet with unknown IP version=15`。
   - 隧道内 ping `10.8.0.1`：2/2 成功；经 OpenVPN 访问外网 `223.5.5.5`：3/3 成功；`10.8.0.0/24` MASQUERADE 计数增加。
   - 验证后 network namespace、veth、临时配置已全部清理。
4. **WireGuard 实际握手与数据面**：在 VPS 本机独立 network namespace 中按面板下载的配置建立临时 `wg0` 客户端（Endpoint 指向本机 veth `10.201.0.1:51820`）：
   - 服务端 `wg show wg0` 出现 `latest handshake` 与收发流量。
   - ping `10.66.0.1`：2/2 成功；经 WireGuard 访问 `223.5.5.5`：3/3 成功；`10.66.0.0/24` MASQUERADE 计数增加。
5. **会话管理**：删除临时用户 `e2etest` 后面板日志出现 `MANAGEMENT: CMD 'kill e2etest'`，OpenVPN 会话被清理；最终 `/api/users`、`/api/sessions`、`/api/problems` 均为空，`wg0` 无 peer、`/etc/ppp/chap-secrets` 无测试用户条目。
6. **L2TP/IPsec**：strongSwan 已加载 `routervpn-l2tp`（IKEv1、PSK、MODP3072 等提议），`xl2tpd` 监听 1701，500/4500/1701 UDP 已放行；本轮尚未用独立 L2TP 客户端完成实际拨号数据面测试（需要 iKuai 或第二台客户端对接）。
7. **OpenVPN 保活/失效会话清理（2026-12-22 追加）**：服务端改为 `keepalive 10 60`，`PUSH_REPLY` 向客户端下发 `ping 10, ping-restart 60`；用 `comp-lzo adaptive` 的 network namespace 客户端实测：
   - 空闲 135 秒后会话仍在线（期间客户端按 `ping 10` 发送保活，`Bytes Received` 从 0 增至 3237，未触发 `Inactivity timeout`）。
   - 对客户端 `kill -9` 模拟异常掉线后，约 131 秒服务端记录 `Inactivity timeout (--ping-restart)` 并移除会话，面板不再长期显示假在线。
   - 该配置必须与 `compress migrate` 同时启用；早期数据通道压缩不兼容时会误踢 iKuai 空闲会话。

## 本轮修复

- 新增 UFW 自动放行逻辑（`nat.sh`）：检测 UFW active 时放行面板与全部 VPN 端口；面板启动时同步重写 `nat.sh` 并重启 `router-vpn-nat.service`。
- 增加对应单元测试 `TestNATScriptOpensUFWPorts`。
- 更新本文档，记录新 VPS 环境、实测与已知限制。

## 已知限制 / 后续

- 面板当前为明文 HTTP，公网长期使用建议加域名和 HTTPS 反向代理。
- OpenVPN 服务端通过 `keepalive 10 60` 下发客户端保活并在约 120 秒后清理异常断线会话；已用 `comp-lzo adaptive` 客户端验证空闲 135 秒不掉、`kill -9` 后约 131 秒自动清理。仍需用真实 iKuai 客户端在线复测确认其处理推送的 `ping 10`/`ping-restart 60`。
- 真实 L2TP 客户端的端到端拨号数据面测试待补（当前仅验证服务配置、监听和端口放行）。
- 本机默认经过 Clash TUN，外部探测需绑定源地址（如 `curl --interface 172.16.0.2`）；VPS 镜像自带的 UFW 若不打开 8080 会表现为面板公网超时。

## 2026-12-22 01:43 面板更新（上下线日志 + 实时流量防抖 + 单 OpenVPN 会话）

VPS 部署二进制 SHA256：`b12ef8a096e17056b337892e27ce08a2b1cf1df33bd2929988a2a578b7d89047`（`/opt/router-vpn/router-vpn`，与本机 `dist/router-vpn` 一致）。重启 `router-vpn.service` 和 `router-vpn-openvpn.service`（为加载 `status ... 2`），`router-vpn-openvpn`/`xl2tpd` 保持 active。

本轮修复：

- 服务端日志：事件同时写入 systemd journal（`journalctl -u router-vpn` 可见 `event[info]: OpenVPN 客户端上线/下线：...`）和 `/var/lib/router-vpn/events.json`；面板启动时已连接会话也会补记上线，L2TP 会话键加入 `Since` 以识别同接口重拨。
- 实时流量：`status ... 2` 让 OpenVPN 状态每 2 秒刷新；速率缓存对未刷新的计数保持上次速率最多 6 秒，空闲后归零并在突发时重新起算，避免 0 B/s 闪烁；前端过滤器聚焦时不再暂停会话刷新。实测 iKuai 经 `ovpn_vps66` ping 223.5.5.5 时 `/api/sessions` 连续返回约 55–119 B/s 的非零速率（14 次 1 秒采样均非零）。
- 重复 OpenVPN：同一用户名的多个 OpenVPN 会话自动 `client-kill` 较旧者（不再要求同一来源 IP）；临时用户 `duptest` 双客户端实测日志出现「自动断开重复会话」与服务端 `MANAGEMENT: CMD 'client-kill ...'`，随后已删除测试用户并清理客户端。当前 VPS OpenVPN 仅 `xunmeng` 单会话在线（17:39 起持续）。
- 同批保留 L2TP 用户态修复：`force userspace = yes`；但 VPS 公网 NAT-T 下 L2TP 仍存在间歇 IPCP/数据面超时，待继续排查（本机同配置、同 iKuai L2TP 客户端用户态模式已稳定 2 分 42 秒并通过网关/外网 ping）。

验证命令：`gofmt -l *.go`、`go vet ./...`、`go test -count=1 ./...` 通过，前端脚本 `node --check` 通过。

## 2026-12-22 02:04 流量累计与计费系统（schema 4）

VPS 与本机部署二进制 SHA256：`5185436340173bfa9311ed9005ae08e6014f56c226763a4e8b3c3b121ef3f548`（与本机 `dist/router-vpn` 一致）。仅替换 `/opt/router-vpn/router-vpn` 并重启 `router-vpn.service`；OpenVPN/L2TP/WireGuard/strongSwan/NAT 服务保持 active，现有客户端未断开。

本轮新增：

- 持久流量账本 `/var/lib/router-vpn/usage.json`（0600，schema 4），按自然月（默认 Asia/Shanghai）或自定义天数周期累计双向流量；在线连接同时返回 `period_rx_bytes`/`period_tx_bytes` 等账号本期累计；原会话计数器仍作为“本次连接累计”。
- 配额策略：80% 告警、用尽自动停用（走已有会话清理路径）、新周期自动恢复；每用户上/下行 `tc` 限速（HTB 下行 + ingress police 上行，脚本 `/opt/router-vpn/bandwidth.sh`）；预付费余额按单价扣费、管理员手工充值/调整、余额不足自动停用、充值后恢复。现有 `xunmeng` 等未配置字段用户保持不限量/不限速/不扣费。
- 用户详情新增“流量与计费”表单与充值入口；用户列表显示本期流量/配额；连接页显示实时、本次连接累计、本期累计/配额。

验证结果：

- 本机部署后实测临时用户创建、计费字段 PATCH（自定义 7 天/配额/带宽/单价）、非法参数 400、充值 50 元、`/api/usage` 字段和清理；在线 `ppp0` 上临时限速出现 HTB `1:10 rate 2048Kbit` 与 `police rate 512Kbit`，清零后 qdisc 清理恢复；`test` 账号配额 200 B + 流量 252 B 触发 `enabled=false`/`disabled_reason=quota` 与事件“流量配额已用尽，自动停用”，恢复配额 0 并启用后恢复。
- VPS 上 `tc` 已有（`/usr/sbin/tc`），在临时 veth 验证 HTB/ingress police 命令语法通过；VPS `/api/usage` 显示 `xunmeng` 当前周期累计并持续增长，`usage.json` 权限 0600；临时 `billtest` 创建/字段 PATCH/充值/删除全流程通过。未修改 VPS 现有用户的计费限额，未重启任何协议守护进程。
- `go test ./...` 新增计费与带宽测试全部通过；前端脚本 `node --check` 通过，并在 1440px 桌面浅色、390px 移动深色验证用户列表、抽屉与自定义周期切换布局。
- 计费设计/实现记录见 `docs/billing-implementation.md`。

## 2026-12-22 02:13 修复在线会话的 L2TP 来源与 OpenVPN 隧道 IP

部署二进制 SHA256：`7e91e675c2d6b1f582a946e7cf8d9dc761b4482c44b4c1a5c6120de65bfadf54`（本机与 VPS 均已替换 `/opt/router-vpn/router-vpn` 并重启 `router-vpn.service`；协议服务保持 active）。

- OpenVPN：状态解析支持 `ROUTING TABLE`，v1 状态文件或临时缺少 `Virtual Address` 的会话从路由表按 Common Name / Real Address 回填隧道 IP；v2/v3 原有行为不变。预览 `alice` 现在显示隧道 IP `10.8.0.2`（原为 —）。
- L2TP：保留内核 `ip l2tp` 查询；在 `force userspace = yes` 下内核表为空时，新增 `/run/pppN.pid` → xl2tpd journal `Call established with IP, PID: N` 的 PID 映射（2 秒节流缓存，启动/选项卡读取当前 boot 日志），来源地址现在显示在 `/api/sessions` 和新的上下线日志中。本机生产 `test` 显示 `172.16.254.252`；VPS `xunmeng` 显示 `112.20.102.146`，OpenVPN 同时显示 `10.8.0.2`；预览 `alice` L2TP 显示 `172.16.254.252`。
- 新增/更新单元测试：v1 路由表回填隧道 IP、v3 缺失虚拟地址回填、xl2tpd PID/IP 解析；`go test ./...` 通过，`gofmt`/`go vet` 通过，前端无改动、`node --check` 通过。

## 2026-12-22 02:16 计费规则入口显性化

部署二进制 SHA256：`c367acc9d0e0f4f45ad12dfc43f84b869a0b988a18ae9f51b15b71cd4ec9dcee`（本机与 VPS 已替换二进制并重启 `router-vpn.service`；协议服务保持 active；本地预览 18080 也已用该二进制重启）。

- 用户列表每行新增“计费”主按钮，点击直接打开该用户抽屉并滚动定位到“流量与计费规则”；“详情”按钮保留原来的凭据/配置/密钥视图。
- 用户详情抽屉把“流量与计费规则”移到“账号凭据”之前，打开详情即可看到计费周期、每周期配额、上/下带宽限制、流量单价、余额充值与保存按钮，页面底部说明文字也同步提示。
- 预览通过 `node --check`，并在 1440px 浏览器中验证：点击 `alice` 的“计费”按钮后 `#billing-form` 可见、标题为“流量与计费规则”。

## 2026-12-22 02:26 独立计费规则页面与用户套用（schema 5）

部署二进制 SHA256：`d740e8299b6a99240189070b1e0ef483e1813997e31524a8de67775d7b54f44d`（本机、VPS 与本地预览均已更新；本机/VPS 只重启 `router-vpn.service`，协议服务保持 active）。

- 后端：新增 `BillingRule` 与 `User.billing_rule_id`，state schema 升到 5；新增 `/api/billing/rules` CRUD；添加用户可带 `billing_rule_id` 套用规则；编辑规则同步所有套用用户（保留自定义周期起始日）；仍有用户套用时拒绝删除（409）；单个用户字段直接 PATCH 会自动脱离规则。
- 前端：左侧导航新增独立“计费”页，可新建/编辑/删除规则并显示套用人数；添加用户抽屉新增计费规则下拉框和摘要；用户“计费”抽屉可切换规则或切回自定义，套用规则时字段锁定；预览模式 `ROUTER_VPN_PREVIEW=1` 跳过写 `/etc`/systemd，可在预览中完整操作增删规则与添加测试用户。
- 验证：`go test ./...`（新增规则 CRUD/同步/套用/脱离测试）、`go vet`、`gofmt`、`node --check` 全部通过；本机 API 实测规则创建、带规则创建用户、编辑规则同步、409 删除保护、脱离规则、删除规则与清理；预览 1440px 实测新建规则、添加用户时选择规则并看到摘要、用户计费抽屉显示规则并锁定字段、编辑规则同步用户；测试后已恢复预览 fixture 并重启，预览当前为 `alice`/`bob`、规则 0 条的干净状态。

## 2026-12-22 02:33 预置流量包规则与不限时间周期（schema 6）

部署二进制 SHA256：`3a9c426c4f097aac4777b9a6b86a8122c4fa83ba37fd444ed182cb722dc1611a`（本机、VPS、本地预览均已更新；本机/VPS 仅重启 `router-vpn.service`，协议服务保持 active）。

- 新增 `cycle_mode=none`“流量包（不限时间）”：流量永久累计、不按自然月重置，配额用尽自动停用；提高配额或改派更大流量包后恢复。`billingPeriod` 返回固定键 `total`，不再生成周期起止。
- schema 5→6 迁移自动预置 3 条规则（已有规则的状态不追加）：
  - `100G 流量包`：100 GiB，`none`，不限时间、不限速、用完自动停用；
  - `500G 流量包`：500 GiB，`none`，不限时间、不限速、用完自动停用；
  - `包月不限量（限速）`：自然月，流量不限量，上行 1024 kbit/s、下行 4096 kbit/s。
- 规则页、规则编辑抽屉、用户“计费”抽屉和 `billingRuleSummary` 均支持显示/选择“流量包（不限时间）”；100G/500G 用户计费面板显示“流量包（不限时间）· 长期有效（不按周期清零）”。现有用户仍为自定义/不限量，未自动套用预置规则。
- 验证：本机/VPS/预览 GET `/api/billing/rules` 均为 3 条预置规则、现有用户无 `billing_rule_id`；预览 1440px 截图确认规则表和添加用户下拉摘要；新增 `TestBillingPeriodNoCycleTrafficPackage`、`TestQuotaTrafficPackageDoesNotResetAndReenablesWhenRaised` 和 `TestNormalizeStateMigration` 预置断言全部通过，`gofmt`/`go vet`/`node --check` 通过。

## 2026-12-22 02:37 套餐分类：流量套餐 + 周期套餐（自然周/月/年）

部署二进制 SHA256：`41d35367df64930fefb1d2c480cb60d1021ae9322636454269847310bbb6eb20`（本机、VPS、本地预览均已更新；本机/VPS 仅重启 `router-vpn.service`，协议服务保持 active）。

- 套餐分类：流量套餐 `cycle_mode=none`（不限时间、永久累计）；周期套餐支持 `week`（周一开始 ISO 自然周）、`month`（自然月）、`year`（自然年）；保留旧 `custom` 兼容已有规则/用户，界面只对旧自定义项显示“自定义天数（旧）”。
- 周期键：`week:YYYY-Www`、`month:YYYY-MM`、`year:YYYY`，按 `Asia/Shanghai` 计算周期起止；周期切换后重新计量。
- 规则/用户计费下拉改为分组选择：流量套餐（不限时间（用完为止））/ 周期套餐（自然周、自然月、自然年）；规则页表头改为“套餐类型 / 周期”，预置规则显示“流量套餐（不限时间）”或“周期套餐·自然月”。
- 验证：本机 API 实测创建自然周规则、带规则创建用户、`/api/usage` 返回 `week:2026-W52`、`2026-12-21T00:00:00+08:00` 至 `2026-12-28T00:00:00+08:00`，清理后规则仍为 3 条预置；新增 `TestBillingPeriodNaturalYearAndWeek` 覆盖自然年、周一边界、周日同周、下周一换周和周期规则套用；`go test ./...`、`go vet`、`gofmt`、`node --check` 通过；预览 1440px 验证规则表与新建规则下拉分组。

## 2026-12-22 02:40 周期套餐新增自然季度与包季预置规则（schema 7）

部署二进制 SHA256：`b6b58d0f085936c0e539acd239621075b29df08ab5696443c7c834aa6a6b5e52`（本机、VPS、本地预览均已更新；本机/VPS 仅重启 `router-vpn.service`，协议服务保持 active）。

- 新增 `cycle_mode=quarter`：按自然季度（Q1 1/1-4/1、Q2 4/1-7/1、Q3 7/1-10/1、Q4 10/1-次年 1/1，默认 Asia/Shanghai）累计，周期键 `quarter:YYYY-Qn`，跨季度重新计量。
- schema 6→7 迁移为本机/VPS/预览补入预置规则 `包季不限量（限速）`：自然季度不限流量，上行 1024 kbit/s、下行 4096 kbit/s；规则页/规则编辑抽屉/用户计费抽屉的周期套餐下拉新增“自然季度”；表头仍为“套餐类型 / 周期”，新增规则显示“周期套餐·自然季度”。现有用户仍保持自定义/不限量，未自动套用。
- 验证：本机、VPS、预览 GET `/api/billing/rules` 均有 4 条规则且包含 `quarter` 的包季规则；现有用户 `test`/`xunmeng`/预览 fixture 均无 `billing_rule_id`；预览 1440px 验证规则表与下拉 `周期套餐:自然周/自然月/自然季度/自然年`；单元测试覆盖 Q4/Q1 季度边界和 quarter 规则套用，`go test ./...`、`go vet`、`gofmt`、`node --check` 通过。

## 2026-12-22 03:09 账号服务权限与单账号同时拨号上限（schema 8）

部署二进制 SHA256：`1571d31f2319bc1868062801d96957e3cf4e9e23ceaf3d45171914adc697eaa8`（本机、VPS、本地预览均已更新；本机/VPS 仅重启 `router-vpn.service`，协议服务保持 active）。

- 每用户新增 `allowed_services`（`openvpn`/`l2tp`/`wireguard`，至少一项）与 `max_sessions`（OpenVPN + L2TP 同时在线会话上限，0 = 不限制，新账号默认 1，范围 0-100）。
- 新建用户必须选择开通服务，未勾选的服务不写入 `/etc/ppp/chap-secrets` 与 `/etc/wireguard/wg0.conf`，OpenVPN 认证脚本拒绝未开通账号，配置下载返回 403；取消某协议开通会立即断开该协议现有会话（WireGuard 通过 `wg syncconf` 移除 peer）。旧账号缺少这两项时保持全部服务与原有重复会话清理行为。
- 超过 `max_sessions` 时每 2 秒会话监控保留最新会话、断开较早的 OpenVPN/L2TP 会话并写事件。
- 验证：
  - 本机/VPS/预览 API：创建 `svcsmoke`/`svcsafe` 仅开通 OpenVPN 或 L2TP 后，未开通协议下载返回 403、认证脚本返回拒绝；PATCH 切换服务与上限后立即生效；空服务列表、未知服务、非法上限均返回 400；删除临时用户后 `/etc/ppp/chap-secrets`、`/etc/wireguard/wg0.conf` 均无残留。
  - 预览 UI：添加用户默认未勾选任何服务并校验至少一项；创建后列表显示服务徽标与“最多 2 路拨号”；详情中切换为仅 WireGuard 后下载区只显示 WireGuard 配置、OpenVPN 显示“未开通”；390px 移动端无横向溢出。
  - 新增 `account_policy_test.go` 覆盖服务校验、L2TP/WireGuard 配置过滤、OpenVPN `auth-file`、服务策略校验与 `pickSessionsOverLimit`；`gofmt`、`go vet ./...`、`go test -count=1 ./...`、`node --check` 通过。
- 既有本机 `test`、VPS `xunmeng`、预览 `alice`/`bob` 的两项新字段为空/0，行为保持不变；三处 state 已迁移到 schema 8。

## 2026-12-22 02:58 修正流量展示命名与本期/本次累计口径

部署二进制 SHA256：`b5d2ae0127ec543458b227594be589b4668de9d42b1e1d337bcb8d7ba277332f`（本机、VPS、本地预览均已更新；本机/VPS 仅重启 `router-vpn.service`，协议服务保持 active）。

- 在线连接表拆分为独立“实时速率”和“累计流量”两列，“累计流量”下明确区分“本次连接累计”和“本期累计”，并注明单位/口径。
- 修复本期累计小于本次连接的问题：`settleUsage` 首次见到在线会话时计入其当前累计计数；旧账本若本期累计低于在线会话计数，下一轮自动补齐差额。本机/VPS/预览的 `/api/sessions` 现均满足 `period_rx_bytes`/`period_tx_bytes` 不小于对应会话的 `bytes_rx`/`bytes_tx`（VPS `xunmeng` 本次累计与本期累计已对齐为 48,312 B；预览 `alice` 本次累计与本期累计已对齐为 123,456 / 654,321 B）。
- 新增 `TestSettleUsageCountsInitialSessionAndHealsShortLedger`；`gofmt`、`go vet ./...`、`go test -count=1 ./...`、`node --check` 通过；预览 1440px 验证表头“实时速率 | 累计流量”和两行累计口径。

## 2026-12-22 20:25 重新部署 GitHub 最新 main（7cfac26）

部署二进制 SHA256：`3a8e95ad5e10474b8f113bf1892fb017796cc393ca714953297bae16e2bef792`（由当前 `main` HEAD `7cfac26` 重新构建并上传 VPS `/opt/router-vpn/router-vpn`；仅重启 `router-vpn.service`，其余五个协议/NAT 单元保持 active）。

- 部署前本地 `go test ./...` 通过；VPS 面板启动后 state 为 schema 8，`/api/problems` 返回 `items: []`。
- 验证：VPS `router-vpn.service` active，二进制 SHA 与本地构建一致；面板公网 HTTP 200；API 登录 200，`/api/status` 显示 `public_host=66.245.217.150`、OpenVPN/L2TP/WireGuard 均 running；用户 `xunmeng` 保持原有全协议行为、`tplinkvps` 为仅 L2TP 且 `max_sessions=1`；4 条计费规则均在；`/api/sessions` 当前为空。
- 旧二进制保留为 `/opt/router-vpn/router-vpn.prev.<时间戳>`，未改动 `/var/lib/router-vpn` 下的用户与计费数据。

## 2026-12-22 20:38 生产 VPS 23.106.136.88 升级到最新 main（7cfac26）

生产 VPS `23.106.136.88` 从旧二进制 SHA `29701950...` 升级到 `3a8e95ad5e10474b8f113bf1892fb017796cc393ca714953297bae16e2bef792`（由当前 `main` 构建；仅重启 `router-vpn.service`，其余五个 VPN/NAT 单元保持 active）。

- 升级前备份：旧二进制 `/opt/router-vpn/router-vpn.prev.<时间戳>`、旧状态 `/var/lib/router-vpn/state.json.prev.<时间戳>`。
- 启动后 state 从 schema 3 自动迁移到 schema 8；原生产用户 `xunmeng` 保留，补入 4 条预置计费规则。
- 验证：面板 `http://23.106.136.88:8080/` HTTP 200；API 登录 200；`/api/problems` 为 `items: []`；OpenVPN/L2TP/WireGuard 均 running；`/api/sessions` 当前为空。

## 2026-12-22 23:12 两个 VPS 升级到最新 main（0066e15）

测试 VPS `66.245.217.150` 与生产 VPS `23.106.136.88` 均由 `3a8e95ad5e10474b8f113bf1892fb017796cc393ca714953297bae16e2bef792` 升级到 `4a45f91c140d0bfbb56e00acaa67eb080b5b77891575ec5859d724f1006c052f`（本地 `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` 构建，提交 `0066e15`）。上传前校验压缩包 SHA-256 `b7bcdcc7e1116140c770bef69ee8af0ac497900246e06684fc3f8719b8184ee2`；升级前两台 `/api/sessions` 均为空，未中断任何在线用户。

- 备份：测试 VPS `router-vpn.prev.20261222151147` / `state.json.prev.20261222151147`；生产 VPS `router-vpn.prev.20261222151152` / `state.json.prev.20261222151152`。
- 面板启动自动重写受管配置并重启 `router-vpn-nat.service`；为加载新配置，同时重启了 `router-vpn-openvpn.service`、`strongswan-starter.service`、`xl2tpd.service`（OpenVPN 移除 `keepalive 10 60`；IPsec `forceencaps=no`；NAT 增加 `ip rule ... lookup main pref 8000-8002`）。WireGuard 未重启。
- 验证（两台一致）：二进制 SHA 与本地构建一致；六个 systemd 单元全部 active；监听 8080/tcp、1194/udp、1701/udp、500/4500/udp、51820/udp；`ip rule` 8000–8002 存在；`router-vpn.service` 面板本地与公网（绑定 `172.16.0.2`）HTTP 200；API 登录 200、state schema 8、`/api/problems` 为 `items: []`、OpenVPN/L2TP/WireGuard running、4 条计费规则保留、`/api/sessions` 为空。
- 用户保留：测试 VPS `xunmeng`、`tplinkvps`；生产 VPS `xunmeng`、`ikuai_prod`、`ikuai_prod_ovpn`。
- 日志启动仅有原有的 `verify-client-cert none` 与 `--keepalive option is missing` 警告，无配置/启动错误。

## 2026-12-22 16:13 两个 VPS 升级到 429229f（修复 L2TP DPD 6 分钟掉线）

测试 VPS `66.245.217.150` 与生产 VPS `23.106.136.88` 升级到提交 `429229f`（`2baf1bc884e11edef2ae6acd32c3cff07cfa84e8f91a21ed349728c6198a68ad`，压缩包 SHA-256 `0266f139635bfcf449981e3c304e7f6d5e33f68a84556bb2ea08d4e9e7beeae1`）。本机内网已先用 `l2tp_rvtest` 验证 439 秒稳定、DPD 请求均收到 `DPD_ACK`、Ping 网关/公网 0% 丢包；提交中同时把 `dpddelay=300s` / `dpdtimeout=120s` 改为 `dpddelay=60s` / `dpdtimeout=180s` 并加回归测试。

- 备份：测试 VPS `router-vpn.prev.20261222161300` / `state.json.prev.20261222161300`；生产 VPS `router-vpn.prev.20261222161307` / `state.json.prev.20261222161307`。
- 重启：面板启动重写配置并重启 NAT；随后重启 `strongswan-starter.service`、`xl2tpd.service` 以加载新 IPsec 配置；`router-vpn-openvpn.service` 未重启（配置无变化）。
- 验证（两台一致）：二进制 SHA 与本地一致；`/etc/ipsec.conf` 为 `dpddelay=60s` / `dpdtimeout=180s`；面板 HTTP/API 登录 200；schema 8；OpenVPN/L2TP/WireGuard running；`/api/problems` 为空；4 条计费规则保留；用户保留。
- 生产 L2TP 实测：客户端 `222.142.101.108`（`xunmeng`，`10.77.0.2`）于 16:13:59 建立 ppp0；连续观察 457 秒（面板会话 491 秒、pppd 运行 7:57）pid 未变、无重拨、无 `DPD check timed out`（近 9 分钟计数 0）；对 `10.77.0.2` Ping 20/20、0% 丢包，RTT avg 75ms。`/api/sessions` 已显示该 L2TP 会话的公网 IP 与在线秒数。
