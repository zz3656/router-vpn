#!/usr/bin/env bash
# 本地一键部署到 VPS：构建 Linux 二进制、上传并调用远程安装脚本。
# 示例:
#   ./scripts/install-vps.sh root@1.2.3.4
#   ./scripts/install-vps.sh root@1.2.3.4 --host vpn.example.com --panel-port 28473
#   SSH_OPTS="-b 172.16.0.2 -o StrictHostKeyChecking=accept-new" ./scripts/install-vps.sh root@1.2.3.4
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REMOTE_SCRIPT="$ROOT/scripts/install-vps-remote.sh"
BINARY="$ROOT/dist/router-vpn"
BINARY_EXPLICIT=0
TARGET=""
HOST=""
PANEL_PORT=""
ADMIN_USER=""
ADMIN_PASSWORD=""
ENTRY_PATH=""
UNINSTALL=0
PURGE=0
SYSTEM_UPDATE=0
HAS_ARGS=0

usage() {
  cat <<'EOF'
用法: scripts/install-vps.sh <root@VPS_IP>                              # 交互菜单：1 安装  2 更新  3 卸载  0 退出
      scripts/install-vps.sh <root@VPS_IP> [--host 公网IP或域名] [--panel-port 端口] [--binary 路径]
                            [--admin-user 用户名] [--admin-password 密码] [--entry 安全入口]
                            [--system-update]
      scripts/install-vps.sh <root@VPS_IP> --uninstall [--purge]

  （不给动作参数且存在终端时显示交互菜单；带参数或无终端时直接执行对应动作）

  --host            写入 public_host；默认取 SSH 目标中的主机部分（如 root@1.2.3.4 -> 1.2.3.4）
  --panel-port      首次安装面板端口（1024-65535，回车/不传=自动：8080 可用则 8080，否则随机非常用端口）
  --binary          指定 router-vpn 二进制；默认使用 dist/router-vpn，不存在时自动构建
  --admin-user      首次安装管理员用户名；默认 admin（2-32 位字母、数字、下划线、点或短横线）
  --admin-password  首次安装管理员密码；默认随机生成（4-64 位，不含空白/引号/反斜杠；自定义后首次登录无需强制改密）
  --entry           首次安装安全入口；默认随机 8 位（6-32 位小写字母或数字，不可为 api/assets）
  --system-update   安装/升级前先更新系统：apt-get update 刷新软件源 + apt-get upgrade 升级已安装软件包（非交互）
  --uninstall       卸载 RouterVPN（停止并移除服务/程序/VPN 配置/NAT 与 UFW 规则），保留 /var/lib/router-vpn 数据
  --purge           与 --uninstall 一起使用：同时删除 /var/lib/router-vpn 数据（用户、计费、日志、历史）

  以上自定义项仅在全新安装（无 state.json）时生效。

环境变量:
  SSH_OPTS     追加给 ssh 的选项，例如 "-b 172.16.0.2 -o StrictHostKeyChecking=accept-new"
  SSH_BIN      指定 ssh 可执行文件（默认 ssh）

说明:
  - 需要能够以 root 通过 SSH 登录目标 VPS（密钥或密码交互均可）
  - 首次安装会执行 init 并启用全部服务；已有 state.json 时自动进入升级模式
  - 远程脚本仅替换二进制并重启面板，不重启已运行的 VPN 进程
EOF
}

# 校验首次安装可自定义项（命令行参数与交互输入共用）
validate_install_options() {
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
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --host) HOST="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --panel-port) PANEL_PORT="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --admin-user) ADMIN_USER="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --admin-password) ADMIN_PASSWORD="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --entry) ENTRY_PATH="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --binary) BINARY="${2:-}"; BINARY_EXPLICIT=1; HAS_ARGS=1; shift 2 ;;
    --system-update) SYSTEM_UPDATE=1; HAS_ARGS=1; shift ;;
    --uninstall) UNINSTALL=1; HAS_ARGS=1; shift ;;
    --purge) PURGE=1; HAS_ARGS=1; shift ;;
    -h|--help) usage; exit 0 ;;
    -*) echo "未知参数: $1" >&2; usage >&2; exit 2 ;;
    *)
      if [ -n "$TARGET" ]; then echo "只能指定一个 SSH 目标" >&2; exit 2; fi
      TARGET="$1"; shift ;;
  esac
done

if [ -z "$TARGET" ]; then
  echo "缺少 SSH 目标，例如 root@1.2.3.4" >&2
  usage >&2
  exit 2
fi
if [ -z "$HOST" ]; then
  HOST="${TARGET#*@}"
fi
if ! [[ "$HOST" =~ ^[A-Za-z0-9.-]+$ ]]; then
  echo "HOST 只能是 IPv4 或域名: $HOST" >&2
  exit 2
