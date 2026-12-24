#!/bin/sh
# Reset the RouterVPN panel administrator password and restart ONLY the panel.
# Usage: sudo ./dev/reset-password.sh [new-password]
# With no argument a random 16-character password is generated and printed.
set -eu

STATE="${ROUTER_VPN_STATE:-/var/lib/router-vpn/state.json}"
if [ "$(id -u)" -ne 0 ]; then
	echo "需要 root 权限：sudo $0 [new-password]" >&2
	exit 1
fi
if [ ! -f "$STATE" ]; then
	echo "找不到状态文件：$STATE" >&2
	exit 1
fi

GENERATED=0
if [ "$#" -ge 1 ]; then
	PW=$1
else
	PW=$(openssl rand -base64 24 | tr -d '/+=\n' | cut -c1-16)
	GENERATED=1
fi

python3 - "$STATE" "$PW" <<'PY'
import hashlib, json, os, secrets, sys, tempfile

path, pw = sys.argv[1], sys.argv[2]
if not (4 <= len(pw) <= 64) or any(
    c.isspace() or c in "\"'\\" or ord(c) < 32 or ord(c) == 127 for c in pw
):
    print("密码需要 4-64 位，且不能包含空白、引号、反斜杠或控制字符", file=sys.stderr)
    sys.exit(2)

with open(path, encoding="utf-8") as f:
    state = json.load(f)
state["admin_user"] = "admin"
salt = secrets.token_bytes(16)
state["admin_password_hash"] = "sha256$" + salt.hex() + "$" + hashlib.sha256(salt + pw.encode("utf-8")).hexdigest()
state.pop("admin_password", None)
state["initial_password"] = False

directory = os.path.dirname(path) or "."
fd, tmp = tempfile.mkstemp(prefix=".state.", dir=directory)
try:
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(state, f, indent=2, ensure_ascii=False)
        f.write("\n")
        f.flush()
        os.fsync(f.fileno())
    os.chmod(tmp, 0o600)
    os.replace(tmp, path)
except BaseException:
    try:
        os.unlink(tmp)
    except OSError:
        pass
    raise
PY

systemctl restart router-vpn.service
for _ in 1 2 3 4 5; do
	systemctl is-active --quiet router-vpn.service && break
	sleep 1
done
systemctl is-active --quiet router-vpn.service

echo "管理员账号：admin"
echo "新密码：$PW"
if [ "$GENERATED" = 1 ]; then
	echo "（随机生成，登录后请在“设置”页修改）"
fi
