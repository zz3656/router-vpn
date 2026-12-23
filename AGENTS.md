# RouterVPN 项目指引

## 路径

- Ubuntu 源码目录：`/home/ceasar/projects/router-vpn`
- 旧路径 `/home/ceasar/router-vpn` 是指向上述目录的符号链接
- 运行中的面板二进制：`/opt/router-vpn/router-vpn`

## 架构

- 纯 Go 标准库单二进制，无第三方 Go 依赖
- 前端是内嵌在 Go 二进制里的单文件 `web/index.html`，原生 JS/CSS，不引入 React/Vue
- 主要文件：`main.go`（HTTP/API/用户与状态）、`auth.go`（会话/CSRF/状态迁移）、`system.go`（`/api/system` 采样）、`sessions.go`（在线连接）、`billing.go`（流量账本/周期/配额/余额/充值）、`billing_rules.go`（计费规则模板 CRUD/用户套用同步）、`bandwidth.go`（tc 限速脚本）、`session_watch.go`、`settings.go`、`provision.go`、`web/index.html`
- 持久化文件：`/var/lib/router-vpn/state.json`（schema 9，含用户服务权限 `allowed_services`、拨号上限 `max_sessions`、计费规则与三项服务地址池范围，0600）、`/var/lib/router-vpn/usage.json`（流量账本，0600）、`/var/lib/router-vpn/events.json`（事件，0600）；均由运行面板以 root 维护，禁止写入仓库或提交
- 带宽限速由面板生成并执行 `/opt/router-vpn/bandwidth.sh`；只有 root 运行面板时才会实际下发 `tc` 规则

## 构建

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o router-vpn .
```

Ubuntu 主机系统 PATH 里没有 `go` 命令；项目内自带用户态 Go 工具链（`.toolchain/go/bin`），无需 sudo 即可构建和测试：

```sh
export PATH="$PWD/.toolchain/go/bin:$PATH"
go vet ./...
go test ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o dist/router-vpn .
```

也可以在 macOS 上交叉编译后上传。

## 验证

```sh
go vet ./...
```

前端脚本可从 `web/index.html` 中提取后运行 `node --check` 校验；涉及 UI 时还需验证 1440px 桌面端和 390px 移动端，以及浅色/深色/纯黑三种主题。

## 部署面板

- 只替换 `/opt/router-vpn/router-vpn`，然后重启 `router-vpn.service`
- 不要随意重启 `router-vpn-openvpn.service`、`strongswan-starter.service`、`xl2tpd.service`、`wg-quick@wg0.service`；协议服务重启会断开现有客户端
- 状态文件 `/var/lib/router-vpn/state.json` 含管理员密码、用户密码和密钥，禁止写入仓库或提交
- `/var/lib/router-vpn/usage.json` 是流量/计费账本，部署或重启面板时不要删除；备份/迁移需保留权限 0600
- 计费时区默认 `Asia/Shanghai`（可用 `ROUTER_VPN_BILLING_TZ` 覆盖），自然月边界按该时区计算；1 GB 按 1024³ 字节（GiB）计费和展示
- 面板登录账号与密码请从用户或运行环境中获取，不要写进项目文件
- 带宽限速依赖 iproute2 的 `tc`，只修改 `tun0`/`wg0`/`pppN` 上由本面板管理的 HTB/ingress qdisc；不要手工在这些接口上叠加其它 root qdisc

## 当前 UI

- 概览：资源卡（CPU/RAM/Swap/存储）、接口吞吐、TCP/UDP 连接图、主机与面板摘要、接口表、服务/会话/事件
- 看板支持浅色/深色/纯黑主题，主题保存在浏览器 `localStorage`
- W-UI 调研与取舍见 `docs/w-ui-research/RESEARCH.md`
- 页面设计约束见 `PRODUCT.md`、`DESIGN.md`

## 发布说明

- 每个面向用户的提交必须有清晰的中文标题和正文，正文用短横线列出改了什么、修复了什么、解决了什么问题（`scripts/ci-release.py` 会将这些内容写入对应版本的 Release Notes，正文会作为子条目跟随提交标题）
- 不要只写英文标题不写正文；Release Notes 会按破坏性变更、新增与更新、修复内容、其他更新分类生成，用户需要看懂每个版本具体改了什么

## 已知问题

- 爱快客户端可能周期性重拨 L2TP，产生多个 `ppp` 会话；这是此前未解决的稳定性问题
- 计费账本按 2 秒采样累计，会话最后不足 2 秒的流量可能未计入；`usage.json` 损坏/删除会丢失历史累计；在线支付尚未实现
- 带宽限制按单条在线隧道的隧道 IP 下发，同一用户多协议同时在线时不跨协议聚合限速；重连后下一轮监控重新下发
- 接口流量监控只展示 WAN 和当前在线接口，不展示 Linux 残留的 down VPN 接口
- 登录失败锁定（10 次/5 分钟/按直连 IP）保存在面板内存里，面板重启后清空；面板在反向代理后面时按代理 IP 计数
- 用户变更写配置失败时会回滚 state；若 L2TP 与 WireGuard 配置只有部分写入成功，下一次用户变更或保存设置会重写全部受管配置
