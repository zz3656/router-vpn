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
TARGET=""
HOST=""
PANEL_PORT=""
UNINSTALL=0
PURGE=0

usage() {
  cat <<'EOF'
用法: scripts/install-vps.sh <root@VPS_IP> [--host 公网IP或域名] [--panel-port 端口] [--binary 路径]
      scripts/install-vps.sh <root@VPS_IP> --uninstall [--purge]

  --host        写入 public_host；默认取 SSH 目标中的主机部分（如 root@1.2.3.4 -> 1.2.3.4）
  --panel-port  首次安装面板端口（1024-65535，默认 8080）
  --binary      指定 router-vpn 二进制；默认使用 dist/router-vpn，不存在时自动构建
  --uninstall   卸载 RouterVPN（停止并移除服务/程序/VPN 配置/NAT 与 UFW 规则），保留 /var/lib/router-vpn 数据
  --purge       与 --uninstall 一起使用：同时删除 /var/lib/router-vpn 数据（用户、计费、日志、历史）

环境变量:
  SSH_OPTS     追加给 ssh 的选项，例如 "-b 172.16.0.2 -o StrictHostKeyChecking=accept-new"
  SSH_BIN      指定 ssh 可执行文件（默认 ssh）

说明:
  - 需要能够以 root 通过 SSH 登录目标 VPS（密钥或密码交互均可）
  - 首次安装会执行 init 并启用全部服务；已有 state.json 时自动进入升级模式
  - 远程脚本仅替换二进制并重启面板，不重启已运行的 VPN 进程
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --host) HOST="${2:-}"; shift 2 ;;
    --panel-port) PANEL_PORT="${2:-}"; shift 2 ;;
    --binary) BINARY="${2:-}"; shift 2 ;;
    --uninstall) UNINSTALL=1; shift ;;
    --purge) PURGE=1; shift ;;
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
if [ -n "$PANEL_PORT" ]; then
  if ! [[ "$PANEL_PORT" =~ ^[0-9]+$ ]] || [ "$PANEL_PORT" -lt 1024 ] || [ "$PANEL_PORT" -gt 65535 ]; then
    echo "--panel-port 需为 1024-65535 之间的整数" >&2
    exit 2
  fi
fi
if [ ! -f "$REMOTE_SCRIPT" ]; then
  echo "缺少远程脚本: $REMOTE_SCRIPT" >&2
  exit 1
fi

if [ "$UNINSTALL" -eq 0 ] && [ ! -x "$BINARY" ]; then
  echo "==> 未找到 dist/router-vpn，自动构建 Linux amd64 二进制"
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
  (cd "$ROOT" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 "$GO" build -trimpath -ldflags '-s -w' -o "$BINARY" .)
fi

if [ "$UNINSTALL" -eq 0 ] && [ "$PURGE" -eq 1 ]; then
  echo "--purge 只能与 --uninstall 一起使用" >&2
  exit 2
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
