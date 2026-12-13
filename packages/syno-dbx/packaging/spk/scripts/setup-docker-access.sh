#!/bin/sh
# DSM 7 helper script to grant SynoDBX package user read-only/read-write access to /var/run/docker.sock
# for optional Docker database container discovery.
# Run once (or add to DSM Task Scheduler -> Boot-up Triggered Task as root):
#   sudo /var/packages/SynoDBX/target/scripts/setup-docker-access.sh

set -e

if [ "$(id -u)" -ne 0 ]; then
    echo "ERROR: 请以 root 权限执行（SSH 使用 sudo，或在 DSM 任务计划中选择 root 账号运行）" >&2
    exit 1
fi

SOCK="/var/run/docker.sock"
PKG_USER="SynoDBX"

if [ ! -S "${SOCK}" ]; then
    echo "ERROR: 未找到 ${SOCK}，请确认群晖 Container Manager (Docker) 已安装并启动。" >&2
    exit 1
fi

if command -v setfacl >/dev/null 2>&1; then
    setfacl -m "u:${PKG_USER}:rw" "${SOCK}"
    echo "已通过 ACL 授予用户 ${PKG_USER} 访问 ${SOCK} 的权限。"
elif grep -q '^docker:' /etc/group 2>/dev/null; then
    chgrp docker "${SOCK}"
    chmod 0660 "${SOCK}"
    echo "已调整 ${SOCK} 属组为 docker（0660）。"
else
    chmod 0666 "${SOCK}"
    echo "已设置 ${SOCK} 权限为 0666。"
fi

echo "SynoDBX Docker Socket 授权完成，刷新套件控制台即可识别数据库容器。"
