# RouterVPN 一键安装到 VPS

## 使用方式

在本地仓库目录执行（需要能用 root SSH 登录 VPS，密钥或密码交互均可）：

```sh
./scripts/install-vps.sh root@VPS_IP
```

不带动作参数时会进入交互菜单（如上例）：

```text
RouterVPN 安装管理（root@VPS_IP）
  1) 安装
  2) 更新
  3) 卸载

  0) 退出
```

- `1 安装`：随后询问**是否先更新系统**（`apt update` 刷新软件源 + `apt upgrade` 升级已安装软件包，默认 `N`）；全新安装再依次询问**面板端口、管理员用户名、管理员密码、安全入口**（直接回车使用默认值：自动端口 / `admin` / 随机密码 / 随机 8 位安全入口）；检测到已有 `state.json` 时提示并进入升级模式（保留数据、用户与配置），不再询问安装选项
- `2 更新`：要求已安装，否则提示先选 1；同样先询问是否更新系统
- `3 卸载`：再进入二级菜单 `1 卸载项目` / `2 卸载项目 + 数据` / `0 返回上一级`
- `0 退出`

非交互参数（跳过菜单）：`--panel-port <端口> --admin-user <用户名> --admin-password <密码> --entry <安全入口> --system-update`，`install-vps.sh`、`install-vps-online.sh` 与 `install-vps-remote.sh` 都支持；校验规则：用户名 `2-32` 位字母/数字/`_.-`，密码 `4-64` 位且不含空白/引号/反斜杠，安全入口 `6-32` 位小写字母/数字且不可为 `api`/`assets`。这些值与面板端口仅在全新安装（无 `state.json`）时生效；自定义密码后首次登录向导不再强制改密。

带参数执行时跳过菜单（脚本化用法）：

自定义公网地址和首次安装的面板端口：

```sh
./scripts/install-vps.sh root@VPS_IP --host vpn.example.com --panel-port 28473
```

指定现成二进制、不自动构建：

```sh
./scripts/install-vps.sh root@VPS_IP --binary ./dist/router-vpn
```

安装/升级前先更新系统（刷新软件源并升级已安装软件包）：

```sh
./scripts/install-vps.sh root@VPS_IP --system-update
```

`--system-update` 会以非交互方式在 VPS 上执行 `apt-get update` 和 `apt-get upgrade -y`（配置文件冲突保留本机现有版本；完成后若存在 `/var/run/reboot-required` 会提示需要重启才能完全生效）。它只用于安装/升级，不能与 `--uninstall` 同时使用；`install-vps-online.sh` 与 `install-vps-remote.sh` 同样支持该参数，交互菜单里选 1/2 时也会以 `[y/N]` 询问（默认 `N`）。

如果本机需要绑定源地址绕过代理 TUN，可追加 SSH 选项：

```sh
SSH_OPTS="-b 172.16.0.2 -o StrictHostKeyChecking=accept-new" \
  ./scripts/install-vps.sh root@VPS_IP
```

脚本默认使用 `dist/router-vpn`：不存在，或任一 Go 源文件 / `go.mod` / `web/` 资源比它新时会用项目内 `.toolchain/go/bin/go` 或系统 `go` 自动重新构建 Linux amd64 二进制；通过 `--binary` 显式指定的二进制不会被自动重建。

## 脚本做了什么

1. 本地构建 `dist/router-vpn`（如需要）
2. 通过 SSH 上传二进制和 `scripts/install-vps-remote.sh` 到 VPS 的 `/tmp/router-vpn-install/`
3. 在 VPS 上：
   - 带 `--system-update`（或交互中回答 `y`）时先执行系统更新：`apt-get update` 刷新软件源 + `apt-get upgrade -y` 升级已安装软件包（非交互）
   - 安装缺失依赖：openvpn、strongswan、xl2tpd、ppp、wireguard-tools、iptables、openssl、ca-certificates、curl、iproute2、iputils-ping
   - 安装二进制到 `/opt/router-vpn/router-vpn`（已有旧版会自动备份）
   - 无 `state.json`：执行 `router-vpn init`，**只初始化面板**（管理员用户名/密码、面板端口、安全入口、公网地址）与 systemd 单元、NAT 脚本；不生成 VPN 证书/密钥/PSK，也不启动 OpenVPN/L2TP/WireGuard 服务
   - 有 `state.json`：自动进入升级模式，保留用户/计费配置
   - 首次安装只启用并检查 `router-vpn-nat`、`router-vpn`；VPN 协议服务在首次登录向导第 2 步按所选项启用（此时才生成 OpenVPN 证书、WireGuard 密钥、L2TP PSK 并写配置）
   - 升级模式按 state 中的 `enabled_services` 启用并检查对应服务（旧版 state 无该映射时视为全部启用），不会启动未启用的协议。`state.json` 是加密存储，脚本通过只读的 `router-vpn info` 子命令读取面板端口、安全入口与协议启用状态
   - 等待面板端口可连接并输出服务状态
