# 服务页「高级配置」改造方案（v2 · 已按 iKuai OS V4.0 官方文档重新核对）

> 依据：iKuai OS V4.0 帮助文档 07_虚拟专网 → OpenVPN服务端 / OpenVPN客户端 / L2TP服务端 / L2TP客户端 / WireGuard
> （另参考旧版IPsec、IKE提议，以及上一版 V3 文档的 OpenVPN 附加配置说明）。
> 目标：每个协议（OpenVPN / L2TP / WireGuard）一张「高级配置」，把现有零散项（端口、地址池、开机自启、LZO）
> 搬进去，并按 V4 的服务端/客户端参数口径补全，保证爱快客户端改了参数时我们服务端可以对上。

---

## 〇、v2 相对 v1 的关键修正（来自 V4 文档）

1. **爱快 V4 已经有 WireGuard**（接口 + 隧道的两级模型）——上一版“爱快免费版不支持 WG”是 V3 的结论；WG 高级配置要按 V4 客户端参数对齐（MTU 1420、心跳 10s、允许网段列表）。
2. **OpenVPN 认证方式是三选**：`本地账号` / `静态密钥(tls+auth)` / `静态密钥(tls+crypt)`；账号认证下**客户端证书/私钥可选（CA 必填）**；
   选静态密钥时 CA、客户端证书、客户端私钥三样都变必填。→ 我们的 `tls-auth`/`tls-crypt` 选择与 `verify-client-cert`（require/可选）必须做。
3. **OpenVPN 服务端有「VPN网段 + 网段掩码」「隧道类型 TUN/TAP」「拓扑 SUBNET/NET30」**；MTU 页面硬限制 **1400–1500**。
4. **OpenVPN 加密算法下拉是老式 CBC 列表**（BF-CBC、BF-CFB、BF-OFB、DES-CFB、DES-CBC、RC2-CBC、RC2-CFB、RC2-OFB、DES-EDE-CBC、DES-EDE3-CBC）；
   iKuai 客户端要 GCM 得在「附加配置」写 `cipher AES-128-GCM`。**BF/RC2/DES 在现代 OpenVPN 2.6 + OpenSSL 3 已不可用，做不到兼容**，只能兼容 AES-*-CBC/GCM 一侧。
5. **L2TP 服务端新增/确认字段**：服务地址、**首选 DNS / 备选 DNS**、**本地标识 / 对方标识**、**禁止非加密的连接（没填 PSK 时置灰）**。
6. **L2TP 客户端**：MTU/MRU 1400、预共享密钥、本地标识、对方标识、间隔重拨（分钟，0=无限）、定时重拨、**线路检测 6 种模式**（默认 HTTP+网关，域名 `captive.apple.com`）。
7. **OpenVPN 客户端**：线路（自动/指定）、定时重拨（周期+周几）、线路检测 6 种模式（默认 HTTP+网关，`captive.apple.com`）、
   服务器路由推送开关、添加路由（CIDR 每行一条）、附加配置（如 `cipher AES-128-GCM`、`tcp-queue-limit`、`mtu-disc`）。
8. **WireGuard V4 接口表单**：本地地址、本地公钥/私钥（可「生成本地密钥」）、出站服务接口、**监听端口默认 50000**、**MTU 默认 1420**；
   **对端表单**：对端 IP/域名、对端端口、对端公钥（必填）、预共享密钥（可选）、**心跳间隔默认 10 秒（0=关）**、**允许目标网段（CIDR 列表）**、备注。

---

## 一、现状（我们写死的参数）

