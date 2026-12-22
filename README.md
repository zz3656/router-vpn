# RouterVPN

[![Latest Release](https://img.shields.io/github/v/release/zz3656/router-vpn)](https://github.com/zz3656/router-vpn/releases/latest)

面向爱快、RouterOS 等路由器客户端的轻量 VPN 服务端与管理面板。纯 Go 标准库实现，单一二进制部署，支持 OpenVPN、L2TP/IPsec、WireGuard。

最新版本与更新内容见 [GitHub Releases](https://github.com/zz3656/router-vpn/releases/latest)。

## 主要功能

- **OpenVPN**：自定义 UDP 端口，CA + 用户名/密码认证，不要求 tls-crypt，支持 LZO 压缩开关
- **L2TP/IPsec**：自定义 UDP 端口，PSK + 用户名/密码，IKE 提议兼容爱快
- **WireGuard**：自定义 UDP 端口，每用户独立密钥与 IP
- **管理面板**：实时概览、用户/会话/日志管理、服务启停与开机自启、主题切换、移动端适配
- **权限与计费**：按用户开通协议、限制同时在线数；流量统计、周期/流量套餐、配额告警与自动停用、带宽限制、余额扣减
- **一键部署**：GitHub 在线安装/升级脚本，首次安装可指定面板端口

暂不支持：IKEv2、PPTP、SSTP。

## 一键安装 / 更新

支持 Ubuntu / Debian，使用 root 执行：

```sh
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh \
  | sudo bash -s -- --host VPS_IP
```

首次安装可指定面板端口：

```sh
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh \
  | sudo bash -s -- --host VPS_IP --panel-port 28473
```

脚本会自动下载最新 Release 二进制、安装系统依赖并完成初始化或升级。已有 `state.json` 时只替换二进制并重启面板，不中断已运行的 VPN 连接。

首次安装的初始管理员凭据保存在 VPS 的 `/root/router-vpn-init.txt`（权限 `0600`）。请在云厂商安全组放行面板 TCP 端口及所需的 VPN UDP 端口。

## 使用说明

- 登录面板后修改公网地址、DNS、服务端口与开机启动
- 在“用户”页创建账号，按需开通 OpenVPN / L2TP / WireGuard 并下载配置
- 公网使用建议配置域名和 HTTPS 反向代理
- 版本规则与发布流程见 [`docs/VERSIONING.md`](docs/VERSIONING.md)
- 安装与升级细节见 [`docs/vps-install.md`](docs/vps-install.md)

## 自动发布

每次推送到 `main` 后，GitHub Actions 会自动运行测试、构建 Linux amd64 二进制并发布新 Release：

- 破坏性更新：主版本号 +1
- 新增功能（`feat:` 等）：次版本号 +1
- 修复与其他更新（`fix:`、`docs:` 等）：修订号 +1
- Release 说明仅列出实际存在的分类（新增功能 / 修复 Bug / 其他更新 / 破坏性变更），没有变更的分类不写

## 开发

```sh
go test ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o dist/router-vpn .
```

## 安全说明

- 面板使用登录会话、HttpOnly Cookie 和 CSRF 校验；默认 HTTP，公网使用请加 HTTPS
- L2TP/CHAP 需要明文保存账号密码；状态文件权限为 `0600`
- 管理员密码在首次 `init` 时随机生成，没有固定默认值
