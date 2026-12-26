# SynoPVEBackup — 群晖 DSM 7.x Proxmox VE 虚拟机备份套件

专为群晖 DSM 7.x（同时支持 **x86_64** 与 **ARMv8** 机型）打造的原生 `.spk` Proxmox VE 无代理虚拟机备份与恢复套件，零外部 Go 依赖、零 Docker 依赖，严格遵循 DSM 7 最小权限规范（`run-as: package`）。

## 为什么需要这个套件

标准 DSM 群晖 NAS（如 DS923+）上的 **Active Backup for Business (ABB 3.2.3)** 仅开放 VMware vSphere 与 Microsoft Hyper-V 的无代理虚拟机备份（虽然安装包内部共用 APM 的部分代码库，但平台标识锁定为 `ABB`，官方仅在 ActiveProtect 专用 DP 系列硬件设备的 APM 2.0 上开放 Proxmox VE）。本套件通过 PVE API / SSH 流式 `vzdump --stdout` 在普通群晖上实现完整的无代理 VM/LXC 备份与恢复。

## 主要功能

- **多 PVE 节点管理**：支持 PVE REST API Token（可选）与 SSH 免密双通道，连接测试与版本检测。
- **自动发现 VM / LXC**：实时列出 QEMU 虚拟机与 LXC 容器、状态、配置与历史备份次数。
- **零 PVE 临时空间流式备份**：通过 SSH 流式执行 `vzdump --stdout`（支持 `snapshot` / `suspend` / `stop` 与 `zstd` / `gzip` / `lzo`），原子 `.part` 写入并实时计算 `SHA256`。
- **可选宿主机配置备份**：一键打包 GRUB、网络、sysctl、`qemu-server` / `lxc` 等 PVE 宿主机配置。
- **定时计划与自动保留清理**：支持每天 / 每周 / 每隔 N 小时自动执行，按每台 VM 最近 N 份自动清理过期归档。
- **校验、下载与一键流式恢复**：支持 `SHA256` 重新校验、日志查看、归档下载以及流式恢复至原/新 VMID（`zstd -d -c | qmrestore -` / `pct restore`）。
- **企业级访问安全**：支持 DSM 账号与 2FA OTP 登录认证、局域网免登可选、跨站 CSRF 防护、API Token 脱敏展示及 `0600` 私钥保护。
- **CLI 模式**：内置 `backup-now` / `list-backups` 子命令，便于命令行脚本或临时一次性备份。

## 本地构建

```bash
chmod +x scripts/build.sh
./scripts/build.sh
```

产物位于 `dist/`：
- `SynoPVEBackup-1.0.0-0001-x86_64.spk`（Intel/AMD 群晖机型，含 DS923+ `r1000`）
- `SynoPVEBackup-1.0.0-0001-armv8.spk`（ARMv8 群晖机型）
- `SHA256SUMS.txt`

## 群晖安装与使用

1. 打开 DSM **套件中心** → **手动安装** → 上传对应架构的 `.spk`（或 SSH 执行 `sudo synopkg install SynoPVEBackup-1.0.0-0001-x86_64.spk`）。
2. 在安装向导中配置可选备份目录（如使用共享文件夹 `/volume2/backup/pve`，请在「控制面板 → 共享文件夹 → 权限」授予套件用户 `SynoPVEBackup` 读写权限）、保留份数与登录认证策略。
3. 打开 **PVE 虚拟机备份** 控制台（`http://<NAS-IP>:9886`），在「设置与密钥」中复制套件专用 SSH 公钥并追加到 PVE 的 `/root/.ssh/authorized_keys`。
4. 在「PVE 节点」添加 PVE 主机（如 `192.168.50.254`）并点击「测试」，随后即可在「虚拟机与容器」立即备份或创建「定时计划」。
