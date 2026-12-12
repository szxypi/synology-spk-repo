#!/bin/sh
# 一次性 root 初始化脚本（在 DSM 控制面板 -> 任务计划 中以 root 身份运行一次即可）
# 作用：注册并启动 syno-docker-updater-helper systemd 服务，以最小权限 Unix Socket 桥接 docker.sock 与 synowebapi。
set -e

if [ "$(id -u)" -ne 0 ]; then
    echo "错误：请使用 root 身份执行本脚本（例如在 DSM 任务计划中选择 root 用户运行）。" >&2
    exit 1
fi

PKG_BIN="/var/packages/SynoDockerUpdater/target/bin/syno-docker-updater"
if [ ! -x "${PKG_BIN}" ]; then
    echo "错误：未找到套件二进制 ${PKG_BIN}，请先在套件中心安装 SynoDockerUpdater.spk。" >&2
    exit 1
fi

UNIT_FILE="/etc/systemd/system/syno-docker-updater-helper.service"
cat > "${UNIT_FILE}" << 'EOF'
[Unit]
Description=SynoDockerUpdater Root Helper (Docker & synowebapi Unix Socket Bridge)
After=network-online.target pkgctl-ContainerManager.service

[Service]
Type=simple
ExecStart=/var/packages/SynoDockerUpdater/target/bin/syno-docker-updater helper -sock /var/run/syno-docker-updater/helper.sock -group SynoDockerUpdater
Restart=always
RestartSec=3
RuntimeDirectory=syno-docker-updater
RuntimeDirectoryMode=0755

[Install]
WantedBy=multi-user.target
EOF

chmod 644 "${UNIT_FILE}"
systemctl daemon-reload
systemctl enable syno-docker-updater-helper.service
systemctl restart syno-docker-updater-helper.service

sleep 1
systemctl status syno-docker-updater-helper.service --no-pager || true
ls -la /var/run/syno-docker-updater/helper.sock
echo "=== SynoDockerUpdater Root Helper 初始化完成（开机自启已开启） ==="
