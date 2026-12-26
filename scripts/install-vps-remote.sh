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

STATE="/var/lib/router-vpn/state.json"
STATE_BIN="/opt/router-vpn/router-vpn"

# state_info_field KEY：读取 state 字段并打印值（取不到时输出空）。
# state.json 是 AES-256-GCM 密文（RVENC1 头），不能再 grep/sed 明文 JSON，所以优先
# 调用已安装二进制的 `router-vpn info`；旧版本二进制没有该子命令时返回空，
# 由调用方回退到旧版明文 state 的正则解析。
state_info_field() {
  local key="$1"
  if [ -f "$STATE" ] && [ -x "$STATE_BIN" ]; then
    "$STATE_BIN" info 2>/dev/null | awk -F= -v k="$key" '$1 == k { sub(/^[^=]*=/, ""); print; exit }' || true
  fi
}

# 系统更新（--system-update）：刷新软件源并升级已安装的软件包，非交互执行。
run_system_update() {
  echo "==> 更新系统软件源与已安装软件包（apt-get update && apt-get upgrade）"
  export DEBIAN_FRONTEND=noninteractive
  export NEEDRESTART_MODE=a
  apt-get update
  # 配置文件冲突一律保留本机现有版本，避免 upgrade 卡在 dpkg 询问上
  apt-get upgrade -y -o Dpkg::Options::="--force-confdef" -o Dpkg::Options::="--force-confold"
  if [ -f /var/run/reboot-required ]; then
    echo "提示：部分系统更新需要重启 VPS 后才会完全生效（存在 /var/run/reboot-required）"
  fi
}

usage() {
  cat <<'EOF'
用法: install-vps-remote.sh [--host <公网IP或域名>] --binary <router-vpn二进制路径> [--panel-port <端口>]
                            [--admin-user <用户名>] [--admin-password <密码>] [--entry <安全入口>]
                            [--system-update]
      install-vps-remote.sh --uninstall [--purge]

  --host            可选，写入 public_host；默认自动识别本机公网 IPv4
  --binary          必填，已上传的 Linux amd64 router-vpn 二进制
  --panel-port      可选，首次安装时的面板监听端口；默认自动判断（8080 可用则 8080，否则随机非常用端口）
  --admin-user      可选，首次安装的管理员用户名；默认 admin（2-32 位字母、数字、下划线、点或短横线）
  --admin-password  可选，首次安装的管理员密码；默认随机生成（4-64 位，不含空白/引号/反斜杠）
  --entry           可选，首次安装的安全入口；默认随机 8 位（6-32 位小写字母或数字，不可为 api/assets）
  --system-update   安装/升级前先更新系统：apt-get update 刷新软件源 + apt-get upgrade 升级已安装软件包（非交互）
  --uninstall       卸载 RouterVPN（停止并移除服务/程序/VPN 配置/NAT 与 UFW 规则），保留 /var/lib/router-vpn 数据
  --purge           与 --uninstall 一起使用：同时删除 /var/lib/router-vpn 数据（用户、计费、日志、历史）

管理员用户名/密码/安全入口/面板端口仅在全新安装（无 state.json）时生效；
已有 /var/lib/router-vpn/state.json 时进入升级模式：保留全部配置、用户/计费数据、管理员密码与安全入口，
只替换二进制并重启面板服务，不重启 OpenVPN/L2TP/WireGuard，不中断在线会话。
EOF
}

