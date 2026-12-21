# RouterVPN 项目指引

## 路径

- Ubuntu 源码目录：`/home/ceasar/projects/router-vpn`
- 旧路径 `/home/ceasar/router-vpn` 是指向上述目录的符号链接
- 运行中的面板二进制：`/opt/router-vpn/router-vpn`

## 架构

- 纯 Go 标准库单二进制，无第三方 Go 依赖
- 前端是内嵌在 Go 二进制里的单文件 `web/index.html`，原生 JS/CSS，不引入 React/Vue
- 主要文件：`main.go`（HTTP/API）、`auth.go`（会话/CSRF）、`system.go`（`/api/system` 采样）、`sessions.go`（在线连接）、`settings.go`、`provision.go`、`web/index.html`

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
- 面板登录账号与密码请从用户或运行环境中获取，不要写进项目文件

## 当前 UI

- 概览：资源卡（CPU/RAM/Swap/存储）、接口吞吐、TCP/UDP 连接图、主机与面板摘要、接口表、服务/会话/事件
- 看板支持浅色/深色/纯黑主题，主题保存在浏览器 `localStorage`
- W-UI 调研与取舍见 `docs/w-ui-research/RESEARCH.md`
- 页面设计约束见 `PRODUCT.md`、`DESIGN.md`

## 已知问题

- 爱快客户端可能周期性重拨 L2TP，产生多个 `ppp` 会话；这是此前未解决的稳定性问题
- 接口流量监控只展示 WAN 和当前在线接口，不展示 Linux 残留的 down VPN 接口
- 登录失败锁定（10 次/5 分钟/按直连 IP）保存在面板内存里，面板重启后清空；面板在反向代理后面时按代理 IP 计数
- 用户变更写配置失败时会回滚 state；若 L2TP 与 WireGuard 配置只有部分写入成功，下一次用户变更或保存设置会重写全部受管配置
