#!/bin/sh
# DSM 7 helper script to grant SynoDockerPortal package user read/write access to /var/run/docker.sock
# Run once (and optionally configure as a Boot-up Triggered Task as root in DSM Task Scheduler):
#   sudo /var/packages/SynoDockerPortal/target/scripts/setup-docker-access.sh

set -e

if [ "$(id -u)" -ne 0 ]; then
    echo "ERROR: 请以 root 权限执行（SSH 使用 sudo，或在 DSM 任务计划中选择 root 账号运行）" >&2
    exit 1
fi

SOCK="/var/run/docker.sock"
PKG_USER="SynoDockerPortal"

if [ ! -S "${SOCK}" ]; then
    echo "ERROR: 未找到 ${SOCK}，请确认群晖 Container Manager (Docker) 已安装并启动。" >&2
    exit 1
fi

if command -v setfacl >/dev/null 2>&1; then
    setfacl -m "u:${PKG_USER}:rw" "${SOCK}"
    echo "已通过 ACL 授予用户 ${PKG_USER} 访问 ${SOCK} 的权限。"
elif grep -q '^docker:' /etc/group 2>/dev/null && command -v synogroup >/dev/null 2>&1; then
    chgrp docker "${SOCK}"
    chmod 0660 "${SOCK}"
    echo "已调整 ${SOCK} 属组为 docker（0660）。"
else
    chmod 0666 "${SOCK}"
    echo "已设置 ${SOCK} 权限为 0666。"
fi

echo "SynoDockerPortal Docker Socket 授权完成，刷新门户页面即可看到所有容器。"