# 卸载 RouterVPN。$1 = 1 表示同时删除数据目录。
uninstall_routervpn() {
  local purge="$1"
  local state_file="/var/lib/router-vpn/state.json"
  local data_dir="/var/lib/router-vpn"

  # 必须在删除 /opt/router-vpn 之前读取 state（加密 state 只能靠已安装二进制解密）
  local ports="" key v
  for key in panel_port openvpn_port l2tp_port wireguard_port; do
    v="$(state_info_field "$key")"
    if [[ "$v" =~ ^[0-9]+$ ]] && [ "$v" -ge 1 ]; then
      ports+="$v "
    fi
  done
  if [ -z "$ports" ] && [ -f "$state_file" ]; then
    # 旧版明文 state（或旧二进制没有 info 子命令）的回退解析
    ports="$(sed -n 's/.*"\(panel_port\|openvpn_port\|l2tp_port\|wireguard_port\)"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\2/p' "$state_file" | sort -u | tr '\n' ' ')"
  fi

  echo "==> 停止并禁用服务"
  for svc in router-vpn.service router-vpn-openvpn.service router-vpn-nat.service \
             wg-quick@wg0.service strongswan-starter.service xl2tpd.service; do
    systemctl stop "$svc" >/dev/null 2>&1 || true
    systemctl disable "$svc" >/dev/null 2>&1 || true
  done

  echo "==> 删除 systemd 单元"
  rm -f /etc/systemd/system/router-vpn.service \
        /etc/systemd/system/router-vpn-openvpn.service \
        /etc/systemd/system/router-vpn-nat.service
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl reset-failed >/dev/null 2>&1 || true

  echo "==> 删除程序与 VPN 配置"
  rm -rf /opt/router-vpn
  if [ "$purge" -eq 1 ]; then
    rm -rf /etc/router-vpn
  fi
  rm -f /etc/wireguard/wg0.conf
  rm -f /etc/ppp/ip-up.d/router-vpn /etc/ppp/ip-down.d/router-vpn /etc/ppp/options.xl2tpd /etc/ppp/chap-secrets
  rm -f /etc/xl2tpd/xl2tpd.conf /etc/xl2tpd/l2tp-secrets
  rm -f /etc/ipsec.conf /etc/ipsec.secrets
  rm -rf /run/router-vpn-l2tp
  rm -f /run/router-vpn-bandwidth.devs /run/router-vpn-openvpn.sock
  rm -f /root/router-vpn-init.txt /root/router-vpn.new
  rm -rf /tmp/router-vpn-install /tmp/router-vpn-online.*
  ip link del wg0 >/dev/null 2>&1 || true
  ip link del tun0 >/dev/null 2>&1 || true

  echo "==> 清理 NAT / 策略路由 / 防火墙规则"
  if command -v iptables >/dev/null 2>&1; then
    iptables-save -t nat 2>/dev/null \
      | grep -E '^-A POSTROUTING .*-s 10\.(8|66|77)\.0\.0/24( |$)' \
      | sed 's|^-A |iptables -w -t nat -D |' \
      | while IFS= read -r line; do eval "$line" >/dev/null 2>&1 || true; done
    iptables-save -t filter 2>/dev/null \
      | grep -E '^-A FORWARD .*-s 10\.(8|66|77)\.0\.0/24( |$)' \
      | sed 's|^-A |iptables -w -D |' \
      | while IFS= read -r line; do eval "$line" >/dev/null 2>&1 || true; done
  fi
  ip rule del from 10.8.0.0/24 lookup main pref 8000 >/dev/null 2>&1 || true
  ip rule del from 10.66.0.0/24 lookup main pref 8001 >/dev/null 2>&1 || true
  ip rule del from 10.77.0.0/24 lookup main pref 8002 >/dev/null 2>&1 || true

  if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then
    for p in $ports 8080 1194 1701 51820 500 4500; do
      ufw --force delete allow "$p/tcp" >/dev/null 2>&1 || true
      ufw --force delete allow "$p/udp" >/dev/null 2>&1 || true
    done
  fi

  echo "==> 处理数据目录"
  if [ "$purge" -eq 1 ]; then
    rm -rf "$data_dir"
  fi

  echo
  echo "RouterVPN 已卸载"
  echo "  已移除: /opt/router-vpn、VPN 配置（OpenVPN/WireGuard/L2TP/IPsec）、systemd 服务、NAT 与 UFW 规则"
  if [ "$purge" -eq 1 ]; then
    echo "  数据:   已删除 /var/lib/router-vpn 与 /etc/router-vpn（state/usage/events/history、OpenVPN 服务器证书）"
  else
    echo "  数据:   已保留 /var/lib/router-vpn 与 /etc/router-vpn/openvpn 证书（重新安装会自动沿用原有用户/计费/配置，旧客户端配置继续有效）"
    echo "          如需同时删除数据：--uninstall --purge"
  fi
  echo "  说明:   未卸载系统依赖包（openvpn、strongswan、xl2tpd、wireguard-tools、ppp）"
}

HOST=""
BINARY=""
PANEL_PORT=""
ADMIN_USER=""
ADMIN_PASSWORD=""
ENTRY_PATH=""
UNINSTALL=0
PURGE=0
SYSTEM_UPDATE=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --host) HOST="${2:-}"; shift 2 ;;
    --binary) BINARY="${2:-}"; shift 2 ;;
    --panel-port) PANEL_PORT="${2:-}"; shift 2 ;;
    --admin-user) ADMIN_USER="${2:-}"; shift 2 ;;
    --admin-password) ADMIN_PASSWORD="${2:-}"; shift 2 ;;
    --entry) ENTRY_PATH="${2:-}"; shift 2 ;;
    --system-update) SYSTEM_UPDATE=1; shift ;;
    --uninstall) UNINSTALL=1; shift ;;
    --purge) PURGE=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage >&2; exit 2 ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  echo "必须以 root 运行（请使用 root@VPS 或在 VPS 上 sudo bash）" >&2
  exit 1
fi

if [ "$UNINSTALL" -eq 1 ] && [ "$SYSTEM_UPDATE" -eq 1 ]; then
  echo "--system-update 只能用于安装/升级，不能与 --uninstall 一起使用" >&2
  exit 2
