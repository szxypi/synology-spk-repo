#!/bin/sh
# 卸载清理脚本：移除 syno-root-authd systemd 服务与 syno-root-exec 软链（需以 root 运行）
set -e

if [ "$(id -u)" -ne 0 ]; then
    echo "错误：请使用 root 身份执行本脚本。" >&2
    exit 1
fi

UNIT_FILE="/etc/systemd/system/syno-root-authd.service"
systemctl stop syno-root-authd.service 2>/dev/null || true
systemctl disable syno-root-authd.service 2>/dev/null || true
rm -f "${UNIT_FILE}"
rm -f /usr/local/bin/syno-root-exec
systemctl daemon-reload
rm -rf /var/run/syno-root-auth

echo "=== SynoRootAuth Root 守护进程已卸载（/var/lib/syno-root-auth 历史策略与备份已保留，如需彻底删除请手动清理） ==="
