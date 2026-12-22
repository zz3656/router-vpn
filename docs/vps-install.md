# RouterVPN 一键安装到 VPS

## 使用方式

在本地仓库目录执行（需要能用 root SSH 登录 VPS，密钥或密码交互均可）：

```sh
./scripts/install-vps.sh root@VPS_IP
```

自定义公网地址和首次安装的面板端口：

```sh
./scripts/install-vps.sh root@VPS_IP --host vpn.example.com --panel-port 28473
```

指定现成二进制、不自动构建：

```sh
./scripts/install-vps.sh root@VPS_IP --binary ./dist/router-vpn
```

如果本机需要绑定源地址绕过代理 TUN，可追加 SSH 选项：

```sh
SSH_OPTS="-b 172.16.0.2 -o StrictHostKeyChecking=accept-new" \
  ./scripts/install-vps.sh root@VPS_IP
```

脚本默认使用 `dist/router-vpn`；不存在时会用项目内 `.toolchain/go/bin/go` 或系统 `go` 自动构建 Linux amd64 二进制。

## 脚本做了什么

1. 本地构建 `dist/router-vpn`（如需要）
2. 通过 SSH 上传二进制和 `scripts/install-vps-remote.sh` 到 VPS 的 `/tmp/router-vpn-install/`
3. 在 VPS 上：
   - 安装缺失依赖：openvpn、strongswan、xl2tpd、ppp、wireguard-tools、iptables、openssl、ca-certificates
   - 安装二进制到 `/opt/router-vpn/router-vpn`（已有旧版会自动备份）
   - 无 `state.json`：执行 `router-vpn init` 生成证书/密钥/管理员密码/服务单元
   - 有 `state.json`：自动进入升级模式，保留用户/计费配置
   - 启用并检查 `router-vpn-nat`、`router-vpn`、`router-vpn-openvpn`、`wg-quick@wg0`、`strongswan-starter`、`xl2tpd`
   - 等待面板端口可连接并输出服务状态
4. 清理 VPS 上的 `/tmp/router-vpn-install/`

首次安装时，初始化输出及管理员初始密码同时保存在 VPS 的 `/root/router-vpn-init.txt`（权限 `0600`）。

## 首次安装后的收尾

- 云厂商安全组放行：
  - TCP：面板端口（默认 `8080`）
  - UDP：OpenVPN / L2TP / WireGuard / IPsec 端口（默认 `1194`、`1701`、`51820`、`500`、`4500`）
- 登录面板修改公网地址、DNS、端口，创建用户
- 长期公网使用建议配置域名和 HTTPS 反向代理
- 如本机 UFW 开启，NAT 服务会自动尝试放行面板和 VPN 端口

## 远程脚本单独使用

也可以在 VPS 上直接运行上传后的 `install-vps-remote.sh`：

```sh
bash install-vps-remote.sh --host VPS_IP --binary /tmp/router-vpn [--panel-port 28473]
```

重复运行是幂等的：已有 state 时只替换二进制并重启面板服务，不重启正在运行的 OpenVPN/L2TP/WireGuard 守护进程。

## 基于 GitHub 的在线安装 / 更新

仓库已公开，无需本地仓库，也无需 Token，在 VPS 上直接执行：

```sh
curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh \
  | sudo bash -s -- --host VPS_IP [--panel-port 28473]
```

脚本流程：
1. 通过 GitHub API 拉取 `main` 分支的 `scripts/install-vps-remote.sh`
2. 读取 GitHub 最新 Release，找到资产 `router-vpn-linux-amd64` 并下载
3. 校验 ELF 头后执行远程安装脚本：首次安装执行 `init`；已有 `state.json` 时进入升级模式
4. 临时文件在结束后自动清理

可选设置 `GITHUB_TOKEN` 仅用于提高 GitHub API 速率限制（未认证 API 为每小时 60 次），不是必需。

### 发布带二进制的 Release

在线安装依赖最新 Release 中的 `router-vpn-linux-amd64` 资产。每次发布新版本前：

```sh
cd ~/projects/router-vpn
# 修改 version.go，运行测试并构建
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o dist/router-vpn .
git add -A && git commit -m 'Release vX.Y.Z: ...' && git push origin main
cp dist/router-vpn dist/router-vpn-linux-amd64
gh release create vX.Y.Z dist/router-vpn-linux-amd64 --title vX.Y.Z --generate-notes
```

如果后续将仓库重新改为私有，可在命令中设置 `GITHUB_TOKEN`，脚本会自动携带 `Authorization: Bearer` 请求头。