fi
validate_install_options
if [ "$UNINSTALL" -eq 1 ] && [ "$SYSTEM_UPDATE" -eq 1 ]; then
  echo "--system-update 只能用于安装/升级，不能与 --uninstall 一起使用" >&2
  exit 2
fi
if [ ! -f "$REMOTE_SCRIPT" ]; then
  echo "缺少远程脚本: $REMOTE_SCRIPT" >&2
  exit 1
fi

SSH_CMD=("${SSH_BIN:-ssh}")
if [ -n "${SSH_OPTS:-}" ]; then
  # shellcheck disable=SC2206
  SSH_EXTRA=(${SSH_OPTS})
  SSH_CMD+=("${SSH_EXTRA[@]}")
fi

cleanup() {
  "${SSH_CMD[@]}" "$TARGET" 'rm -rf /tmp/router-vpn-install' >/dev/null 2>&1 || true
}
trap cleanup EXIT

# 交互菜单：无动作参数且存在终端时显示
remote_has_state() {
  "${SSH_CMD[@]}" "$TARGET" 'test -f /var/lib/router-vpn/state.json' >/dev/null 2>&1
}

menu_uninstall() {
  local choice
  while true; do
    cat <<'EOF'

卸载
  1) 卸载项目（保留数据与证书，之后可重新安装沿用）
  2) 卸载项目 + 数据（同时删除用户、计费、日志、历史）

  0) 返回上一级
EOF
    printf '请选择 [0-2]: '
    IFS= read -r choice </dev/tty || return 1
    case "$choice" in
      1) UNINSTALL=1; PURGE=0; return 0 ;;
      2) UNINSTALL=1; PURGE=1; return 0 ;;
      0) return 1 ;;
      *) echo "无效选择: $choice" ;;
    esac
  done
}

interactive_menu() {
  local choice
  while true; do
    printf '\nRouterVPN 安装管理（%s）\n  1) 安装\n  2) 更新\n  3) 卸载\n\n  0) 退出\n' "$TARGET"
    printf '请选择 [0-3]: '
    IFS= read -r choice </dev/tty || exit 0
    case "$choice" in
      1)
        if remote_has_state; then
          echo "检测到已有安装，将进入升级模式（保留数据、用户与配置）"
        fi
        return 0
        ;;
      2)
        if ! remote_has_state; then
          echo "尚未安装 RouterVPN，请先选择 1 安装。"
          continue
        fi
        return 0
        ;;
      3)
        if menu_uninstall; then
          return 0
        fi
        ;;
      0|q|Q)
        echo "已退出。"
        exit 0
        ;;
      *) echo "无效选择: $choice" ;;
    esac
  done
}

prompt_install_options() {
  local v
  echo
  echo "首次安装选项（直接回车使用默认值）"
  printf '  面板端口 [回车=自动（8080 可用则 8080，否则随机）]: '
  IFS= read -r v </dev/tty || v=""
  PANEL_PORT="$(printf '%s' "$v" | tr -d '[:space:]')"
  printf '  管理员用户名 [回车=admin]: '
  IFS= read -r v </dev/tty || v=""
  ADMIN_USER="$(printf '%s' "$v" | tr -d '[:space:]')"
  printf '  管理员密码 [回车=随机生成]: '
  IFS= read -r v </dev/tty || v=""
  ADMIN_PASSWORD="$v"
  if [ -z "$(printf '%s' "$ADMIN_PASSWORD" | tr -d '[:space:]')" ]; then
    ADMIN_PASSWORD=""
  fi
  printf '  安全入口 [回车=随机 8 位]: '
  IFS= read -r v </dev/tty || v=""
  ENTRY_PATH="$(printf '%s' "$v" | tr -d '[:space:]' | tr 'A-Z' 'a-z')"
  echo
}

prompt_system_update() {
  local v
  printf '\n  是否先更新系统（apt update 刷新软件源 + apt upgrade 升级已装软件）? [y/N]: '
  IFS= read -r v </dev/tty || v=""
  case "$(printf '%s' "$v" | tr 'A-Z' 'a-z' | tr -d '[:space:]')" in
    y|yes) SYSTEM_UPDATE=1 ;;
    *) SYSTEM_UPDATE=0 ;;
  esac
}

HAS_TTY=0
if ( : </dev/tty ) 2>/dev/null; then
  HAS_TTY=1
fi