- 服务页现在能改：三个服务各自的**端口、地址池起止、开机自启**，OpenVPN 的 **LZO**（散在各服务卡“接入配置”折叠区）。
- 全局（“设置”页）：`PublicHost`、`DNS`、旧账号兼容 `L2TPPSK`。
- 写死在 `provision.go`：
  - **OpenVPN server**：`proto udp / dev tun / topology subnet / server 10.8.0.0/24 nopool + ifconfig-pool`、
    `ca ca-bundle.crt / cert server.crt / key server.key / tls-auth ta.key 0 / dh none / tls-server`、
    `tls-version-min 1.2 / reneg-sec 0 / keepalive 5 180 / verify-client-cert require`、
    `username-as-common-name / duplicate-cn / auth-user-pass-verify … via-file / script-security 3`、
    `data-ciphers AES-256-GCM:AES-128-GCM:AES-256-CBC:AES-128-CBC / auth SHA256`、`push "reneg-sec 0"`、
    `compress migrate`(LZO)、`push "dhcp-option DNS …"`、`verb 3`。
  - **OpenVPN client 模板**：`proto udp / cipher AES-256-GCM / auth SHA256 / tls-version-min 1.2 / key-direction 1 /
    tls-auth [inline] 1 / auth-user-pass / hand-window 120 / connect-retry 2 10 / remote-cert-tls server`，
    内嵌 `<ca>`（公用）+ `<cert>/<key>`（每用户）+ `<tls-auth>`。
  - **L2TP**：xl2tpd（`port`、`assign ip`、`ip range`、`require chap`、`refuse pap`、`length bit`）；
    strongSwan（`ikev1`、`authby=secret`、`type=transport`、`dpdaction=none`、`dpddelay 60s`、`dpdtimeout 180s`、
    `fragmentation=yes`、`forceencaps=no`、`ike=…modp3072/modp2048/3des-sha1-modp1024!`、`esp=…3des-sha1!`）；
    pppd（`require-mschap-v2`+`require-chap`、`refuse-pap/mschap/eap`、`noccp`、`mtu 1400`、`mru 1400`、`ms-dns`、
    `lcp-echo-interval 10`、`lcp-echo-failure 0`、`connect-delay 5000`）。
  - **WireGuard**：`Address = 10.66.0.1/24`、`ListenPort`、`SaveConfig=false`，每用户 peer `PublicKey/PresharedKey/AllowedIPs x/32`；
    客户端固定 `DNS = 223.5.5.5,…`、`AllowedIPs = 0.0.0.0/0`、`PersistentKeepalive = 25`、无 MTU。

---

## 二、V4 文档参数 → 我方服务端要能对上什么

### OpenVPN 服务端（V4 页面字段）
服务端状态 / 服务端口(1194) / VPN网段+网段掩码 / 认证方式(本地账号|tls+auth|tls+crypt) / 隧道协议(UDP|TCP) /
隧道类型(TUN|TAP) / 拓扑类型(SUBNET|NET30) / 加密算法(老 CBC 列表) / LZO压缩(默认开) / MTU(1400–1500，默认1400) /
CA证书 / 服务器证书 / 服务器私钥 / 推送路由 / 附加配置 / 按钮：保存、导出 Windows 客户端配置、显示日志、恢复默认值。
→ **我方缺的**：认证方式（tls-crypt 选项 & 是否要客户端证书）、TCP、net30、MTU、推送路由、附加配置、恢复默认、按所选读的参数生成客户端配置。

### OpenVPN 客户端（V4 可自定义，服务端必须容忍）
认证方式三选（账号认证下证书可不填）、隧道协议 UDP/TCP、隧道类型、加密算法（老 CBC；GCM 需附加配置）、LZO、MTU(1400)、
CA/客户端证书/私钥、附加配置（`cipher AES-128-GCM` 等）、服务器路由推送（开/关）、添加路由、定时重拨、线路检测 6 模式。
→ **我方要能**：`verify-client-cert` 可关/可开；`tls-auth`/`tls-crypt` 可选；UDP/TCP；LZO on/off；MTU 一致；data-ciphers 包含 AES-128-GCM/AES-256-CBC/AES-128-CBC（默认已含）；
`push route`（爱快客户端「服务器路由推送」要打开才生效，告知用户）。

