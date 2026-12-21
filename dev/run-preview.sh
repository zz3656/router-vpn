#!/bin/sh
# Run an isolated RouterVPN preview instance as the current user.
# Uses dev/state.json and dev/openvpn-status.txt (fake credentials, not for production).
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
BIN="${ROUTER_VPN_BIN:-$ROOT/dist/router-vpn}"
if [ ! -x "$BIN" ]; then
	echo "missing $BIN; build it first (see README)" >&2
	exit 1
fi
export ROUTER_VPN_STATE="$ROOT/dev/state.json"
export ROUTER_VPN_OPENVPN_STATUS="$ROOT/dev/openvpn-status.txt"
export ROUTER_VPN_PREVIEW=1
export ROUTER_VPN_LISTEN="${ROUTER_VPN_LISTEN:-127.0.0.1:18080}"
exec "$BIN" serve
