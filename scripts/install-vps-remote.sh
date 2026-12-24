#!/usr/bin/env bash
# RouterVPN 远程一键安装脚本（在全新或已有安装的 Ubuntu/Debian VPS 上以 root 运行）。
# 通常由本地 scripts/install-vps.sh 自动上传并调用。
set -euo pipefail

is_port_free() {
  local port="$1"
  ! (exec 3<>"/dev/tcp/127.0.0.1/${port}") 2>/dev/null
}

is_common_port() {
  case "$1" in
    22|80|443|500|1024|1194|1433|1521|1701|3000|3128|3306|3389|4500|5000|51820|5432|6379|8000|8080|8081|8443|8888|9000|9090|10000|18080|28471) return 0 ;;
    *) return 1 ;;
  esac
}

pick_panel_port() {
  if is_port_free 8080; then
    echo 8080
    return
  fi
  local i p
  for i in $(seq 1 40); do
    p=$((RANDOM % 30000 + 20000))
    if ! is_common_port "$p" && is_port_free "$p"; then
      echo "$p"
      return
    fi
  done
  echo 8080
}

detect_public_host() {
  local ip=""
  if command -v ip >/dev/null 2>&1; then
    ip="$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\) .*/\1/p' | head -n1 || true)"
  fi
  if [ -z "$ip" ] && command -v curl >/dev/null 2>&1; then
    ip="$(curl -4 -fsS --max-time 6 https://api.ipify.org 2>/dev/null || true)"
  fi
  if [ -z "$ip" ]; then
    ip="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
  fi
  printf '%s' "$ip"
}

usage() {
  cat <<'EOF'
用法: install-vps-remote.sh [--host <公网IP或域名>] --binary <router-vpn二进制路径> [--panel-port <端口>]

  --host        可选，写入 public_host；默认自动识别本机公网 IPv4
  --binary      必填，已上传的 Linux amd64 router-vpn 二进制
  --panel-port  可选，首次安装时的面板监听端口；默认自动判断（8080 可用则 8080，否则随机非常用端口）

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
if [ -z "$BINARY" ]; then
  echo "--binary 必填" >&2
  usage >&2
  exit 2
fi
if [ -z "$HOST" ]; then
  HOST="$(detect_public_host)"
  if [ -z "$HOST" ]; then
    echo "无法自动识别公网 IP，请使用 --host 指定" >&2
    exit 2
  fi
  echo "==> 自动识别公网地址: ${HOST}"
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
  if [ -z "$PANEL_PORT" ]; then
    PANEL_PORT="$(pick_panel_port)"
    echo "==> 自动选择面板端口: ${PANEL_PORT}"
  fi
  echo "==> 首次安装：初始化配置、证书、密钥和管理员账号"
  INIT_ENV=(ROUTER_VPN_PUBLIC_HOST="$HOST" ROUTER_VPN_PANEL_PORT="$PANEL_PORT")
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

ENTRY_PATH="$(sed -n 's/.*"entry_path"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$STATE" 2>/dev/null | head -n1 || true)"
ENTRY_ENABLED=0
if grep -q '"entry_enabled"[[:space:]]*:[[:space:]]*true' "$STATE" 2>/dev/null; then
  ENTRY_ENABLED=1
fi
PANEL_PASSWORD=""
if [ "$FRESH" -eq 1 ]; then
  PANEL_PASSWORD="$(printf '%s\n' "$INIT_OUT" | sed -n 's/^Password:[[:space:]]*//p' | head -n1 || true)"
fi

echo
echo "RouterVPN 安装完成"
if [ "$ENTRY_ENABLED" -eq 1 ] && [ -n "$ENTRY_PATH" ]; then
  SAFE_URL="http://${HOST}:${PANEL_PORT}/${ENTRY_PATH}"
  echo "  安全访问地址: ${SAFE_URL}"
  echo "  普通地址:     http://${HOST}:${PANEL_PORT}/  （不带安全入口会返回 404，属正常）"
else
  SAFE_URL="http://${HOST}:${PANEL_PORT}/"
  echo "  面板地址:     ${SAFE_URL}"
  echo "  安全入口:     未启用（可在设置页或首次向导里开启）"
fi
if [ "$FRESH" -eq 1 ]; then
  echo "  管理员账号:   admin"
  echo "  初始密码:     ${PANEL_PASSWORD}  （首次登录后向导会要求修改）"
  echo "  凭据文件:     /root/router-vpn-init.txt（0600）"
else
  echo "  升级模式: 已保留原管理员密码、安全入口和全部用户数据"
fi
echo "  提醒: 云厂商安全组需放行 TCP ${PANEL_PORT} 及所需 UDP VPN 端口"
if [ "$ENTRY_ENABLED" -eq 1 ] && [ -n "$ENTRY_PATH" ]; then
  SAFE_CODE="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "http://127.0.0.1:${PANEL_PORT}/${ENTRY_PATH}" || true)"
  PLAIN_CODE="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "http://127.0.0.1:${PANEL_PORT}/" || true)"
  if [ "$SAFE_CODE" = "302" ] && [ "$PLAIN_CODE" = "404" ]; then
    echo "  安全入口自检: 通过（带入口 ${SAFE_CODE}，不带入口 ${PLAIN_CODE}）"
  else
    echo "  安全入口自检: 异常（带入口 ${SAFE_CODE}，不带入口 ${PLAIN_CODE}；预期 302 / 404）" >&2
  fi
fi