### L2TP 服务端（V4 页面字段）
服务端状态 / 服务端口(1701) / 客户端地址池 / 服务地址 / 首选DNS / 备选DNS / MTU / MRU / 预共享密钥 /
本地标识 / 对方标识 / 禁止非加密的连接（需先填 PSK） / 保存。
→ **我方缺的**：服务地址单列、L2TP 独立 DNS 覆盖、本地/对方标识（`leftid/rightid`）、MTU/MRU 可调（现写死 1400）、
PPP 认证方式、IKE/ESP 提案预设。预共享密钥：我们是**每用户独立 PSK**（比 V4 全局更细），保持不变并把旧全局兜底标为兼容项。

### L2TP 客户端（V4 可自定义）
MTU/MRU(1400)、预共享密钥、本地标识、对方标识、线路、间隔时长重拨、定时重拨、线路检测 6 模式（`captive.apple.com`）。
→ 这些是**客户端行为**，服务端改不了；我们能做的是：MTU/MRU 可调匹配、接受两端标识（若开启）、保持抗丢包加固
（`lcp-echo-failure 0`、`dpdaction none`）以免客户端检测失败重拨时残留旧会话。

### WireGuard（V4 接口+对端）
接口：本地地址(CIDR)、本地公钥/私钥（生成）、出站服务接口、监听端口(默认 50000)、MTU(默认 1420)；
对端：对端IP/域名、对端端口、对端公钥、预共享密钥（可选）、心跳间隔（默认 10s，0=关）、允许目标网段（CIDR 列表）。
→ **我方缺的**：接口 MTU、**心跳默认 25 → 对齐 10**（可配）、客户端 AllowedIPs 列表（现写死 0.0.0.0/0，可给“全部/仅隧道网段/自定义”）、
每用户 PSK 开关（已有每用户 PSK）、服务端密钥重新生成按钮；出站 WAN 选路不做（产品范围外，标注）。

---

## 三、页面形态（建议）

- 服务卡顶部：状态行（启用/运行时长/启停·重启）。
- 每卡加「**高级配置**」按钮 → 居中弹窗（复用 `modal-dialog`，与用户修改弹窗一致）：
  标题 `<服务> 高级配置`、右上角 ✕、ESC 关闭（有修改先确认）；内容分组 ① 基础（现有项：端口、地址池、开机自启、LZO）
  ② 协议参数 ③ 兼容/降级（带红色警示）。底部：`恢复默认` + `保存并重启 <服务>`（保存提示会断开现有会话）。
- 客户端导出（`.ovpn`、WireGuard 配置、`/authinfo` 一键复制）必须读同一套参数。
- 保存后：写 state → 重写配置 → 重启对应服务 →（如 OpenVPN 切 TCP）重跑 `natScriptText` 放行 TCP 端口。

---

## 四、高级配置字段清单（定稿草案）

### OpenVPN（P1）
| 字段 | 默认（=现状） | 对标 V4 | 说明 |
|---|---|---|---|
| 启用 / 端口 / 地址池起止 / 开机自启 | 开 / 46209 / 10.8.0.2–253 / 开 | 服务端状态/端口/网段 | 现有项搬入；V4 用“网段+掩码”，我们保留起止 IP（等价，不动已测通池） |
| LZO 压缩 | 开 | LZO压缩 | 现有项搬入 |
| 隧道协议 | UDP | 隧道协议 | 可选 TCP（`proto tcp`；nat 脚本要加 TCP 放行） |
| 隧道类型 | TUN | 隧道类型 | 仅 TUN（TAP 不做，三层产品） |
| 拓扑 | subnet | 拓扑类型 | 可选 net30（改 `server/ifconfig-pool` 写法） |
| 数据加密算法 | AES-256-GCM:AES-128-GCM:AES-256-CBC:AES-128-CBC | 加密算法 | 可勾选（可加 CHACHA20-POLY1305）；`.ovpn cipher` 取首项。**BF/DES/RC2 现代不支持**，页面说明让爱快客户端在“附加配置”写 `cipher AES-128-GCM`（或 AES-128-CBC） |
| 认证摘要 | SHA256 | —— | 可选 SHA1（警示） |
| TLS 最低版本 | 1.2 | —— | 可选 1.3 |
| **TLS 认证方式** | tls-auth | 认证方式 | `tls-auth` / `tls-crypt` / 关闭（警示）；客户端模板对应 `<tls-auth>`/`<tls-crypt>` 内联块 |
| **校验客户端证书** | require | 账号认证下客户端证书可选 | `require` / `none`（仅账号密码；警示）；爱快客户端默认不填证书时必须选 none/optional 才连得上 |
| **同账号多连接** | 允许（`duplicate-cn`） | —— | 开关 |
| tun MTU | 1500(不写) | MTU 1400–1500 | 输入范围 1400–1500；`.ovpn` 同步 `tun-mtu` |
| keepalive ping / 超时 | 5 / 180 | —— | 可调（加固值） |
| reneg-sec | 0 | —— | 可调（警示：历史掉线根因） |
| max-clients | 0=不限 | 附加配置常见项 | 输入 |
| client-to-client | 关 | —— | 开关 |
| 推送 DNS | 用全局 DNS | —— | 留空=用“设置”页；可覆盖 |
| 推送路由 | 空 | 推送路由 | 列表 `网段 掩码` → `push "route a b"` |
| 附加配置 | 空 | 附加配置 | P4，多行 + 白名单/黑名单校验 |
| 恢复默认 | —— | 恢复默认值 | 表单重置为默认值（保存前不生效） |

