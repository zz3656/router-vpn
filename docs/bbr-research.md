# BBR 加速对本项目的适用性调研

日期：2026-12-25 · 结论先写在前面

## 结论

- **对 RouterVPN 的主业务（L2TP/IPsec、OpenVPN、WireGuard 的隧道转发）基本没有帮助**，不建议做成默认启用的「加速」开关或宣传点。
- **唯一有意义的场景**：OpenVPN 使用 `proto tcp`（服务高级配置里可选 TCP）。此时 VPS 的 `openvpn` 进程是 TCP 端点，BBR 作用于这条「外层 TCP」，在高丢包链路上可提升一些吞吐，并部分缓解 TCP-over-TCP 的减速；但 OpenVPN 官方与本项目都推荐 **UDP**，TCP-in-TCP 问题依旧存在，只是有所改善。
- 对 **VPS 自身发起的 TCP**（面板 8080、SSH、安装/更新时从 GitHub 下载）BBR 有常规收益，但这部分流量极小，对用户体感可忽略。

## 为什么

1. BBR 是 **TCP 拥塞控制算法**，只在「本机作为端点的 TCP 连接」的发送侧起作用（还需要 `fq` 调度做 pacing），与 UDP 无关（LWN 原话：用 UDP 应用测 TCP 拥塞控制毫无意义）。
2. RouterVPN 数据面是 **三层隧道 + 路由转发**：VPN 隧道把客户端原始 IP 包送到 VPS，VPS 解开后经 `FORWARD` + `MASQUERADE`（只改地址/端口）发到目标主机。客户端到目标主机的 TCP 是端到端连接，VPS 只是沿途路由器——Linux 转发路径不进入本机 TCP 栈，`tcp_congestion_control` 对它没有影响。LWN 与 VyOS 的讨论都指出：路由器/纯转发的设备不需要 BBR，只对 SSH 这类本机连接有意义。
3. 本项目三种服务的外层协议：
   - **WireGuard**：UDP（无拥塞控制，BBR 不适用）
   - **L2TP/IPsec**：UDP（1701 / 500 / 4500）
   - **OpenVPN**：默认 UDP 1194；只有改成 `proto tcp` 时才存在本机 TCP 端点
4. 与项目自带限速（`bandwidth.go` 生成 HTB + ingress，在 `tun0`/`wg0`/`pppN` 上 `tc qdisc add ... root htb`）的关系：`net.core.default_qdisc=fq` 只影响新建接口的默认队列，项目会主动替换 tunnel 接口的 root qdisc，**不冲突，也没有额外收益**。项目 `nat.sh` 只写 `net.ipv4.ip_forward=1`，没有相关 sysctl。

## 实测（测试 VPS，2026-12-25）

- 测试 VPS 为 Vultr（Ubuntu，内核 7.0.0-48），镜像 `/usr/lib/sysctl.d/90-vultr.conf` **已经默认** `net.core.default_qdisc=fq` + `net.ipv4.tcp_congestion_control=bbr`（即这台机器本来就开着 BBR，`/proc/sys/net/ipv4/tcp_available_congestion_control` 为 `reno cubic bbr`）。
- 用 `ip netns` 搭「客户端 → 路由器(可切 CC) → 服务器」三段链路，服务器出口用 `netem delay 20ms loss 0.5% rate 100mbit` 模拟高延迟丢包；客户端与服务器 CC 固定 `cubic`，只切中间路由器的 CC，各下载 4 MB 测两次：

  | 路由器 CC | 第 1 次 | 第 2 次 |
  |---|---|---|
  | bbr | 0.59s（54.3 Mbit/s） | 0.53s（60.2 Mbit/s） |
  | cubic | 0.49s（64.7 Mbit/s） | 0.97s（33.0 Mbit/s） |
  | reno | 2.87s（11.2 Mbit/s） | 0.57s（55.7 Mbit/s） |

  差异完全被测量噪声掩盖，没有随路由器 CC 变化的趋势，符合「转发路径不经过路由器 TCP 栈」的理论。实验中路由器命名空间里转发期间没有任何 TCP socket。
- 因此没有必要为此写代码/加设置项。

## 如果仍想「跟风」开启

把下面两行写进 `/etc/sysctl.d/` 或 `nat.sh` 无害（Vultr/大多数镜像已经默认）：

```sh
net.core.default_qdisc = fq
net.ipv4.tcp_congestion_control = bbr
```

但文档里应如实说明：**它只影响 VPS 自身的 TCP（面板/SSH/下载），不影响 VPN 隧道吞吐**。

## 真正可能改善体验的方向

- 避免 TCP-over-TCP：OpenVPN 用 UDP；必须在 TCP 443 场景用 TCP 模式时，开 BBR 才有一点作用。
- **UDP 缓冲**（WireGuard 官方建议）：调大 `net.core.rmem_max` / `net.core.wmem_max`（以及 `net.ipv4.udp_mem`），适配高带宽×高 RTT 的隧道，比 BBR 更对症。
- 出口整形防 bufferbloat：项目限速已用 HTB，类内默认队列可考虑 `fq_codel` 以降低隧道抖动。
- 加密性能：确认 CPU AES-NI（`grep -o aes /proc/cpuinfo | head -1`），选用 AES-GCM/ChaCha20。
- MTU：OpenVPN `mssfix`、L2TP MSS clamp，避免隧道内分片。
- 端到端 TCP 的拥塞控制在**客户端**（或客户端路由器自身的 TCP 栈）：客户侧系统/路由器开 BBR 才可能有效，VPS 侧开 BBR 与它无关。

## 参考

- LWN: BBR congestion control（路由器不需要 BBR，只对本机 SSH 等有意义）<https://lwn.net/Articles/701165/>
- VyOS 论坛: BBR and FQ As new Defaults（BBR 只对有端点的设备有效，不对转发设备）<https://forum.vyos.io/t/bbr-and-fq-as-new-defaults/12344>
- OpenVPN ticket #2: Improve TCP-over-TCP performance <https://community.openvpn.net/openvpn/ticket/2>
- BBR 论文（BBR 仅在发送端运行）<https://queue.acm.org/doi/10.1145/3012426.3022184>
- WireGuard performance（UDP 缓冲调优）<https://www.wireguard.com/performance/>
