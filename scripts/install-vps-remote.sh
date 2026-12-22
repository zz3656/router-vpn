#!/usr/bin/env bash
# RouterVPN 远程一键安装脚本（在全新或已有安装的 Ubuntu/Debian VPS 上以 root 运行）。
# 通常由本地 scripts/install-vps.sh 自动上传并调用。
set -euo pipefail

usage() {
  cat <<'EOF'
用法: install-vps-remote.sh --host <公网IP或域名> --binary <router-vpn二进制路径> [--panel-port <端口>]

  --host        必填，写入 public_host（客户端连接地址 / L2TP 本地标识）
  --binary      必填，已上传的 Linux amd64 router-vpn 二进制
  --panel-port  可选，首次安装时的面板监听端口（1024-65535，默认 8080）

已有 /var/lib/router-vpn/state.json 时进入升级模式：保留全部配置/用户/计费数据，
只替换二进制并重启面板服务，不重启 OpenVPN/L2TP/WireGuard，不中断在线会话。
EOF
}

HOST=""
BINARY=""
PANEL_PORT=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --host) HOST="${2:-}"; shift 2 ;;
    --binary) BINARY="${2:-}"; shift 2 ;;
    --panel-port) PANEL_PORT="${2:-}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage >&2; exit 2 ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  echo "必须以 root 运行（请使用 root@VPS 或在 VPS 上 sudo bash）" >&2
  exit 1
fi
if [ -z "$HOST" ] || [ -z "$BINARY" ]; then
  echo "--host 与 --binary 必填" >&2
  usage >&2
  exit 2
fi
if ! [[ "$HOST" =~ ^[A-Za-z0-9.-]+$ ]]; then
  echo "--host 只能是 IPv4 或域名，不能包含协议、端口或空白" >&2
  exit 2
fi
if [ ! -f "$BINARY" ]; then
  echo "找不到二进制文件: $BINARY" >&2
  exit 1
fi
if [ -n "$PANEL_PORT" ]; then
  if ! [[ "$PANEL_PORT" =~ ^[0-9]+$ ]] || [ "$PANEL_PORT" -lt 1024 ] || [ "$PANEL_PORT" -gt 65535 ]; then
    echo "--panel-port 需为 1024-65535 之间的整数" >&2
    exit 2
  fi
fi

if ! command -v apt-get >/dev/null 2>&1; then
  echo "当前脚本仅支持 Ubuntu/Debian（缺少 apt-get）" >&2
  exit 1
fi

echo "==> 安装系统依赖"
DEPS=(
  openvpn strongswan-charon strongswan-starter strongswan-swanctl
  xl2tpd ppp wireguard-tools iptables openssl ca-certificates
)
MISSING=()
for pkg in "${DEPS[@]}"; do
  if ! dpkg -s "$pkg" >/dev/null 2>&1; then
    MISSING+=("$pkg")
  fi
done
if [ "${#MISSING[@]}" -gt 0 ]; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update
  apt-get install -y "${MISSING[@]}"
else
  echo "依赖均已安装，跳过 apt-get"
fi

echo "==> 安装 RouterVPN 二进制"
install -d -m 0755 /opt/router-vpn
if [ -x /opt/router-vpn/router-vpn ]; then
  BACKUP="/opt/router-vpn/router-vpn.prev.$(date +%Y%m%d%H%M%S)"
  cp -a /opt/router-vpn/router-vpn "$BACKUP"
  echo "已备份旧二进制: $BACKUP"
fi
install -m 0755 "$BINARY" /opt/router-vpn/router-vpn

STATE="/var/lib/router-vpn/state.json"
FRESH=0
if [ ! -f "$STATE" ]; then
  FRESH=1
  echo "==> 首次安装：初始化配置、证书、密钥和管理员账号"
  INIT_ENV=(ROUTER_VPN_PUBLIC_HOST="$HOST")
  if [ -n "$PANEL_PORT" ]; then
    INIT_ENV+=(ROUTER_VPN_PANEL_PORT="$PANEL_PORT")
  fi
  INIT_OUT="$(env "${INIT_ENV[@]}" /opt/router-vpn/router-vpn init)"
  printf '%s\n' "$INIT_OUT" | tee /root/router-vpn-init.txt
  chmod 0600 /root/router-vpn-init.txt
  echo "初始化凭据已保存到 /root/router-vpn-init.txt（权限 0600）"
else
  echo "==> 检测到已有安装，进入升级模式（保留 state/用户/计费/配置）"
fi

systemctl daemon-reload
SERVICES=(
  router-vpn-nat.service
  router-vpn.service
  router-vpn-openvpn.service
  wg-quick@wg0.service
  strongswan-starter.service
  xl2tpd.service
)
if [ "$FRESH" -eq 1 ]; then
  systemctl enable --now "${SERVICES[@]}"
else
  systemctl enable "${SERVICES[@]}" >/dev/null 2>&1 || true
  # 升级模式只重启面板；VPN 守护进程若未运行则启动，已运行的保持在线
  systemctl restart router-vpn.service
  systemctl start router-vpn-nat.service router-vpn-openvpn.service wg-quick@wg0.service strongswan-starter.service xl2tpd.service
fi

if [ -z "$PANEL_PORT" ]; then
  PANEL_PORT="$(sed -n 's/.*"panel_port"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$STATE" 2>/dev/null | head -n1 || true)"
fi
if [ -z "$PANEL_PORT" ]; then
  PANEL_PORT=8080
fi

echo "==> 等待面板端口 ${PANEL_PORT} 就绪"
READY=0
for _ in $(seq 1 20); do
  if bash -c "exec 3<>/dev/tcp/127.0.0.1/${PANEL_PORT}" 2>/dev/null; then
    READY=1
    break
  fi
  sleep 0.5
done
if [ "$READY" -ne 1 ]; then
  echo "面板端口 ${PANEL_PORT} 未在 10 秒内就绪，请检查 journalctl -u router-vpn.service" >&2
  exit 1
fi

echo "==> 服务状态"
FAILED=0
for svc in "${SERVICES[@]}"; do
  state="$(systemctl is-active "$svc" 2>/dev/null || true)"
  printf '  %-38s %s\n' "$svc" "$state"
  if [ "$state" != "active" ]; then
    FAILED=1
  fi
done
if [ "$FAILED" -ne 0 ]; then
  echo "存在未处于 active 的服务，请检查 systemctl status / journalctl" >&2
  exit 1
fi

echo
echo "RouterVPN 安装完成"
echo "  面板地址: http://${HOST}:${PANEL_PORT}/"
if [ "$FRESH" -eq 1 ]; then
  echo "  初始登录凭据: /root/router-vpn-init.txt"
else
  echo "  升级模式: 已保留原管理员密码和全部用户数据"
fi
echo "  提醒: 云厂商安全组需放行 TCP ${PANEL_PORT} 及所需 UDP VPN 端口"