### L2TP / IPsec（P2）
| 字段 | 默认 | 对标 V4 | 说明 |
|---|---|---|---|
| 启用 / 端口 / 地址池 / 开机自启 | 现状 | 服务端状态/端口/地址池 | 搬入 |
| 服务地址 | 10.77.0.1（池首段 .1） | 服务地址 | 展示/可校验（改地址池同步） |
| 首选 DNS / 备选 DNS | 空=用全局 | 首选/备选 DNS | 覆盖 → `ms-dns` |
| MTU / MRU | 1400 / 1400 | MTU / MRU | 可调 |
| 预共享密钥 | 每用户独立 PSK（+旧全局兜底） | 预共享密钥 | 保持现状（比 V4 全局更细） |
| 本地标识 / 对方标识 | 空（不校验） | 本地标识 / 对方标识 | 填了写 `leftid=` / `rightid=` |
| 禁止非加密连接 | 现状强制 IPsec（等价勾选） | 禁止非加密的连接 | 只标注，不给明文开关 |
| IKE / ESP 提议 | 现状长列表 | IKE提议/旧版IPsec | 预设：默认 / 严格 / 兼容旧设备；或可编辑文本 |
| PPP 认证方式 | MSCHAPv2 + CHAP | —— | 勾选，至少一项 |
| lcp-echo interval / failure | 10 / 0 | —— | 可调 |
| PPP 附加配置 | 空 | 附加配置 | P4 |

### WireGuard（P3）
| 字段 | 默认（=现状） | 对标 V4 | 说明 |
|---|---|---|---|
| 启用 / 端口 / 地址池 / 开机自启 | 现状 | 监听端口等 | 搬入（V4 默认 50000，我们保留自己的高端口） |
| 本地地址 | 10.66.0.1/24 | 本地地址 | 只读（改需重建全部地址） |
| **接口 MTU** | 1420 | MTU（默认 1420） | `wg0 MTU=` + 客户端配置 `MTU=` |
| **客户端心跳** | 25 → 建议改 10 | 心跳间隔（默认 10s，0=关） | `.conf PersistentKeepalive`；待你确认默认值 |
| **客户端允许目标网段** | 0.0.0.0/0 | 允许目标网段（CIDR 列表） | 全部 / 仅隧道网段 10.66.0.0/24 / 自定义多行 |
| 每用户 PSK | 开 | 预共享密钥（可选） | 开关；关=不生成不下发 PSK |
| 出站 WAN | 系统默认 | 出站服务接口 | 不实现（服务端多线选路不在范围） |
| 重新生成服务端密钥 | —— | 生成本地密钥 | 按钮（需确认；全部 WG 客户端要换配置） |
| 附加 [Interface] 配置 | 空 | 附加配置 | P4 |