if [ "$HAS_ARGS" -eq 0 ] && [ "$HAS_TTY" -eq 1 ]; then
  interactive_menu
  if [ "$UNINSTALL" -eq 0 ] && ! remote_has_state; then
    prompt_install_options
    validate_install_options
  fi
  if [ "$UNINSTALL" -eq 0 ]; then
    prompt_system_update
  fi
  if [ "${ROUTER_VPN_DRY_RUN:-0}" = "1" ]; then
    DRY_PW="auto"
    if [ -n "$ADMIN_PASSWORD" ]; then DRY_PW="set"; fi
    echo "[dry-run] UNINSTALL=${UNINSTALL} PURGE=${PURGE} SYSTEM_UPDATE=${SYSTEM_UPDATE} PANEL_PORT=${PANEL_PORT:-auto} ADMIN_USER=${ADMIN_USER:-auto} ADMIN_PASSWORD=${DRY_PW} ENTRY_PATH=${ENTRY_PATH:-auto}"
    exit 0
  fi
fi

NEED_BUILD=0
if [ "$UNINSTALL" -eq 0 ] && [ "$BINARY_EXPLICIT" -eq 0 ]; then
  if [ ! -x "$BINARY" ]; then
    NEED_BUILD=1
    echo "==> 未找到 dist/router-vpn，自动构建 Linux amd64 二进制"
  else
    # 默认的 dist/router-vpn 可能来自旧代码：任一 Go 源文件 / go.mod / web 资源比它新就重建
    NEWER="$(find "$ROOT" \( -path "$ROOT/.git" -o -path "$ROOT/.toolchain" -o -path "$ROOT/dist" -o -path "$ROOT/dev" -o -path "$ROOT/docs" \) -prune -o \
      -type f \( -name '*.go' -o -name 'go.mod' -o -path "$ROOT/web/*" \) -newer "$BINARY" -print 2>/dev/null | head -n1 || true)"
    if [ -n "$NEWER" ]; then
      NEED_BUILD=1
      echo "==> 源码比 dist/router-vpn 新，重新构建 Linux amd64 二进制"
    fi
  fi
fi
if [ "$NEED_BUILD" -eq 1 ]; then
  GO=""
  if [ -x "$ROOT/.toolchain/go/bin/go" ]; then
    GO="$ROOT/.toolchain/go/bin/go"
  elif command -v go >/dev/null 2>&1; then
    GO="$(command -v go)"
  fi
  if [ -z "$GO" ]; then
    echo "找不到 go 工具链，请先安装 Go 或通过 --binary 指定现成二进制" >&2
    exit 1
  fi
  mkdir -p "$(dirname "$BINARY")"
  (cd "$ROOT" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 "$GO" build -trimpath -ldflags '-s -w' -o "$BINARY" ./cmd/router-vpn)
fi

if [ "$UNINSTALL" -eq 0 ] && [ "$PURGE" -eq 1 ]; then
  echo "--purge 只能与 --uninstall 一起使用" >&2
  exit 2
fi

echo "==> 上传安装文件到 $TARGET"
"${SSH_CMD[@]}" "$TARGET" 'mkdir -p /tmp/router-vpn-install && chmod 700 /tmp/router-vpn-install'
if [ "$UNINSTALL" -eq 0 ]; then
  "${SSH_CMD[@]}" "$TARGET" 'cat > /tmp/router-vpn-install/router-vpn && chmod 700 /tmp/router-vpn-install/router-vpn' < "$BINARY"
fi
"${SSH_CMD[@]}" "$TARGET" 'cat > /tmp/router-vpn-install/install-vps-remote.sh && chmod 700 /tmp/router-vpn-install/install-vps-remote.sh' < "$REMOTE_SCRIPT"

if [ "$UNINSTALL" -eq 1 ]; then
  REMOTE_ARGS=(--uninstall)
  if [ "$PURGE" -eq 1 ]; then
    REMOTE_ARGS+=(--purge)
  fi
else
  REMOTE_ARGS=(--host "$HOST" --binary /tmp/router-vpn-install/router-vpn)
  if [ -n "$PANEL_PORT" ]; then
    REMOTE_ARGS+=(--panel-port "$PANEL_PORT")
  fi
  if [ -n "$ADMIN_USER" ]; then
    REMOTE_ARGS+=(--admin-user "$ADMIN_USER")
  fi
  if [ -n "$ADMIN_PASSWORD" ]; then
    REMOTE_ARGS+=(--admin-password "$ADMIN_PASSWORD")
  fi
  if [ -n "$ENTRY_PATH" ]; then
    REMOTE_ARGS+=(--entry "$ENTRY_PATH")
  fi
  if [ "$SYSTEM_UPDATE" -eq 1 ]; then
    REMOTE_ARGS+=(--system-update)
  fi
fi
REMOTE_CMD="bash /tmp/router-vpn-install/install-vps-remote.sh"
for arg in "${REMOTE_ARGS[@]}"; do
  REMOTE_CMD+=" $(printf '%q' "$arg")"
done

if [ "$UNINSTALL" -eq 1 ]; then
  echo "==> 在 $TARGET 执行卸载"
else
  echo "==> 在 $TARGET 执行安装"
fi
"${SSH_CMD[@]}" "$TARGET" "$REMOTE_CMD"
