# RouterVPN

[![Latest Release](https://img.shields.io/github/v/release/zz3656/router-vpn)](https://github.com/zz3656/router-vpn/releases/latest)

RouterVPN 是一个面向爱快、RouterOS、OpenWrt 及常见电脑/手机客户端的轻量 VPN 服务端与管理面板。服务端使用纯 Go 标准库实现，单一二进制内嵌管理面板，提供 OpenVPN、L2TP/IPsec、WireGuard 三种接入方式，以及用户管理、在线会话与主动探测、流量计费、带宽限制、三协议高级配置、安全入口、首次设置向导、一键安装/卸载脚本、版本更新和系统状态管理。

## 功能概览

### VPN 接入

- **OpenVPN**：UDP/TCP 自定义端口，账号密码 + 客户端证书双要素认证；每个用户独立 CA 与客户端证书（CA、证书、私钥和 TLS 静态密钥都内嵌在 `.ovpn` 里），默认 `tls-auth` + `auth SHA256`，可在高级配置改为 `tls-crypt` 或关闭 TLS 静态密钥，支持 LZO 压缩开关，兼容爱快 OpenVPN 客户端；客户端地址在连接时从地址池动态分配。
- **L2TP/IPsec**：IKEv1 PSK + CHAP/MSCHAPv2，UDP 自定义端口（全新安装随机分配非常用端口；IPsec 固定使用 UDP 500/4500），支持每个用户独立 L2TP PSK，兼容爱快、RouterOS；**不为用户保存固定 IP**，拨号时由 `xl2tpd` 从地址池按从低到高动态分配。
- **WireGuard**：UDP 自定义端口，每个用户独立密钥与预共享密钥；由于 WireGuard 没有 DHCP，客户端地址在创建用户时从地址池按从低到高分配固定 IP，支持下载/复制客户端配置，用户抽屉可显示配置二维码供手机客户端扫码导入；可在高级配置里轮换服务端密钥（轮换后所有客户端需重新下载配置）。

### 地址池管理

- 服务页可分别为 OpenVPN、L2TP、WireGuard 设置地址池起止 IP，默认：
  - OpenVPN：`10.8.0.2` - `10.8.0.253`
  - L2TP：`10.77.0.2` - `10.77.0.254`
  - WireGuard：`10.66.0.2` - `10.66.0.254`
- 地址池必须位于对应服务的 `/24` 网段内，并排除网络地址 `.0`、服务端地址 `.1` 和广播地址 `.255`，起始 IP 不能大于结束 IP。
- 修改 OpenVPN / L2TP 地址池会重写协议配置并重启对应服务，现有客户端需要重连；修改 WireGuard 地址池只影响后续新建用户，已有用户地址不变。

### 管理面板

- **实时概览**：资源卡（CPU / 内存 / Swap / 存储）、接口吞吐、TCP/UDP 连接图、主机与面板摘要、接口与地址池水位（物理接口状态表 + OpenVPN / L2TP / WireGuard 三协议地址池水位卡片）、服务/会话/事件；"主机与接口"区块默认展开。
- **用户管理**：创建、编辑、启用、停用、删除用户，设置开通协议、最大同时拨号数、流量配额与计费规则，下载或复制 OpenVPN / L2TP / WireGuard 客户端配置；点任意用户行的「复制」都打开同一个「复制接入信息」弹窗（单服务与多服务用户一致），按开通协议分组列出 OpenVPN / L2TP / WireGuard 接入信息，点按钮即复制并显示「✓」与统一 toast（「已复制：<对象>」），可连续复制多项；OpenVPN 组可逐字段单独复制，WireGuard 组除复制完整配置外还有「显示二维码」按钮，点击后打开 WireGuard 配置弹窗并自动加载二维码（可复制配置文本或按需显示/收起二维码；含私钥与预共享密钥，关闭弹窗即清空图像，请勿截图转发）；抽屉内「显示二维码」/「复制 WG 配置」仍进入同一配置弹窗；每个用户独立 OpenVPN CA 与客户端证书，新增或删除用户会重写 OpenVPN 配置并重启其服务（现有 OpenVPN 连接会短暂中断）；L2TP 栏位显示当前在线隧道 IP 或"动态分配"。
- **在线会话**：查看在线连接来源、接口、协议、时长、实时速率、本次连接累计和本期累计流量；服务端每 5 秒对在线隧道做一次主动 ICMP 探测，在会话中显示**探测丢包率**与 **RTT**，下线事件附带探测统计用于断链归因，连续丢包超过阈值会记录告警；支持手动断开（WireGuard 断开后 15 秒冷却自动恢复，OpenVPN/L2TP 客户端会自动重连）。L2TP 会话通过 ppp ip-up/ip-down 钩子把接口映射到用户名，减少多拨、动态 IP 场景下的识别偏差。
- **服务管理**：OpenVPN / L2TP / WireGuard 启停、重启、开机自启、端口修改、地址池修改与随机端口生成（避开常用端口与当前 VPN 端口）；服务卡片直接显示状态、按当前端口/高级配置实时拼装的协议摘要与地址池水位条（WireGuard 统计已分配地址，OpenVPN/L2TP 统计当前在线占用，高水位变色提示）；某协议首次启用时自动生成其服务器证书/密钥/PSK 并写入配置（未启用的协议不提前生成任何密钥材料）。
- **服务高级配置**（服务页「高级配置」弹窗，保存后重写配置并重启该服务，失败自动回滚；不支持的取值会被拒绝）：
  - OpenVPN：隧道协议 UDP/TCP、拓扑 subnet/net30、data-ciphers（AES-GCM / CBC 多选）、认证摘要、TLS 最低版本、TLS 模式（tls-auth / tls-crypt / 关闭）、客户端证书校验（require / none）、tun MTU、重协商间隔、keepalive ping/超时、最大客户端数、客户端互通、同账号单登录、推送 DNS/路由、LZO、附加服务端指令白名单；
  - L2TP：MTU/MRU、首选/备选 DNS（可覆盖全局）、本地/对方标识、CHAP/MSCHAPv2 开关、LCP echo 间隔与失败上限、IKE/ESP 提案、pppd 附加选项白名单；
  - WireGuard：接口与客户端 MTU、客户端心跳 PersistentKeepalive、客户端允许目标网段（全部 / 仅隧道 / 自定义 CIDR）、预共享密钥开关、重新生成服务端密钥、`[Interface]` 附加键值白名单。
- **安全入口**：开启后只有访问 `http://IP:端口/<安全入口>` 才能打开面板（写入访问 cookie，之后同浏览器可直接访问根地址），不带入口一律 404；入口可自定义/随机生成，可在首次向导和「设置 → 安全入口」里开关。
- **管理员两步验证（2FA）**：设置 →「管理员两步验证」可绑定兼容 TOTP 的身份验证器 App（RFC 6238，SHA1 / 6 位 / 30 秒，允许 ±1 个时间步）；开启与关闭都要再次校验当前管理员密码，开启后登录需「密码 + 动态验证码」，同一时间步的验证码不能重放；开启或关闭后其它已登录会话会失效。忘记验证器时可用 `router-vpn reset-2fa` 离线关闭（需先停面板）。
- **管理员用户名与密码**：设置 →「访问信息与凭据」可修改管理员登录用户名与密码；两者都要校验当前密码，成功后保留当前会话并踢出其它已登录会话。修改用户名不影响两步验证密钥（身份验证器里显示的账号名不会自动更新）。
- **管理员单次登录令牌**：设置 →「访问信息与凭据」→「单次登录令牌」输入当前密码后可生成 5 分钟内有效、仅可使用一次的免密登录令牌，用于在另一台设备登录页选择「使用单次登录令牌」登录，无需向该设备透露管理员密码；令牌只保存在面板内存中（不落盘、不进事件日志），使用一次、过期、重新生成、登出、改密、改名、切换 2FA 或导入备份后立即失效。
- **网络设置**：公网地址、DNS、面板端口和各服务端口；保存后自动重写配置、放行防火墙并重启相关服务。
- **日志与审计**：记录上下线、认证、服务操作、设置变更和系统事件，支持分类筛选与搜索。
- **显示与刷新**：顶栏提供自动刷新开关和间隔下拉（2 / 5 / 10 / 30 / 60 秒，默认开启 2 秒），保存设置到浏览器本地；自动刷新不会重置服务页展开状态、表单编辑态和滚动位置。
- **主题与适配**：深色（默认）/ 浅色 / 纯黑三套主题，暗色优先的电光控制台视觉，适配桌面端和移动端。
- **版本更新**：面板每天本地时间 00:00 自动检查 GitHub Releases，也可手动检查；有更新时左下角版本号后方显示「有新版本更新」，点击跳转设置页版本更新区；可忽略本次更新（侧栏提示消失，新版本发布后重新提示，仍可手动更新或恢复提示），也可一键下载最新 Release、校验 ELF 头与 SHA-256、备份旧二进制并替换，只重启 `router-vpn.service`，不重启 VPN 守护进程。
- **首次进入向导**：全新安装首次登录后强制走 4 步向导——第 1 步设置管理员密码（仅安装时随机生成初始密码时需修改，安装时自定义密码则跳过）+ 安全入口开关 → 第 2 步勾选要启用的服务（此时才生成该协议的 OpenVPN 证书、WireGuard 密钥、L2TP PSK 并启动服务；至少选一项），并显示安装时随机分配的服务端口 → 第 3 步添加计费规则（留空直接下一步）→ 第 4 步添加测试用户（留空直接点完成），完成后进入概览；已有安装升级后不弹向导。
- **概览状态**：状态块以协议 pills 展示「用户启用的协议 + 实际正在运行的服务」；未启用且未运行的协议不再出现「未运行」问题横幅，服务页显示「未启用」；未被启用但实际在运行的服务也计入并显示「运行中」。
- **数据自动备份**：每次保存 state 前保留上一版 `state.json.bak`，并按天存一份 `backup/state-YYYYMMDD.json`（保留 7 天）；state 与所有备份都在磁盘上加密存储（AES-256-GCM，密钥是数据目录里的 `state.key`，权限 `0600`），单独拿走一份 `state.json` 读不出任何口令与密钥。
- **数据备份导出与导入**：设置 →「访问信息与凭据」→「数据备份与恢复」可导出完整 `.zip` 备份（含受管数据文件与 `state.key`，请妥善保管）或导入备份。导入会要求再次输入当前管理员密码；服务端校验归档结构、清单校验和与加密 state 凭据后，先自动保存当前数据快照，再原子替换受管数据文件（备份中没有的受管文件会被删除），随后冻结写盘并重启面板；重启后需使用备份中的管理员账号与访问地址重新登录（若备份的安全入口或面板端口不同，请用备份的地址）。也可在停面板后使用 `router-vpn snapshot` / `router-vpn restore <快照目录>` 离线备份与恢复。

### 流量计费与限制

- 按用户统计上传 + 下载双向流量，流量账本按 2 秒周期采样并持久化。
- 套餐类型支持流量包（一次性、不按周期清零）、自然周、自然季度、自然月、自然年，以及旧版自定义天数周期。
- 支持流量配额、每 GiB 单价、预付费余额与手工充值；配额用尽或余额不足时自动停用，下一周期或充值后按规则恢复。
- 计费规则模板集中管理，计费页用 3 步向导创建（基本信息 → 周期、流量/限速/单价 → 确认摘要），添加用户和用户详情中均可套用；规则只定义周期、配额、带宽和单价，不包含余额。
- 可为用户设置上传/下载带宽上限（限速输入支持 Mbps / kbit/s 下拉切换，自动换算为内部 kbit/s），由面板生成 `tc` 规则并限制在线隧道；带宽限制依赖 root 权限和 iproute2，且按单条在线隧道 IP 下发，不跨协议聚合。
- 计费时区默认 `Asia/Shanghai`，可用环境变量 `ROUTER_VPN_BILLING_TZ` 覆盖；1 GiB 按 `1024³` 字节计费和展示。

### 当前限制

- 暂不支持 IKEv2、PPTP、SSTP。
- 不提供在线支付；余额由管理员在面板中手工充值。
- 不提供“首次登录绑定 MAC 地址”或“绑定公网 IP”功能：VPN 隧道是三层隧道，无法可靠获取客户端以太网 MAC；客户端使用 PPPoE 时公网 IP 也会变化。
- 流量会话最后不足 2 秒的部分可能未计入；`usage.json` 损坏或删除会丢失历史累计。
- 登录失败锁定（按 IP 10 次 / 5 分钟、按账号 20 次 / 15 分钟，以及安全入口试探限速）持久化在 `login-lock.json`，面板重启后仍生效；面板位于反向代理后时按代理 IP 计数。
- 爱快客户端可能周期性重拨 L2TP 产生多个 `ppp` 会话；服务端已提高 `xl2tpd` 重试上限，但该兼容性问题仍可能发生。
- 会话探测丢包率/RTT 是服务端到隧道 IP 的内网 ICMP 统计，跨境或本身丢包的链路上数值会偏高，仅用于断链归因与及时告警，不代表真实端到端加速质量。
- 新增/删除用户会重启 `router-vpn-openvpn.service` 以重写用户证书与认证配置，现有 OpenVPN 连接会短暂中断（L2TP / WireGuard 不受影响）。

## 一键安装 / 更新 / 卸载

在 Ubuntu / Debian VPS 上以 root 执行（首次安装或已安装都可用这一条命令）：

```sh
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh | sudo bash
```

运行后进入交互菜单：

```text
RouterVPN 安装管理
  1) 安装
  2) 更新
  3) 卸载

  0) 退出
```

- `1 安装`：先询问是否更新系统（`apt update` 刷新软件源 + `apt upgrade` 升级已安装软件包，`[y/N]`，默认 `N`）；全新安装时可依次自定义**面板端口、管理员用户名、管理员密码、安全入口**——直接回车即用默认值（自动端口 / `admin` / 随机密码 / 随机 8 位安全入口）；三个 VPN 服务端口自动随机分配非常用端口（20000–59999，避开面板与 500/4500）。检测到已有 `/var/lib/router-vpn/state.json` 时自动进入升级模式（保留数据、用户与配置）。
- `2 更新`：同样先询问是否更新系统；下载最新 GitHub Release 二进制并重启面板，保留全部配置、用户和计费数据（不改动运行中的 VPN 守护进程）。
- `3 卸载`：二级菜单 `1 卸载项目（保留数据与证书）` / `2 卸载项目 + 数据` / `0 返回上一级`。卸载会移除服务、程序、VPN 配置与 NAT/UFW 规则（不卸载系统依赖包）；保留数据后重装会自动沿用原有用户/计费/配置，旧客户端 `.ovpn` 继续有效。
- `0 退出`。

安装/更新结束后会打印安全访问地址（`http://IP:端口/<安全入口>`）、管理员账号与密码（同时保存到 `/root/router-vpn-init.txt`，权限 `0600`），并自检入口（带入口 302 / 不带入口 404）。首次登录进入 4 步设置向导：第 2 步选择要启用的服务后才会生成 OpenVPN 证书、WireGuard 密钥、L2TP PSK 并启动对应服务（安装阶段只初始化面板：管理员、密码、端口、安全入口；不生成也不打印这些 VPN 密钥）；随机生成的初始密码会要求先改密码，安装时自定义的密码无需再改。请在云厂商安全组放行面板 TCP 端口及所需 VPN UDP 端口（IPsec 固定 500/4500；OpenVPN/L2TP/WireGuard 为安装时随机分配的非常用端口，以安装输出与向导第 2 步显示为准）。

非交互/脚本化用法：在命令后追加参数即可跳过菜单，例如 `--panel-port 28473 --admin-user boss --admin-password 'MyPass123' --entry myentry8 --host vpn.example.com`；安装/升级前先更新系统加 `--system-update`（非交互执行 `apt-get update` + `apt-get upgrade -y`，不能与 `--uninstall` 同用），卸载用 `--uninstall [--purge]`。这些自定义项仅在全新安装（无 `state.json`）时生效。完整参数与流程见 [`docs/vps-install.md`](docs/vps-install.md)。

首次安装后的常用工作：

- 登录面板后在“设置”中确认公网地址、DNS、面板端口，并查看各客户端接入指南；
- 在“用户”页创建账号，至少开通一项协议，并下载对应客户端配置；
- 在“服务”页按需修改端口、地址池、LZO 或开机自启；保存相关配置时可能重启对应协议服务；
- 在“计费”页维护套餐规则，在“会话”“日志”页排查在线连接和断线原因；
- 公网长期使用建议绑定域名并通过 HTTPS 反向代理访问面板；Caddy / Nginx 模板、`ROUTER_VPN_TRUSTED_PROXIES` 与内置 TLS 配置见 [`docs/reverse-proxy.md`](docs/reverse-proxy.md)。

## 数据与运维

- 面板以 root 运行，运行文件位于 `/opt/router-vpn/`，持久化数据位于 `/var/lib/router-vpn/`：
  - `state.json`（schema 11）：管理员与用户账号、密钥、服务权限、地址池、高级配置、计费规则、安全入口与启用服务等，权限 `0600`，**内容以 AES-256-GCM 加密**（密钥为同目录 `state.key`，权限 `0600`，随数据一起备份/恢复）；管理员密码存 PBKDF2-HMAC-SHA256 哈希（`admin_password_hash`），不再保留明文（老版本 state 与明文备份在面板启动时自动迁移成加密存储）；管理员两步验证密钥与上次使用的时间步（`admin_totp_secret` / `admin_totp_last_step`，用于防重放）同样只在加密 state 中；`state.json.bak` 为上一版、`backup/state-YYYYMMDD.json` 按天快照（保留 7 天），两者同样是密文；忘记管理员口令时用 `router-vpn reset-password <新口令>` 离线重设，忘记验证器时用 `router-vpn reset-2fa` 离线关闭两步验证（均需先停面板）；
  - `login-lock.json`：登录限速与账号锁定状态（权限 `0600`），重启面板不清空；
  - `usage.json`：流量/计费账本，权限 `0600`，部署或重启时不要删除；
  - `events.json`：事件记录，权限 `0600`；
  - `update.json`：版本检查缓存；
  - `backup/`：数据快照目录（`state-YYYYMMDD.json` 每日密文快照与 `snapshot-<UTC 时间戳>/` 手动/导入/恢复前快照，含 `manifest.json` 校验清单）；导出备份 `.zip` 内含 `manifest.json` 与受管数据文件（含 `state.key`），请仅在安全位置保存。
- 受管系统服务：`router-vpn.service`（面板）、`router-vpn-openvpn.service`、`strongswan-starter.service`、`xl2tpd.service`、`wg-quick@wg0.service`、`router-vpn-nat.service`。
- 部署或升级面板只替换 `/opt/router-vpn/router-vpn` 并重启 `router-vpn.service`；不要随意重启 OpenVPN/L2TP/WireGuard 守护进程，重启会断开现有客户端。
- 带宽限速脚本位于 `/opt/router-vpn/bandwidth.sh`，依赖 iproute2 的 `tc`，只修改面板管理的 `tun0` / `wg0` / `pppN` HTB/ingress qdisc，不要手工叠加其它 root qdisc。
- 安装与升级细节见 [`docs/vps-install.md`](docs/vps-install.md)，HTTPS 反向代理与内置 TLS 见 [`docs/reverse-proxy.md`](docs/reverse-proxy.md)，版本与自动发布规则见 [`docs/VERSIONING.md`](docs/VERSIONING.md)，日志字段见 [`docs/logging.md`](docs/logging.md)。
- 监控指标：设置环境变量 `ROUTER_VPN_METRICS_TOKEN` 后开放 `GET /metrics`（Prometheus 文本格式，`Authorization: Bearer <令牌>` 鉴权；未设置令牌时端点关闭返回 404，不受安全入口门禁限制）。导出用户数、各协议在线会话数与实时吞吐（字节/秒）、账本可信状态、受监控网络接口的累计字节与实时吞吐，以及主机 CPU/内存/磁盘/负载等；采集频率由 Prometheus 抓取间隔决定。

## 开发

项目无第三方 Go 依赖，前端为原生 HTML/CSS/JS，通过 `go:embed` 打包进单一二进制。

```sh
export PATH="$PWD/.toolchain/go/bin:$PATH"   # 项目自带工具链；系统有 go 时可直接使用 go
go vet ./...
go test ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/router-vpn ./cmd/router-vpn
```

本地预览（首次运行从 `dev/state.example.json` 复制出被 gitignore 的 `dev/state.json`，全是假数据，非生产配置）：

```sh
./dev/run-preview.sh
```

前端脚本校验、纯函数单测与 UI 回归：

```sh
for f in web/assets/js/*.js; do node --check "$f"; done
node dev/ui-unit-tests.mjs        # 纯函数单测（限速换算/协议摘要/概览结论/入口校验，加载 web/assets/js/pure.js）
node dev/ui-regression.mjs        # 基线保存在本地 docs/ui-baseline/，不入库；首次运行会自动生成
```

## 项目结构

- 后端（纯 Go 标准库；`cmd/router-vpn/main.go` 为薄入口，主程序在 `internal/app`，叶子包在 `internal/{api,auth,bandwidth,config,domain,metrics,probe,problems,qrcode,service,session,store,sysops,system,throttle,update,usage}`：`internal/api` 负责 HTTP 契约/错误/中间件/代理/DTO，`internal/auth` 负责口令哈希（PBKDF2/旧 sha256 兼容）、TOTP 原语与登录用户名校验，`internal/bandwidth` 负责限速规则收集与 tc 脚本生成，`internal/config` 负责 NAT/OpenVPN/WireGuard/L2TP 配置渲染、受管路径与 systemd 单元文本，`internal/domain` 放状态模型与纯业务规则，`internal/metrics` 负责 Prometheus 文本渲染，`internal/probe` 负责在线会话主动探测历史与统计，`internal/problems` 负责面板问题规则与 NAT 缺失判定，`internal/qrcode` 负责纯标准库 QR Code 编码（字节模式、M 级纠错、版本 1–40）与 SVG 输出，`internal/service` 负责服务元数据、变更计划、状态解析与接入文案，`internal/session` 负责会话模型、OpenVPN/L2TP 解析与回收选择，`internal/store` 负责原子写/单写者锁/快照、归档校验与幂等恢复、state 加解密，`internal/sysops` 负责原子落盘、命令超时与 systemctl 原语，`internal/system` 负责主机采样、历史序列与持久化，`internal/throttle` 负责登录/账号/数据面认证限速，`internal/update` 负责版本比较与更新包校验，`internal/usage` 负责流量账本存储、迁移、不可信标记、裁剪归档与结算）：`internal/app` 内入口与装配 `cli.go`（子命令分发与 `Main`）、`app.go`（`App` 结构、状态路径与 `loadApp`）、`routes.go`（路由表、中间件链、`serve()`）、`handlers_services.go`/`handlers_status.go`（服务与状态 handler）、`pool_watermark.go`（三协议地址池水位计算）、`static_assets.go`（读取嵌入资源、预压缩/ETag）；状态与存储 `state_store.go` 加载保存与备份脱敏、`state_crypto.go` state 加密胶水、`snapshot.go` 内存快照、`backup.go` 数据备份导出/导入 HTTP handler 与写盘冻结、`info_cli.go` 只读 `info` 子命令（安装/卸载脚本读取加密 state 的面板端口、安全入口与协议启用状态）、`data_cli.go` snapshot/restore/ledger-reset 子命令；用户与服务 `users.go` 用户 CRUD/证书/配额/凭据与二维码导出、`service_ops.go` 服务启停/惰性生成协议密钥与系统单元、`service_advanced.go` 三协议高级配置 handler/事务与回滚、`provision.go`/`provision_l2tp.go`/`provision_openvpn.go`/`provision_wireguard.go` 配置生成与 init/repair、`systemd_units.go` 写入系统单元；认证 `auth.go`/`auth_login_token.go`/`auth_totp.go`/`totp.go`/`entry.go`/`setup.go`/`admin_password.go` 会话/CSRF/管理员单次登录令牌/两步验证（TOTP）/登录与入口限速接入/安全入口/首次向导；会话与计费 `sessions.go`/`session_watch.go`/`service_status.go` 会话采集/探测编排/服务健康、`billing.go`/`billing_rules.go` 计费编排（扣费/配额/余额/充值）与计费规则、`bandwidth.go` 限速脚本写入与执行；功能模块 `metrics.go`（Prometheus 指标采集输入）、`subscription.go`（订阅链接）、`problems.go`/`natcheck.go` 问题扫描接口与 NAT 探针胶水、`authinfo.go` 认证信息汇总、`update.go` 更新调度与二进制替换、`openvpn_mgmt.go` OpenVPN CA 缓存与状态解析、`settings.go` 网络设置、`history.go` 历史接口 handler、`system.go` 主机状态接口 handler、`l2tp_reaper.go` 会话回收、`util.go`/`version.go` 工具。
- 前端（原生 HTML/CSS/JS，无构建步骤）：`web/index.html` + `web/assets/js/{theme-init,pure,core,components,random,dashboard,views,views-overview,views-users,views-connections,views-logs,views-settings,views-billing,views-services,drawer,drawer-user,drawer-wizard,drawer-ikuai,setup,dialogs,actions,command,main}.js` + `web/assets/css/*`，通过 `web/embed.go`（`//go:embed index.html assets`）打进二进制；面板脚本是原生 ES modules（`theme-init.js` 为 `<head>` 经典脚本，`main.js` 为唯一模块入口，`views.js`/`drawer.js`/`main.js` 保留聚合导出，根目录 `package.json` 仅声明 `"type": "module"`）；纯函数集中在 `pure.js`，由 `dev/ui-unit-tests.mjs` 直接单测。
- 脚本与开发：`scripts/`（本地/在线/远程安装与卸载脚本 `install-vps*.sh`、版本说明生成 `ci-release.py`）、`dev/`（本地假数据预览、UI 回归与纯函数单测；本机部署、重置密码、免密助手等单机运维脚本只保留在本地，不入库）、`docs/`（公开文档仅 [`docs/vps-install.md`](docs/vps-install.md) 安装运维、[`docs/reverse-proxy.md`](docs/reverse-proxy.md) HTTPS 反代与内置 TLS、[`docs/VERSIONING.md`](docs/VERSIONING.md) 版本发布、[`docs/logging.md`](docs/logging.md) 日志字段；内部设计文档、调研与 UI 规范只保留在本地，不入库）。
- CI：`.github/workflows/ci.yml` 在非 `main` 分支与 PR 上运行 gofmt/vet/前端语法/纯函数单测/go test/构建；`.github/workflows/release.yml` 在 `main` 上运行测试，仅当提交包含 `feat:` / `fix:` / 破坏性变更时才交叉编译并创建 GitHub Release。

发布说明由 `scripts/ci-release.py` 根据提交标题和中文正文自动生成，每次推送到 `main` 会运行测试；仅 `docs:` / `chore:` / `test:` 的推送不发版（`internal/app/version.go` 不变，提交并入下一次 `feat:` / `fix:` 版本的 Release Notes）。

## 安全说明

- 面板使用登录会话、HttpOnly Cookie 和 CSRF 校验；面板自身默认监听 HTTP，公网使用请按 [`docs/reverse-proxy.md`](docs/reverse-proxy.md) 配置 HTTPS 反向代理或内置 TLS。
- L2TP/CHAP 与客户端配置需要保存明文密码和 PSK；状态文件与更新缓存权限为 `0600`，禁止将真实 `state.json` 提交到仓库。
- 管理员密码在首次 `init` 时默认随机生成（无固定默认值；可在交互安装或 `--admin-password` 自定义）；state 中只保存加盐 PBKDF2-HMAC-SHA256 哈希（`admin_password_hash`），不保存明文（schema 11 起）；首次向导写接口（`/api/setup/password|services|complete`）在向导完成后返回 409，改密与改管理员用户名只能走需要当前密码并踢出其它会话的正常流程。
- 管理员两步验证（TOTP）开启后登录必须同时提供密码与动态验证码，验证码一次有效（同一时间步不可重放）；开启/关闭都要求重新输入当前管理员密码，关闭或修改密码会结束其它已登录会话；TOTP 密钥只保存在加密 state 中，事件日志不会记录密钥或验证码。
- 管理员单次登录令牌（`POST /api/auth/login-token` 生成、`POST /api/auth/login-token/consume` 兑换）5 分钟有效且仅可使用一次，明文只在生成响应与设置页弹窗的只读输入框中出现；服务端内存只保存 SHA-256 摘要，重启、使用、重新生成、登出、改密、改名、切换 2FA 或导入备份后立即失效；兑换失败按 IP 独立限速（10 次/5 分钟），不影响普通登录限速。
- 安全入口开启后，入口路径通过 HttpOnly 长期 Cookie 记住，未携带入口的请求一律 404；入口可用 6–32 位小写字母数字自定义或随机生成。
- 前端脚本启用 CSP（`script-src 'self'`），无外链 CDN 与内联脚本。
- 面板更新仅从本仓库 GitHub Releases 下载二进制，并校验 ELF 文件头与 GitHub 提供的 SHA-256 摘要；替换后只重启面板服务。
- 导出/导入的 `.zip` 备份包含 `state.key`，拿到备份即可解密其中的管理员凭据与 VPN 私钥，请按最高敏感级别保管；导入接口需要登录会话、CSRF 与当前管理员密码，导入前自动保存当前数据快照，成功后冻结所有数据写盘并重启面板；备份不合法或 state 不可解密/缺少凭据时不会改动现有数据。
- 面板内登录失败锁定已持久化到 `login-lock.json`，重启不会清空；公网暴露面板前请配合 HTTPS、访问控制和安全组。
