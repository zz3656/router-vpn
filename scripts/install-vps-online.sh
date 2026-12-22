#!/usr/bin/env bash
# RouterVPN GitHub 在线安装脚本（在 VPS 上以 root 运行）。
# 示例（私有仓库需要设置具有 repo 读取权限的 GITHUB_TOKEN）：
#   export GITHUB_TOKEN=...
#   curl -fsSL -H "Authorization: Bearer $GITHUB_TOKEN" \
#     -H "Accept: application/vnd.github.raw+json" \
#     "https://api.github.com/repos/zz3656/router-vpn/contents/scripts/install-vps-online.sh?ref=main" \
#     | sudo -E bash -s -- --host VPS_IP
set -euo pipefail

REPO="${ROUTER_VPN_REPO:-zz3656/router-vpn}"
REF="${ROUTER_VPN_REF:-main}"
ASSET_NAME="${ROUTER_VPN_ASSET:-router-vpn-linux-amd64}"
HOST=""
PANEL_PORT=""

usage() {
  cat <<'EOF'
用法: install-vps-online.sh --host <公网IP或域名> [--panel-port <端口>] [--repo owner/repo] [--ref main]

  --host        必填，写入 public_host
  --panel-port  可选，首次安装面板端口（1024-65535，默认 8080）
  --repo        默认 zz3656/router-vpn
  --ref         默认 main（用于获取安装脚本）
  --asset       默认 router-vpn-linux-amd64（GitHub Release 资产名）

需要 GITHUB_TOKEN 环境变量（私有仓库需 repo 读取权限；仓库公开后可省略）。
脚本会下载最新 GitHub Release 的预编译二进制，并拉取当前 ref 的远程安装脚本执行。
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --host) HOST="${2:-}"; shift 2 ;;
    --panel-port) PANEL_PORT="${2:-}"; shift 2 ;;
    --repo) REPO="${2:-}"; shift 2 ;;
    --ref) REF="${2:-}"; shift 2 ;;
    --asset) ASSET_NAME="${2:-}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage >&2; exit 2 ;;
  esac
done

if [ -z "$HOST" ]; then
  echo "--host 必填" >&2
  usage >&2
  exit 2
fi
if ! [[ "$HOST" =~ ^[A-Za-z0-9.-]+$ ]]; then
  echo "--host 只能是 IPv4 或域名" >&2
  exit 2
fi
if [ -n "$PANEL_PORT" ]; then
  if ! [[ "$PANEL_PORT" =~ ^[0-9]+$ ]] || [ "$PANEL_PORT" -lt 1024 ] || [ "$PANEL_PORT" -gt 65535 ]; then
    echo "--panel-port 需为 1024-65535 之间的整数" >&2
    exit 2
  fi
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
if ! curl -fsSL "${AUTH[@]}" -H "Accept: application/vnd.github.raw+json" \
  "${API}/repos/${REPO}/contents/scripts/install-vps-remote.sh?ref=${REF}" \
  -o "${TMP_DIR}/install-vps-remote.sh"; then
  echo "下载安装脚本失败：请检查网络、仓库地址与 GITHUB_TOKEN 权限（私有仓库需要 repo 读取权限）" >&2
  exit 1
fi

echo "==> 查询最新 GitHub Release 中的 ${ASSET_NAME}"
RELEASE_JSON="${TMP_DIR}/release.json"
if ! curl -fsSL "${AUTH[@]}" -H "Accept: application/vnd.github+json" \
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
if ! curl -fsSL "${AUTH[@]}" -H "Accept: application/octet-stream" -L \
  "$ASSET_API_URL" -o "${TMP_DIR}/router-vpn"; then
  echo "下载 Release 二进制失败" >&2
  exit 1
fi
if [ "$(head -c 4 "${TMP_DIR}/router-vpn" | od -An -tx1 | tr -d ' \n')" != "7f454c46" ]; then
  echo "下载的文件不是有效的 ELF 二进制" >&2
  exit 1
fi
chmod 0700 "${TMP_DIR}/router-vpn"

REMOTE_ARGS=(--host "$HOST" --binary "${TMP_DIR}/router-vpn")
if [ -n "$PANEL_PORT" ]; then
  REMOTE_ARGS+=(--panel-port "$PANEL_PORT")
fi
echo "==> 执行远程安装/升级"
bash "${TMP_DIR}/install-vps-remote.sh" "${REMOTE_ARGS[@]}"
