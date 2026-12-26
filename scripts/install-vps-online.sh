#!/usr/bin/env bash
# RouterVPN GitHub 在线安装脚本（在 VPS 上以 root 运行）。
# 示例：
#   curl -fsSL https://raw.githubusercontent.com/zz3656/router-vpn/main/scripts/install-vps-online.sh | sudo bash
# 脚本会自动识别 VPS 公网 IP 与可用的面板端口，无需手动指定。
# 可选设置 GITHUB_TOKEN 提高 GitHub API 速率限制（公开仓库通常无需设置）。
set -euo pipefail

REPO="${ROUTER_VPN_REPO:-zz3656/router-vpn}"
REF="${ROUTER_VPN_REF:-main}"
ASSET_NAME="${ROUTER_VPN_ASSET:-router-vpn-linux-amd64}"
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
用法: install-vps-online.sh                     # 进入交互菜单：1 安装  2 更新  3 卸载  0 退出
      install-vps-online.sh [--host <公网IP或域名>] [--panel-port <端口>]
                            [--admin-user <用户名>] [--admin-password <密码>] [--entry <安全入口>]
                            [--system-update] [--repo owner/repo] [--ref main]
      install-vps-online.sh --uninstall [--purge]

  （无参数且存在终端时显示交互菜单，选 1 安装或 2 更新时会询问是否先更新系统，
    全新安装还会询问以下可选项，回车即默认值；带参数或非交互环境则直接执行对应动作）

  --host            可选，写入 public_host；默认自动识别本机公网 IPv4
  --panel-port      可选，首次安装面板端口；默认自动判断（8080 可用则 8080，否则随机非常用端口）
  --admin-user      可选，首次安装管理员用户名；默认 admin（2-32 位字母、数字、下划线、点或短横线）
  --admin-password  可选，首次安装管理员密码；默认随机生成（4-64 位，不含空白/引号/反斜杠；自定义后首次登录无需强制改密）
  --entry           可选，首次安装安全入口；默认随机 8 位（6-32 位小写字母或数字，不可为 api/assets）
  --system-update   安装/升级前先更新系统：apt-get update 刷新软件源 + apt-get upgrade 升级已安装软件包（非交互）
  --repo            默认 zz3656/router-vpn
  --ref             默认 main（用于获取安装脚本）
  --asset           默认 router-vpn-linux-amd64（GitHub Release 资产名）
  --uninstall       卸载 RouterVPN（移除服务/程序/VPN 配置/NAT 与 UFW 规则），保留 /var/lib/router-vpn 数据
  --purge           与 --uninstall 一起使用：同时删除 /var/lib/router-vpn 数据（用户、计费、日志、历史）

以上自定义项仅在全新安装（无 state.json）时生效。
可选环境变量 GITHUB_TOKEN（公开仓库通常无需设置，仅用于提高 GitHub API 速率限制）。
脚本会下载最新 GitHub Release 的预编译二进制，并拉取当前 ref 的远程安装脚本执行。
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --host) HOST="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --panel-port) PANEL_PORT="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --admin-user) ADMIN_USER="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --admin-password) ADMIN_PASSWORD="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --entry) ENTRY_PATH="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --repo) REPO="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --ref) REF="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --asset) ASSET_NAME="${2:-}"; HAS_ARGS=1; shift 2 ;;
    --system-update) SYSTEM_UPDATE=1; HAS_ARGS=1; shift ;;
    --uninstall) UNINSTALL=1; HAS_ARGS=1; shift ;;
    --purge) PURGE=1; HAS_ARGS=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage >&2; exit 2 ;;
  esac
done

if [ -n "$HOST" ] && ! [[ "$HOST" =~ ^[A-Za-z0-9.-]+$ ]]; then
  echo "--host 只能是 IPv4 或域名" >&2
  exit 2
fi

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
validate_install_options
if [ "$UNINSTALL" -eq 1 ] && [ "$SYSTEM_UPDATE" -eq 1 ]; then
  echo "--system-update 只能用于安装/升级，不能与 --uninstall 一起使用" >&2
  exit 2
fi

if ! [[ "$REPO" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
  echo "--repo 格式应为 owner/repo" >&2
  exit 2
fi
if [ "$(id -u)" -ne 0 ]; then
  echo "请以 root 运行（sudo -E bash ...）" >&2
  exit 1
fi
for cmd in curl python3; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "缺少命令: $cmd（Ubuntu/Debian 可通过 apt-get install -y curl python3 安装）" >&2
    exit 1
  fi
done

# 交互菜单：无参数运行时显示（用 /dev/tty 读取输入，curl | sudo bash 也能交互）
STATE_FILE="/var/lib/router-vpn/state.json"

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
    cat <<'EOF'

RouterVPN 安装管理
  1) 安装
  2) 更新
  3) 卸载

  0) 退出