fi
if [ "$UNINSTALL" -eq 1 ]; then
  uninstall_routervpn "$PURGE"
  exit 0
fi
if [ "$PURGE" -eq 1 ]; then
  echo "--purge 只能与 --uninstall 一起使用" >&2
  exit 2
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
if [ -n "$ADMIN_USER" ] && ! [[ "$ADMIN_USER" =~ ^[A-Za-z0-9_.-]{2,32}$ ]]; then
  echo "--admin-user 需为 2-32 位字母、数字、下划线、点或短横线" >&2
  exit 2
fi
if [ -n "$ADMIN_PASSWORD" ]; then
  if [ "${#ADMIN_PASSWORD}" -lt 4 ] || [ "${#ADMIN_PASSWORD}" -gt 64 ] || printf '%s' "$ADMIN_PASSWORD" | grep -qE "[[:space:]\"'\\\\]"; then
    echo "--admin-password 需为 4-64 位，且不能含空白、引号或反斜杠" >&2
    exit 2
  fi
fi
if [ -n "$ENTRY_PATH" ]; then
  ENTRY_PATH="$(printf '%s' "$ENTRY_PATH" | tr 'A-Z' 'a-z')"
  if ! [[ "$ENTRY_PATH" =~ ^[a-z0-9]{6,32}$ ]] || [ "$ENTRY_PATH" = "api" ] || [ "$ENTRY_PATH" = "assets" ]; then
    echo "--entry 需为 6-32 位小写字母或数字，且不能使用 api/assets 等保留路径" >&2
    exit 2
  fi
fi

if ! command -v apt-get >/dev/null 2>&1; then
  echo "当前脚本仅支持 Ubuntu/Debian（缺少 apt-get）" >&2
  exit 1
fi

APT_UPDATED=0
if [ "$SYSTEM_UPDATE" -eq 1 ]; then
  run_system_update
  APT_UPDATED=1
fi

echo "==> 安装系统依赖"
DEPS=(
  openvpn strongswan-charon strongswan-starter strongswan-swanctl
  xl2tpd ppp wireguard-tools iptables openssl ca-certificates curl iproute2 iputils-ping
)
MISSING=()
for pkg in "${DEPS[@]}"; do
  if ! dpkg -s "$pkg" >/dev/null 2>&1; then
    MISSING+=("$pkg")
  fi
done
if [ "${#MISSING[@]}" -gt 0 ]; then
  export DEBIAN_FRONTEND=noninteractive
  if [ "$APT_UPDATED" -eq 0 ]; then
    apt-get update
  fi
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

FRESH=0
if [ ! -f "$STATE" ]; then
  FRESH=1
  if [ -z "$PANEL_PORT" ]; then
    PANEL_PORT="$(pick_panel_port)"
    echo "==> 自动选择面板端口: ${PANEL_PORT}"
  fi
  echo "==> 首次安装：初始化配置、证书、密钥和管理员账号"
  INIT_ENV=(ROUTER_VPN_PUBLIC_HOST="$HOST" ROUTER_VPN_PANEL_PORT="$PANEL_PORT")
  if [ -n "$ADMIN_USER" ]; then INIT_ENV+=(ROUTER_VPN_ADMIN_USER="$ADMIN_USER"); fi
  if [ -n "$ADMIN_PASSWORD" ]; then INIT_ENV+=(ROUTER_VPN_ADMIN_PASSWORD="$ADMIN_PASSWORD"); fi
  if [ -n "$ENTRY_PATH" ]; then INIT_ENV+=(ROUTER_VPN_ENTRY_PATH="$ENTRY_PATH"); fi
  INIT_OUT="$(env "${INIT_ENV[@]}" /opt/router-vpn/router-vpn init)"
  printf '%s\n' "$INIT_OUT" | tee /root/router-vpn-init.txt
  chmod 0600 /root/router-vpn-init.txt
  echo "初始化凭据已保存到 /root/router-vpn-init.txt（权限 0600）"
else
  echo "==> 检测到已有安装，进入升级模式（保留 state/用户/计费/配置）"
  if [ -n "$ADMIN_USER$ADMIN_PASSWORD$ENTRY_PATH" ] || [ -n "$PANEL_PORT" ]; then
    echo "提示：--panel-port/--admin-user/--admin-password/--entry 仅在全新安装（无 state.json）时生效，本次已忽略"
  fi
  if [ ! -f /etc/systemd/system/router-vpn.service ] || [ ! -f /etc/systemd/system/router-vpn-nat.service ] || [ ! -f /etc/systemd/system/router-vpn-openvpn.service ]; then
    echo "==> 未找到 RouterVPN 服务单元（可能是卸载后保留数据重装），按现有数据重建配置"
    /opt/router-vpn/router-vpn repair
  fi
