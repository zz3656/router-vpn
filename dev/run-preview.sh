#!/bin/sh
# Run an isolated RouterVPN preview instance as the current user.
# Uses dev/state.json (created from dev/state.example.json) and dev/openvpn-status.txt
# (fake credentials, not for production).
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
BIN="${ROUTER_VPN_BIN:-$ROOT/dist/router-vpn}"
if [ ! -x "$BIN" ]; then
	echo "missing $BIN; build it first (see README)" >&2
	exit 1
fi
# dev/state.json is local-only (gitignored); seed it from the tracked example.
if [ ! -f "$ROOT/dev/state.json" ]; then
	cp "$ROOT/dev/state.example.json" "$ROOT/dev/state.json"
	chmod 600 "$ROOT/dev/state.json"
fi
export ROUTER_VPN_STATE="$ROOT/dev/state.json"
export ROUTER_VPN_OPENVPN_STATUS="$ROOT/dev/openvpn-status.txt"
export ROUTER_VPN_PREVIEW=1
export ROUTER_VPN_LISTEN="${ROUTER_VPN_LISTEN:-127.0.0.1:18080}"
exec "$BIN" serve