---

## 五、数据模型 / 接口 / 校验

- `State` 加三个 `omitempty` 结构：`openvpn_advanced`、`l2tp_advanced`、`wireguard_advanced`；**零值 = 现状行为**，老 state 不迁移；
  `normalizeState` 补默认，schema 升级标记一次。
- 生成函数改读字段（缺省回退常量）：`openVPNServerConfigText`、`openVPNClientConfigText`、`xl2tpdConfText`、
  `l2tpIPSecConfigText`、`l2tpPPPOptionsText`、`wireGuardConfigText`、`wireGuardClientConfig`、`natScriptText`（TCP 放行）。
- 接口：`GET/PUT /api/services/<name>/advanced`（当前值+默认值；PUT 校验→写 state→写配置→重启服务→事件日志）。
- 校验：端口 1–65535 且避开面板/500/4500；MTU 范围（OpenVPN 1400–1500 / L2TP 1100–1500 / WG 1280–1500）；
  枚举白名单；CIDR 校验；附加配置白名单（P4）。
- 测试：默认零值下原单测输出必须逐字节不变；新字段补生成文本断言；部署后 VM（+爱快客户端）实测：
  默认参数通 + 至少改一次（改 cipher/MTU/verify-client-cert）重连通 + 保底 `恢复默认` 回来。

## 六、风险/边界

- 降级项（verify-client-cert none、关 tls-auth/tls-crypt、SHA1、reneg-sec≠0）红色警示，默认不降。
- 老式 BF/DES/RC2 加密算法在 OpenVPN 2.6 + OpenSSL 3 已不可用 → 明确不支持；只支持 AES-GCM/CBC、CHACHA20。
- 改参保存即重启对应服务（断会话）→ 二次确认。
- iKuai TAP / 客户端“定时重拨/线路检测”是客户端侧行为，我们只需容忍重连（已做加固）。
- 附加配置（P4）先白名单，避免注入。

## 七、P4 详细计划（「附加配置」+ 恢复默认 + 审计）

> 之前只有一行“P4 附加配置 + 审计”，这里展开：

1. **附加配置（每协议一个 textarea，P4 才做）**
   - OpenVPN：服务端多行指令，追加到 `server.conf` 末尾。**白名单**：`tcp-queue-limit`、`mtu-disc`、`mssfix`、`fragment`、`sndbuf`、`rcvbuf`、`txqueuelen`、`link-mtu`、`socket-flags`、`replay-window`、`push`（只允许 `route`/`dhcp-option` 前缀）；**黑名单拒绝**：`script-security`、`plugin`、`up`/`down`/`ipchange`/`route-up`、`auth-user-pass-verify`、`management`、`port`、`proto`、`dev`、`server`、`ca`/`cert`/`key`/`tls-*`、`keepalive`、`verify-client-cert`、`data-ciphers`、`auth`、`client-to-client`、`duplicate-cn`、`max-clients`（这些已有字段，禁止用附加配置绕过校验或提权）。
   - L2TP：pppd 选项白名单（如 `asyncmap`、`ipcp-accept-local`、`usepeerdns`、`noccp` 等），拒绝 `plugin`、`connect`/`disconnect`、`logfile`、`ip-up-script` 等。
   - WireGuard：`[Interface]` 额外键值白名单（如 `SaveConfig`、`FwMark`）；拒绝 `PreUp/PostUp/PreDown/PostDown`（能执行命令）。
   - 校验：仅 ASCII 可打印字符、一行一条、去注释 `#`、≤32 行、≤2KB；服务端 `normalize` 失败返回 400 并说明哪行不行。
   - 保存后重启对应服务；**重启失败自检**：`systemctl is-active` 不为 active 则回滚到保存前的配置并重启旧配置，同时返回 500 错误 + 事件日志（避免把服务弄挂）。
2. **恢复默认**（每个高级配置弹窗内按钮，P1 已先做了 OpenVPN 的「恢复默认」——只填默认值、不自动保存）
   - 后端提供 `defaults`（已有）。P4 仅补齐 L2TP/WG 默认。
