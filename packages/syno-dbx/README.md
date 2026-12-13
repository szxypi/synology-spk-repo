# SynoDBX — 群晖 DSM 7.x DBX 数据库管理套件

专为群晖 DSM 7.x（同时支持 **x86_64** 与 **ARMv8** 机型）打造的原生 `.spk` 数据库管理套件，基于开源项目 **[t8y2/dbx](https://github.com/t8y2/dbx)**（内置官方 **DBX v0.6.80** 全静态 `dbx-web-bin` 二进制，零 glibc / Docker 依赖），严格遵循群晖 DSM 7 套件开发规范（`run-as: package` 最小权限、`systemd-unit`、`port-config`、安装/卸载向导 `WIZARD_UIFILES`）。

## 主要特性

- **开箱即用，支持 100+ 数据库**：内置官方 `dbx-web-bin` 静态二进制与完整前端资源，支持 MySQL、MariaDB、PostgreSQL、SQLite、Redis、MongoDB、DuckDB、ClickHouse、SQL Server、Oracle、Elasticsearch、达梦、人大金仓、Kafka、RabbitMQ、Nacos 等。
- **双模式架构（直连 / 单端口反代二选一）**：
  - **直连模式（默认）**：套件控制台 `:9885` + DBX 工作台 `:4224`，零代理开销；
  - **单端口反代模式（`/dbx/`）**：可在安装向导或控制台一键切换，控制台自动反向代理 `/dbx/` 全部 HTTP / SSE / WebSocket 流量，适合群晖反向代理仅暴露单一 HTTPS 域名的场景。
- **进程组级生命周期托管**：Linux 下采用 `Setpgid` + `Pdeathsig` + `-pgid` 优雅退出，杜绝 DBX 停止/重启后遗留子进程（如 JDBC Agent 或 SSH Tunnel）；支持 HTTP `/api/ping` 探针延迟、RSS 内存与 FD 监控及异常退避自启。
- **NAS 与 Docker 数据库自动发现**：扫描本机可达局域网/组网 IP 与常见数据库端口，可选识别 Container Manager 数据库容器（兼容 `host` 与 `bridge` 模式），支持 DSM 共享文件夹路径读写权限在线检测。
- **一致性快照备份与原子级恢复**：
  - 导出 `.tar.gz` 时自动短暂静默 DBX（约 1 秒）以刷盘 SQLite WAL，连同加密密钥一并打包，保证数据 100% 一致；
  - 支持网页上传 `.tar.gz` 备份进行安全校验（防 ZipSlip 路径穿越）与原子替换回滚恢复，并可直接管理 `DBX_BACKUP_ROOT` 内的单库备份文件。
- **企业级访问安全**：支持群晖 DSM 账号与 2FA OTP 登录认证、跨站 Origin/Referer CSRF 防护、MCP Bearer Token 一键生成与客户端配置导出。

## 本地构建

```bash
chmod +x scripts/build.sh
./scripts/build.sh
```

构建脚本会自动下载并校验官方 DBX `v0.6.80`（`x64` 与 `arm64`）静态包与图标、执行 `go vet` 与单元测试、交叉编译 `syno-dbx` 并生成 SPK 产物到 `dist/`：
- `dist/SynoDBX-0.6.80-0002-x86_64.spk`（Intel/AMD 群晖机型）
- `dist/SynoDBX-0.6.80-0002-armv8.spk`（Realtek/ARMv8 群晖机型）
- `dist/SHA256SUMS.txt`

## 群晖安装与使用

1. 打开 DSM **套件中心** → **手动安装** → 上传对应架构的 `.spk` 文件（或 SSH 执行 `sudo synopkg install SynoDBX-0.6.80-0002-x86_64.spk`）。
2. 在安装向导中配置 DBX 端口（默认 `4224`）、是否启用单端口反代模式及可选初始密码。
3. 点击套件中心 **打开** 进入 SynoDBX 套件控制台（`http://<NAS-IP>:9885`），再点击 **打开 DBX 工作台** 即可开始管理数据库。
4. （可选）如需在控制台识别 Container Manager 中的 Docker 数据库容器，请通过 SSH 执行一次授权脚本：
   ```bash
   sudo /var/packages/SynoDBX/target/scripts/setup-docker-access.sh
   ```
