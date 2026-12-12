#!/bin/sh
# 卸载时如需清理 root helper systemd 服务，可以 root 身份运行本脚本
set -e
if [ "$(id -u)" -ne 0 ]; then
    echo "请使用 root 身份执行。" >&2
    exit 1
fi
systemctl stop syno-docker-updater-helper.service 2>/dev/null || true
systemctl disable syno-docker-updater-helper.service 2>/dev/null || true
rm -f /etc/systemd/system/syno-docker-updater-helper.service
rm -rf /var/run/syno-docker-updater
systemctl daemon-reload
echo "已移除 syno-docker-updater-helper.service"
