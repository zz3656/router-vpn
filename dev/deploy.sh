#!/bin/sh
# Deploy the freshly built panel binary from this project to /opt/router-vpn
# and restart ONLY the panel service. Must run as root:
#   sudo ./dev/deploy.sh      (or from the desktop: pkexec ./dev/deploy.sh)
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
SRC="$ROOT/dist/router-vpn"
DST=/opt/router-vpn/router-vpn

if [ "$(id -u)" -ne 0 ]; then
	echo "需要 root 权限：请运行 sudo ./dev/deploy.sh 或 pkexec ./dev/deploy.sh" >&2
	exit 1
fi
if [ ! -x "$SRC" ]; then
	echo "缺少构建产物 $SRC，请先在项目目录运行 README 中的构建命令" >&2
	exit 1
fi

install -d -m 0755 /opt/router-vpn
install -m 0755 "$SRC" "$DST.new"
mv -f "$DST.new" "$DST"   # atomically replaces the old binary

systemctl daemon-reload
systemctl restart router-vpn.service
sleep 1
systemctl is-active --quiet router-vpn.service

echo "deployed: $(sha256sum "$DST" | awk '{print $1}')  $DST"
echo "expected: $(sha256sum "$SRC" | awk '{print $1}')  $SRC"