EOF
    printf '请选择 [0-3]: '
    IFS= read -r choice </dev/tty || exit 0
    case "$choice" in
      1)
        if [ -f "$STATE_FILE" ]; then
          echo "检测到已有安装，将进入升级模式（保留数据、用户与配置）"
        fi
        return 0
        ;;
      2)
        if [ ! -f "$STATE_FILE" ]; then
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
  if [ "$UNINSTALL" -eq 0 ] && [ ! -f "$STATE_FILE" ]; then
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

TOKEN="${GITHUB_TOKEN:-}"
AUTH=()
if [ -n "$TOKEN" ]; then
  AUTH=(-H "Authorization: Bearer ${TOKEN}")
fi
API="https://api.github.com"

TMP_DIR="$(mktemp -d /tmp/router-vpn-online.XXXXXX)"
cleanup() { rm -rf "$TMP_DIR"; }
trap cleanup EXIT

echo "==> 从 GitHub 获取安装脚本 (${REPO}@${REF})"
if ! curl -fsSL "${AUTH[@]+"${AUTH[@]}"}" -H "Accept: application/vnd.github.raw+json" \
  "${API}/repos/${REPO}/contents/scripts/install-vps-remote.sh?ref=${REF}" \
  -o "${TMP_DIR}/install-vps-remote.sh"; then
  echo "下载安装脚本失败：请检查网络、仓库地址与 GITHUB_TOKEN 权限（私有仓库需要 repo 读取权限）" >&2
  exit 1
fi

if [ "$UNINSTALL" -eq 1 ]; then
  REMOTE_ARGS=(--uninstall)
  if [ "$PURGE" -eq 1 ]; then
    REMOTE_ARGS+=(--purge)
  fi
  echo "==> 执行远程卸载"
  bash "${TMP_DIR}/install-vps-remote.sh" "${REMOTE_ARGS[@]}"
  exit 0
fi
if [ "$PURGE" -eq 1 ]; then
  echo "--purge 只能与 --uninstall 一起使用" >&2
  exit 2
fi

echo "==> 查询最新 GitHub Release 中的 ${ASSET_NAME}"
RELEASE_JSON="${TMP_DIR}/release.json"
if ! curl -fsSL "${AUTH[@]+"${AUTH[@]}"}" -H "Accept: application/vnd.github+json" \
  "${API}/repos/${REPO}/releases/latest" -o "$RELEASE_JSON"; then
  echo "查询最新 Release 失败：仓库尚无 Release 或 GITHUB_TOKEN 权限不足" >&2
  exit 1
fi
ASSET_API_URL="$(ASSET_NAME="$ASSET_NAME" python3 - <<'PY' "$RELEASE_JSON"
import json, os, sys
with open(sys.argv[1], encoding='utf-8') as f:
    release = json.load(f)
name = os.environ.get('ASSET_NAME', '')
for asset in release.get('assets', []):
    if asset.get('name') == name:
        print(asset.get('url', ''))
        break
PY
)"
if [ -z "$ASSET_API_URL" ]; then
  echo "最新 Release 中找不到资产 ${ASSET_NAME}，请先发布带该资产的 Release" >&2
  exit 1
fi

echo "==> 下载最新二进制"
if ! curl -fsSL "${AUTH[@]+"${AUTH[@]}"}" -H "Accept: application/octet-stream" -L \
  "$ASSET_API_URL" -o "${TMP_DIR}/router-vpn"; then
  echo "下载 Release 二进制失败" >&2
  exit 1
fi
if [ "$(head -c 4 "${TMP_DIR}/router-vpn" | od -An -tx1 | tr -d ' \n')" != "7f454c46" ]; then
  echo "下载的文件不是有效的 ELF 二进制" >&2
  exit 1
fi
chmod 0700 "${TMP_DIR}/router-vpn"

REMOTE_ARGS=(--binary "${TMP_DIR}/router-vpn")
if [ -n "$HOST" ]; then
  REMOTE_ARGS+=(--host "$HOST")
fi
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
echo "==> 执行远程安装/升级"
bash "${TMP_DIR}/install-vps-remote.sh" "${REMOTE_ARGS[@]}"