3. **审计事件**（现在已写入了“- 高级配置已保存（changed 列表）”事件；P4 增强）
   - 事件 details 记录逐字段 diff（不含密钥/证书原文）；在「日志」页能看到。
   - 可选：记录“恢复默认”操作、附加配置行数。

## 八、分期与待确认

1. P1 OpenVPN → P2 L2TP → P3 WireGuard → P4 附加配置 + 审计（顺序可调）。
2. 待你定：
   - a) UI：**弹窗**（推荐）还是卡片内展开？
   - b) 降级项是否开放：`verify-client-cert none`、tls-auth/tls-crypt 关闭、SHA1、reneg-sec 可改？
   - c) WireGuard 客户端心跳默认改 **10**（对齐 V4）还是留 25？
   - d) L2TP 的「本地标识/对方标识」「首选/备选 DNS」两列做不做（我建议做）？
   - e) 「附加配置」（P4 白名单）做不做？


---

## 实施记录

- 2026-12-24：**P1 OpenVPN 已完成并部署测试 VPS**（未提交、未发版）。
  - 新增 `service_advanced.go`（`OpenVPNAdvanced` + 默认值/校验/`applyServiceAdvanced`/`handleServiceAdvanced`），`State.OpenVPNAdvanced`（json `openvpn_advanced`）。
  - API：`GET/PUT /api/services/openvpn/advanced`（body 含 port/pool/autostart/lzo + advanced）；L2TP/WG 的 `/advanced` 目前只支持 port/pool/autostart（协议参数 P2/P3）。
  - 服务页：去掉原「接入配置」折叠区与底部保存条，每个服务卡改为「高级配置」弹窗（`#drawer` 复用，mode `service-advanced`）；OpenVPN 弹窗含全部字段。
  - `provision.go`：OpenVPN 服务端/客户端配置、`natScriptText`（TCP 时放行 `port/tcp`）都按 `OpenVPNAdvanced` 生成（零值=原样）。
  - 实测：默认配置不变；`tls-crypt` 切换后客户端配置同步 `<tls-crypt>` 且 VPS 本机 openvpn loopback 握手成功；`proto tcp` → `proto tcp-server` + nat.sh `46209/tcp`；非法 MTU 400 拒绝；状态 `openvpn_advanced` 已落盘；恢复默认回默认配置。

- 2026-12-24：**P2 L2TP 已完成并部署测试 VPS**。
  - `L2TPAdvanced`（`mtu/mru/dns/local_id/remote_id/ike_suites/esp_suites/disable_chap/disable_mschapv2/lcp_echo_interval/lcp_echo_failure`）加到 `service_advanced.go`；`State.L2TPAdvanced` json `l2tp_advanced`；`serviceAdvancedRequest.Advanced` 改为 `json.RawMessage` 按服务解码。
  - `l2tpIPSecConfigText` 支持 `leftid/rightid` 与 ike/esp 提案；`l2tpPPPOptionsText` 支持 mtu/mru、L2TP 独立 DNS（覆盖全局）、CHAP/MSCHAPv2 勾选（require/refuse 组合）、lcp-echo interval/failure。
  - 前端 L2TP 弹窗字段：MTU/MRU、首选/备选 DNS、本地标识/对方标识、CHAP/MSCHAPv2、LCP echo interval/failure、IKE/ESP 提案；「恢复默认」也已支持。
  - 实测：改 mtu=1360 mru=1380 dns=9.9.9.9 local_id/remote_id lcp_echo_interval=15 → /etc/ppp/options.xl2tpd 与 /etc/ipsec.conf 正确、strongswan+xl2tpd active；浏览器改 mtu=1380 → 1380；恢复默认 → 1400/默认 DNS/无 leftid；非法 ike 提案 400。
  - **P3 WireGuard 与 P4 附加配置尚未开始。**