4. 清理 VPS 上的 `/tmp/router-vpn-install/`

首次安装时，初始化输出（面板地址/入口/管理员账号/初始密码）同时保存在 VPS 的 `/root/router-vpn-init.txt`（权限 `0600`）；VPN 密钥/证书/PSK 不在安装阶段生成，之后可在「服务」页查看。安装脚本结束时会打印**安全访问地址**（`http://<HOST>:<PORT>/<安全入口>`）、管理员账号、初始密码，并用 `curl` 自检安全入口（带入口 302 / 不带入口 404）；不带入口直接访问根地址返回 404 属正常。首次登录面板会进入 4 步设置向导（改密码与安全入口 → 启用服务 → 计费规则 → 测试用户），完成后进入概览。

## 首次安装后的收尾

- 云厂商安全组放行：
  - TCP：面板端口（默认 `8080`）
  - UDP：IPsec 固定 `500`、`4500`；OpenVPN / L2TP / WireGuard 为安装时随机分配的非常用端口（20000–59999），以安装输出与向导第 2 步显示为准
- 用带安全入口的地址登录面板（首次登录按向导改密码），再按需修改公网地址、DNS、端口，创建用户
- 数据备份：每次保存 state 前保留上一版 `/var/lib/router-vpn/state.json.bak`，并按天在 `/var/lib/router-vpn/backup/state-YYYYMMDD.json` 存快照（保留 7 天）；也可在面板「设置 → 访问信息与凭据 → 数据备份与恢复」导出/导入完整 `.zip` 备份（含 `state.key`，请妥善保管；导入会先自动存快照、替换受管数据并重启面板，需用备份中的管理员账号登录），或停面板后用 `router-vpn snapshot` / `router-vpn restore <快照目录>` 离线操作
- 长期公网使用建议配置域名和 HTTPS 反向代理，模板见 [`reverse-proxy.md`](reverse-proxy.md)
- 如本机 UFW 开启，NAT 服务会自动尝试放行面板和 VPN 端口

## 远程脚本单独使用

也可以在 VPS 上直接运行上传后的 `install-vps-remote.sh`：

```sh
bash install-vps-remote.sh --binary /tmp/router-vpn [--host VPS_IP] [--panel-port 28473] \
  [--admin-user boss] [--admin-password 'MyPass123'] [--entry myentry8] [--system-update]
```

不传 `--host` 时自动识别本机公网 IPv4；首次安装不传 `--panel-port` 时，8080 可用则用 8080，否则随机选择 5 位非常用端口。

重复运行是幂等的：已有 state 时只替换二进制并重启面板服务，不重启正在运行的 OpenVPN/L2TP/WireGuard 守护进程。

## 卸载

在 VPS 上以 root 执行（与在线安装同一脚本，加 `--uninstall`）：

```sh
# 仅卸载项目：移除服务、程序、VPN 配置、NAT/UFW 规则；保留 /var/lib/router-vpn 数据
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh | sudo bash -s -- --uninstall

# 卸载项目并删除数据（state/usage/events/history 全部清除）
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh | sudo bash -s -- --uninstall --purge
```

本地脚本（`scripts/install-vps.sh`）同样支持：

```sh
./scripts/install-vps.sh root@VPS_IP --uninstall
./scripts/install-vps.sh root@VPS_IP --uninstall --purge
```

