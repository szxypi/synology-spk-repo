#!/bin/sh
# Remove file capabilities granted by setup-tun.sh (run as root)
set -e

if [ "$(id -u)" -ne 0 ]; then
    echo "ERROR: 请以 root 权限执行" >&2
    exit 1
fi

CORE_BIN="/var/packages/SynoEasyTier/target/bin/easytier-core"
for p in /sbin/setcap /usr/sbin/setcap /bin/setcap /usr/bin/setcap; do
    if [ -x "$p" ] && [ -x "$CORE_BIN" ]; then
        "$p" -r "$CORE_BIN" 2>/dev/null || true
        echo "Removed capabilities from $CORE_BIN"
        break
    fi
done