fi

# state.json 是密文，后续的协议启用状态 / 面板端口 / 安全入口都靠 `router-vpn info` 读取。
# 这里先确认二进制支持 info 且能解开 state（例如在线安装时 Release 资产过旧会在这里明确报错，
# 而不是把未启用的协议服务也一起启动）。
if ! "$STATE_BIN" info >/dev/null 2>&1; then
  echo "无法读取 $STATE（router-vpn info 失败）：请确认安装的二进制是支持 info 子命令的新版本，且 state.key 存在可读" >&2
  exit 1
fi

systemctl daemon-reload

# 按 state 中的 enabled_services 决定启用/启动哪些协议服务（旧版无该映射时视为全部启用）。
# 全新安装时 enabled_services 全为 false，只启动面板与 NAT；协议由首次登录向导选择后启用。
# state.json 是密文，先通过 `router-vpn info` 读取；读不到再回退到旧版明文 state 解析。
svc_enabled_in_state() {
  local name="$1" v=""
  v="$(state_info_field "enabled_${name}")"
  if [ -n "$v" ]; then
    if [ "$v" = "1" ]; then return 0; else return 1; fi
  fi
  if ! grep -q '"enabled_services"[[:space:]]*:[[:space:]]*{' "$STATE" 2>/dev/null; then return 0; fi
  grep -q "\"$name\"[[:space:]]*:[[:space:]]*true" "$STATE" 2>/dev/null
}
START_UNITS=(router-vpn-nat.service router-vpn.service)
if svc_enabled_in_state openvpn; then START_UNITS+=(router-vpn-openvpn.service); fi
if svc_enabled_in_state l2tp; then START_UNITS+=(strongswan-starter.service xl2tpd.service); fi
if svc_enabled_in_state wireguard; then START_UNITS+=(wg-quick@wg0.service); fi

if [ "$FRESH" -eq 1 ]; then
  systemctl enable --now "${START_UNITS[@]}"
else
  systemctl enable "${START_UNITS[@]}" >/dev/null 2>&1 || true
  # 升级模式只重启面板；VPN 守护进程若未运行则启动，已运行的保持在线
  systemctl restart router-vpn.service
  for u in "${START_UNITS[@]}"; do
    if [ "$u" != "router-vpn.service" ]; then
      systemctl start "$u" >/dev/null 2>&1 || true
    fi
  done
fi

if [ -z "$PANEL_PORT" ]; then
  PANEL_PORT="$(state_info_field panel_port)"
fi
if ! [[ "$PANEL_PORT" =~ ^[0-9]+$ ]] || [ "$PANEL_PORT" -lt 1024 ]; then
  # 旧版明文 state 回退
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
for svc in "${START_UNITS[@]}"; do
  state="$(systemctl is-active "$svc" 2>/dev/null || true)"
  printf '  %-38s %s\n' "$svc" "$state"
  if [ "$state" != "active" ]; then
    FAILED=1
  fi
done
if [ "$FRESH" -eq 1 ]; then
  echo "  OpenVPN / L2TP / WireGuard 尚未启用：首次登录后在设置向导中选择启用，届时自动生成密钥与证书"
fi
if [ "$FAILED" -ne 0 ]; then
  echo "存在未处于 active 的服务，请检查 systemctl status / journalctl" >&2
  exit 1
fi

ENTRY_PATH_INFO="$(state_info_field entry_path)"
ENTRY_ENABLED_INFO="$(state_info_field entry_enabled)"
ENTRY_PATH="$(sed -n 's/.*"entry_path"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$STATE" 2>/dev/null | head -n1 || true)"
if [ -n "$ENTRY_PATH_INFO" ]; then
  ENTRY_PATH="$ENTRY_PATH_INFO"
fi
ENTRY_ENABLED=0
if [ "$ENTRY_ENABLED_INFO" = "1" ]; then
  ENTRY_ENABLED=1
elif [ -z "$ENTRY_ENABLED_INFO" ] && grep -q '"entry_enabled"[[:space:]]*:[[:space:]]*true' "$STATE" 2>/dev/null; then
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
  ADMIN_USER_OUT="$(printf '%s\n' "$INIT_OUT" | sed -n 's/^Admin:[[:space:]]*//p' | head -n1 || true)"
  if [ -z "$ADMIN_USER_OUT" ]; then ADMIN_USER_OUT="admin"; fi
  echo "  管理员账号:   ${ADMIN_USER_OUT}"
  if [ -n "$ADMIN_PASSWORD" ]; then
    echo "  管理员密码:   已使用 --admin-password 自定义（首次登录无需强制修改）"
  else
    echo "  初始密码:     ${PANEL_PASSWORD}  （首次登录后向导会要求修改）"
  fi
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
