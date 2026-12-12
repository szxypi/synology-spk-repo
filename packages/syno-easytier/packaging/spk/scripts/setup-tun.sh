#!/bin/sh
# Optional DSM 7 root helper script for enabling kernel TUN mode (no_tun = false)
# Run once (and optionally on Boot via DSM Task Scheduler as root):
#   /var/packages/SynoEasyTier/target/scripts/setup-tun.sh

set -e

if [ "$(id -u)" -ne 0 ]; then
    echo "ERROR: 请以 root 权限执行（推荐在 DSM 任务计划中选择 root 账号运行）" >&2
    exit 1
fi

# 1. Load tun kernel module if needed
if ! lsmod | grep -q '^tun '; then
    if [ -f /lib/modules/tun.ko ]; then
        insmod /lib/modules/tun.ko
        echo "Loaded /lib/modules/tun.ko"
    else
        modprobe tun 2>/dev/null || echo "WARNING: tun.ko not found"
    fi
fi

# 2. Create /dev/net/tun device node if missing and grant package user access
mkdir -p /dev/net
if [ ! -c /dev/net/tun ]; then
    mknod /dev/net/tun c 10 200
    echo "Created /dev/net/tun"
fi
chmod 0666 /dev/net/tun

# 3. Grant CAP_NET_ADMIN & CAP_NET_RAW to easytier-core binary so non-root SynoEasyTier user can configure TUN & routes
CORE_BIN="/var/packages/SynoEasyTier/target/bin/easytier-core"
SETCAP_BIN=""
for p in /sbin/setcap /usr/sbin/setcap /bin/setcap /usr/bin/setcap; do
    if [ -x "$p" ]; then
        SETCAP_BIN="$p"
        break
    fi
done

if [ -x "$CORE_BIN" ] && [ -n "$SETCAP_BIN" ]; then
    "$SETCAP_BIN" cap_net_admin,cap_net_raw+ep "$CORE_BIN"
    echo "Granted cap_net_admin,cap_net_raw+ep to $CORE_BIN"
else
    echo "WARNING: setcap or $CORE_BIN not found; skipping file capabilities"
fi

echo "SynoEasyTier TUN setup completed."
