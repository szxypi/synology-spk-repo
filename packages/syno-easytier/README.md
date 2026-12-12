# SynoEasyTier — 群晖 DSM 7.x EasyTier 管理与监控套件

专为群晖 DSM 7.x（x86_64 / DS923+ 等机型）设计的原生 `.spk` 套件，遵循群晖 DSM 7 最小权限模型（`run-as: package`）与 systemd 生命周期规范，内置官方 **EasyTier v2.6.4**（`easytier-core` + `easytier-cli`），提供开箱即用的 Web 管理与实时监控面板（默认端口 `9879`）。

## 主要特性

- **DSM 7 原生套件体验**：套件中心一键安装/启停、桌面快捷图标、开机自动拉起启用了自启的 EasyTier 实例、数据与配置持久化在 `/var/packages/SynoEasyTier/var`（升级不丢失）。
- **多实例进程托管**：支持管理多个独立 EasyTier 实例，异常退出自动退避重启，套件停止时优雅关闭所有子进程。
- **实时监控与可视化**：
  - 实时吞吐速率（RX / TX / Relay 中继转发 B/s）与 SVG 趋势曲线；
  - 交互式 SVG 组网拓扑图（区分 P2P 直连与 Relay 中继及实时延迟）；
  - 完整 `peer` / `route` / `proxy` / `vpn-portal` / `peer-center` / `acl` 视图；
  - 原生 Prometheus 指标代理端点 `/api/instances/<id>/prometheus`。
- **安全配置管理**：
  - 完整 `config.toml` 在线编辑 + 常用参数快捷模板生成 + `.toml` 文件导入；
  - 保存前强制调用 `easytier-core --check-config` 校验，避免错误配置导致服务中断；
  - 每次修改自动留存历史备份，支持一键回滚。
- **运行时 RPC 工具（无需重启）**：动态增删 Connector / Mapped Listener / Port Forward、实时调整日志级别、按需执行 STUN NAT 类型探测。
- **零特权默认运行 + 可选 TUN 模式**：
  - 默认以 `no_tun = true` 在非 root 套件用户下安全运行（支持中继节点、smoltcp 子网代理、SOCKS5、端口转发等）；
  - 如需虚拟网卡（`no_tun = false`），可在「系统与 TUN」页面查看检测状态，并通过 DSM 任务计划（root）运行内置 `/var/packages/SynoEasyTier/target/scripts/setup-tun.sh` 一键启用 `/dev/net/tun` 与 `cap_net_admin`。

## 本地构建

```bash
chmod +x scripts/build.sh
./scripts/build.sh
```

产物输出在 `dist/`：
- `dist/syno-easytier-linux-amd64`
- `dist/SynoEasyTier-1.0.0-0001-x86_64.spk`
- `dist/SHA256SUMS.txt`

## 群晖安装与访问

1. 打开 DSM **套件中心** → **手动安装** → 上传 `SynoEasyTier-1.0.0-0001-x86_64.spk`（或通过 SSH 执行 `sudo synopkg install SynoEasyTier-1.0.0-0001-x86_64.spk`）。
2. 安装后点击套件中心「打开」或访问 `http://<NAS-IP>:9879`。
3. 在「实例配置」中编辑或导入 `config.toml`，点击「校验并保存重启」即可运行。