卸载会：停止并禁用 `router-vpn` / `router-vpn-openvpn` / `router-vpn-nat` / `wg-quick@wg0` / `strongswan-starter` / `xl2tpd`；删除其 systemd 单元、`/opt/router-vpn`、`/etc/wireguard/wg0.conf`、`/etc/ppp/`、`/etc/xl2tpd/`、`/etc/ipsec.*` 中的 RouterVPN 配置、`/run/router-vpn-*`、`/root/router-vpn-init.txt`（及临时安装文件）；清理 `10.8.0.0/24` / `10.66.0.0/24` / `10.77.0.0/24` 的 NAT 与 FORWARD 规则、策略路由（pref 8000–8002）以及 UFW 放行规则（面板与各协议端口）。系统依赖包（openvpn、strongswan、xl2tpd、wireguard-tools、ppp）不卸载。

- `--uninstall`：保留 `/var/lib/router-vpn`（`state.json`、`usage.json`、`events.json`、`history.json`、备份等）与 `/etc/router-vpn/openvpn` 下的服务器 CA/证书/tls 密钥；之后再运行安装命令会自动进入升级模式（服务单元缺失时由 `router-vpn repair` 按现有数据重建配置），沿用原有用户/计费/配置，旧客户端 `.ovpn` 继续有效。
- `--uninstall --purge`：同时删除 `/var/lib/router-vpn` 与 `/etc/router-vpn`（数据与证书不可恢复）。

## 基于 GitHub 的在线安装 / 更新

仓库已公开，无需本地仓库，也无需 Token，在 VPS 上直接执行：

```sh
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh | sudo bash
```

无参数运行时会显示交互菜单（`curl | sudo bash` 通过 `/dev/tty` 读取输入，同样可交互）：`1 安装` / `2 更新` / `3 卸载`（二级菜单：`1 卸载项目` 保留数据与证书、`2 卸载项目 + 数据`、`0 返回上一级`）/ `0 退出`。选 `1` 或 `2` 后会先询问是否更新系统（`[y/N]`，默认 `N`）；全新安装选 `1` 后再依次询问面板端口、管理员用户名、管理员密码、安全入口，直接回车使用默认值（自动端口 / `admin` / 随机密码 / 随机 8 位入口）；自定义密码后首次登录无需强制改密。带参数（如 `--uninstall`、`--host ...`、`--panel-port ...`、`--admin-user ...`、`--admin-password ...`、`--entry ...`、`--system-update`）或非交互环境（无终端）时跳过菜单与询问，直接执行对应动作。

脚本会自动识别 VPS 公网 IP 与可用面板端口，无需传 `--host`、`--panel-port`；如需覆盖可追加 `--host vpn.example.com --panel-port 28473`。

脚本流程：
1. 通过 GitHub API 拉取 `main` 分支的 `scripts/install-vps-remote.sh`
2. 读取 GitHub 最新 Release，找到资产 `router-vpn-linux-amd64` 并下载
3. 校验 ELF 头后执行远程安装脚本：首次安装执行 `init`；已有 `state.json` 时进入升级模式；带 `--system-update` 时先更新系统软件源与软件包
4. 临时文件在结束后自动清理

可选设置 `GITHUB_TOKEN` 仅用于提高 GitHub API 速率限制（未认证 API 为每小时 60 次），不是必需。

### 发布流程（GitHub Actions 自动）

不需要手动创建 Release。推送代码到 `main` 后，`.github/workflows/release.yml` 会自动：

1. 根据上一个 tag 以来的提交计算新版本（破坏性 → major，新增功能 → minor，修复/其他 → patch）
2. 更新 `internal/app/version.go` 并运行测试
3. 构建 Linux amd64 二进制
4. 创建 `vX.Y.Z` GitHub Release，上传 `router-vpn-linux-amd64` 和 `router-vpn-linux-amd64.sha256`
5. Release Notes 只写本次实际存在的分类：`破坏性变更`、`新增功能`、`修复 Bug`、`其他更新`

在线安装脚本会读取最新 Release 的 `router-vpn-linux-amd64` 资产，因此推送合并后等待 Actions 完成即可。

如果后续将仓库重新改为私有，可在命令中设置 `GITHUB_TOKEN`，脚本会自动携带 `Authorization: Bearer` 请求头。