- 2026-12-24：**P3 WireGuard 已完成并部署测试 VPS**。
  - `WireGuardAdvanced`（`mtu/keepalive/allowed_ips_mode/allowed_ips/disable_psk`）零值=默认（MTU 1420、心跳 10 秒对齐 iKuai V4、AllowedIPs 0.0.0.0/0、PSK 开）；`State.WireGuardAdvanced` json `wireguard_advanced`。
  - `wireGuardConfigText` 写 `MTU = x` 并支持 `disable_psk`；`wireGuardClientConfig` 加 MTU、AllowedIPs 模式（all / tunnel 10.66.0.0/24 / custom 列表）、`PersistentKeepalive`（默认 10，0=关闭→存 -1 表示不写）；`authinfo` / 用户导出同步。
  - 新增 `POST /api/services/wireguard/rotate-key`（重新生成服务端密钥对 + 重启 wg0 + 事件 warn）与弹窗里「重新生成服务端密钥」按钮（二次确认）。
  - 实测：PUT mtu=1380/keepalive=25/mode=tunnel → wg0.conf `MTU = 1380`、客户端配置 `AllowedIPs = 10.66.0.0/24`、`PersistentKeepalive = 25`；恢复默认→ MTU 1420/心跳 10/all；轮换服务端密钥后拿到新公钥，VM 换新配置重连成功（ping 10.66.0.1 0% 丢包，探测 online RTT≈337ms）；浏览器弹窗字段/重置/保存均验证。
  - 出站 WAN/线路选择未做（不在本项目范围）。
  - **只剩 P4（附加配置白名单 + 审计增强）未开始。**

- 2026-12-24：**P4 附加配置 + 回滚自检 + 审计 diff 已完成并部署测试 VPS**。
  - 三个 `…Advanced` 都加 `extra_config`（`service_advanced.go` 的 `normalizeExtraConfig(kind, raw)`）：仅 ASCII 可打印、≤32 行、≤256 字符/行、≤2048 字符；白名单：
    - OpenVPN：`tcp-queue-limit`、`mtu-disc`、`mssfix`、`fragment`、`sndbuf`、`rcvbuf`、`txqueuelen`、`link-mtu`、`socket-flags`、`replay-window`（`plugin`/`script-security`/`push`/`port`/`up` 等一律 400）；
    - L2TP：`asyncmap`、`ipcp-accept-local`、`ipcp-accept-remote`、`usepeerdns`、`lcp-restart`、`lcp-max-terminate`、`lcp-max-configure`、`lcp-max-failure`；
    - WireGuard：`FwMark`、`SaveConfig`、`Table`（要 `Key = Value` 格式；`PreUp/PostUp/...` 拒绝）。
  - 写入：OpenVPN `server.conf`（DNS 推送后）、`pppd options`（`connect-delay 5000` 后）、`wg0.conf` `[Interface]`（`SaveConfig = false` 后）。
  - 事件审计：`diffLabels(before, after)` → changed 里变成 `advanced(field1,field2)`（不含敏感值）；事件消息/详情带字段名；`advanced` 改名后前端 toast 依然正常（只判断 `changed.length`）。
  - 回滚自检：`applyServiceAdvanced` 保存前记录各 unit 是否 active，重启后 `waitUnitsActive(…, 4s)`；失败则回滚 `oldState` + 重写旧配置 + 重启 NAT/service + 返回 400「保存后服务未能正常启动，已自动回滚到原配置」。（实际回滚路径未用真实坏配置触发验证）
  - 前端：三个弹窗都有「附加配置（高阶 · 白名单）」textarea（`adv-extra-config` / `adv-l2tp-extra` / `adv-wg-extra`），恢复默认会清空/回填。
  - 实测：OpenVPN 附加 `tcp-queue-limit 64`+`socket-flags TCP_NODELAY` → server.conf 28/29 行写入、active；`plugin /tmp/evil.so` → 400 拒绝并写 error 事件；事件日志见 `advanced(extra_config)`；浏览器保存/重置正常；WG `Table = bogus` 未触发回滚（wg-quick 未报错），已复原。
  - 至此 **P1–P4 全部完成**；代码尚未提交/发版。
