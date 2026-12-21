#!/bin/sh
# One-time setup: install the root-owned RouterVPN admin helper and allow the
# desktop user to run it without a sudo password for routine deployments.
#
# Run once as root:
#   sudo /home/ceasar/projects/router-vpn/dev/install-admin-helper.sh
set -eu

if [ "$(id -u)" -ne 0 ]; then
	echo "需要 root 权限：sudo $0" >&2
	exit 1
fi

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
SOURCE="$ROOT/dev/router-vpn-admin"
TARGET=/usr/local/sbin/router-vpn-admin
SUDOERS=/etc/sudoers.d/router-vpn-admin
RUN_USER=${SUDO_USER:-}
# When invoked from a root login (or pkexec) SUDO_USER is empty; the machine's
# interactive administrator account is ceasar.
case "$RUN_USER" in
'' | root)
	RUN_USER=ceasar
	;;
esac

if [ ! -f "$SOURCE" ]; then
	echo "missing helper source: $SOURCE" >&2
	exit 1
fi
if ! id "$RUN_USER" >/dev/null 2>&1; then
	echo "user does not exist: $RUN_USER (set SUDO_USER to the desktop user)" >&2
	exit 1
fi

install -d -m 0755 /usr/local/sbin
install -o root -g root -m 0755 "$SOURCE" "$TARGET"

umask 077
cat >"$SUDOERS" <<EOF
# Managed by RouterVPN: passwordless routine deployments for ${RUN_USER}
${RUN_USER} ALL=(root) NOPASSWD: ${TARGET}
EOF
chmod 0440 "$SUDOERS"
if ! visudo -cf "$SUDOERS" >/dev/null; then
	rm -f "$SUDOERS"
	echo "generated sudoers file failed validation; removed" >&2
	exit 1
fi

echo "installed ${TARGET} (root-owned)"
echo "allowed ${RUN_USER} to run it with: sudo -n ${TARGET} <command>"
echo "commands: deploy | restart-panel | restart-l2tp | restart-openvpn | restart-wireguard | reset-password | status"
