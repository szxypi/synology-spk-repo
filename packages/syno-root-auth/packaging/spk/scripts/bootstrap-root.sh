#!/bin/sh
# 一次性 Root 初始化脚本（在 DSM 控制面板 -> 任务计划 中以 root 身份运行一次即可）
# 作用：
#   1. 注册并启动开机自启的 syno-root-authd.service (systemd root 守护进程)
#   2. 创建 /usr/local/bin/syno-root-exec 全局软链，方便所有自研套件调用统一 Root Broker
set -e

if [ "$(id -u)" -ne 0 ]; then
    echo "错误：请使用 root 身份执行本脚本（在 DSM 任务计划中选择 root 用户运行）。" >&2
    exit 1
fi

PKG_BIN="/var/packages/SynoRootAuth/target/bin/syno-root-auth"
if [ ! -x "${PKG_BIN}" ]; then
    echo "错误：未找到套件二进制 ${PKG_BIN}，请先在套件中心安装 SynoRootAuth.spk。" >&2
    exit 1
fi

mkdir -p /var/lib/syno-root-auth
chmod 0700 /var/lib/syno-root-auth

# 安装全局 CLI 软链供所有自研套件直接调用
mkdir -p /usr/local/bin
ln -sf "${PKG_BIN}" /usr/local/bin/syno-root-exec

UNIT_FILE="/etc/systemd/system/syno-root-authd.service"
cat > "${UNIT_FILE}" << 'EOF'
[Unit]
Description=SynoRootAuth Root Authorization Daemon (DSM 7 Privilege, Broker & Script Manager)
After=network-online.target pkg-volume.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/var/packages/SynoRootAuth/target/bin/syno-root-auth daemon -admin-sock /var/run/syno-root-auth/admin.sock -broker-sock /var/run/syno-root-auth/broker.sock -admin-group SynoRootAuth -state /var/lib/syno-root-auth
Restart=always
RestartSec=3
RuntimeDirectory=syno-root-auth
RuntimeDirectoryMode=0755

[Install]
WantedBy=multi-user.target
EOF

chmod 644 "${UNIT_FILE}"
systemctl daemon-reload
systemctl enable syno-root-authd.service
systemctl restart syno-root-authd.service

sleep 1
systemctl status syno-root-authd.service --no-pager || true
ls -la /var/run/syno-root-auth/

if [ -r /var/packages/SynoRootAuth/var/setup.token ]; then
    echo ""
    echo "提示：如直接通过 :9880 端口访问且未登录 DSM，可使用以下一次性初始化令牌设置独立密码："
    echo "  Setup Token: $(cat /var/packages/SynoRootAuth/var/setup.token)"
fi

echo ""
echo "=== SynoRootAuth Root 授权守护进程初始化完成（开机自启已开启） ==="
