# RouterVPN

[![Latest Release](https://img.shields.io/github/v/release/zz3656/router-vpn)](https://github.com/zz3656/router-vpn/releases/latest)

RouterVPN 是一个面向爱快、RouterOS、OpenWrt 及常见电脑/手机客户端的轻量 VPN 服务端与管理面板。服务端使用纯 Go 标准库实现，单一二进制部署，提供 OpenVPN、L2TP/IPsec、WireGuard 三种接入方式，以及对应用户、会话、计费和流量管理能力。

## 功能概览

### VPN 协议

- **OpenVPN**：UDP，自定义端口，CA + 用户名/密码认证，不要求 tls-crypt，支持 LZO 压缩开关，兼容爱快 OpenVPN 客户端
- **L2TP/IPsec**：IKEv1 PSK + CHAP/MSCHAPv2，默认 UDP 1701（IKE 500/4500），每个用户独立 PSK，兼容爱快、RouterOS；爱快客户端建议保持 1701 端口
- **WireGuard**：UDP，自定义端口，每个用户独立密钥与隧道 IP，支持下载客户端配置

### 管理面板

- 实时概览：服务状态、在线会话、系统负载/内存/磁盘、实时速率与历史趋势
- 用户管理：创建/编辑/启用/停用/删除用户，按用户选择开通的协议、并发在线数、流量配额与计费规则，下载或复制各协议客户端配置
- 会话管理：查看在线连接来源、时长、流量，支持手动断开
- 服务管理：OpenVPN / L2TP / WireGuard 启停、重启与开机自启，端口可视化和随机生成
- 网络设置：公网地址、DNS、面板端口、自定义各服务端口；保存后自动重写配置并放行防火墙
- 日志与审计：客户端上下线、认证、服务操作、设置变更和系统事件，支持分类筛选与搜索
- 版本更新：面板每天 00:00 自动检查 GitHub Releases，也可手动检查；发现新版本后可一键从 GitHub 拉取最新 Release 并重启面板，更新说明来自 GitHub Releases，VPN 服务不中断
- 界面：浅色 / 深色 / 纯黑三套主题，桌面与移动端适配

### 计费与流量

- 按用户统计上传/下载流量，支持流量周期性（日/周/月）与一次性流量套餐
- 余额扣减、流量配额告警、超额自动停用，支持计费规则复用
- 可选按用户配置带宽限制

### 部署与运维

- 支持 Ubuntu / Debian，安装脚本自动安装系统依赖、初始化证书/密钥/管理员账号并配置 systemd 服务
- 一键在线安装/升级：自动识别 VPS 公网 IP 与可用面板端口，无需手动传参
- 升级已有安装时只替换二进制并重启面板，保留用户/计费/配置，已建立的 VPN 连接不中断
- 状态文件与凭据权限为 `0600`

暂不支持：IKEv2、PPTP、SSTP。

## 一键安装 / 更新

在 Ubuntu / Debian VPS 上以 root 执行，**无需填写 IP 或端口**：

```sh
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh | sudo bash
```

脚本会：

1. 自动识别 VPS 公网 IPv4 并写入服务器地址
2. 自动选择面板端口：8080 可用则使用 8080，否则随机选择 5 位非常用端口
3. 下载最新 GitHub Release 的 Linux amd64 二进制
4. 首次安装时初始化配置、证书、管理员账号和 systemd 服务；已有 `state.json` 时进入升级模式

首次安装的初始管理员账号和密码保存在 VPS 的 `/root/router-vpn-init.txt`（权限 `0600`），安装完成会输出面板地址。请在云厂商安全组放行面板 TCP 端口及所需的 VPN UDP 端口（OpenVPN、L2TP 1701、IPsec 500/4500、WireGuard）；本机 UFW 会自动放行。

可选覆盖（通常不需要）：

```sh
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh \
  | sudo bash -s -- --host vpn.example.com --panel-port 28473
```

## 使用说明

- 登录面板后在“设置”中确认公网地址、DNS、面板端口，并查看各客户端接入指南
- 在“用户”页创建账号，按需开通 OpenVPN / L2TP / WireGuard 并下载配置
- 在“服务”页可启停服务、修改各协议端口或随机生成端口，保存后面板自动放行防火墙
- 在“计费”页配置套餐规则，在“连接/日志”页排查在线会话与断线原因
- 公网使用建议绑定域名并通过 HTTPS 反向代理访问面板
- 安装与升级细节见 [`docs/vps-install.md`](docs/vps-install.md)，版本规则见 [`docs/VERSIONING.md`](docs/VERSIONING.md)

## 开发

```sh
go test ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o dist/router-vpn .
```

## 安全说明

- 面板使用登录会话、HttpOnly Cookie 和 CSRF 校验；面板默认 HTTP，公网使用请配置 HTTPS
- L2TP/CHAP 需要明文保存账号密码；状态文件与更新缓存权限均为 `0600`
- 管理员密码在首次 `init` 时随机生成，没有固定默认值
- 面板更新仅从本仓库 GitHub Releases 下载二进制，并校验 ELF 文件头与 GitHub 提供的 SHA-256 摘要
