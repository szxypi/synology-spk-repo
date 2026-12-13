# SynoDockerPortal — 群晖 DSM 7.x Docker 应用门户套件

专为群晖 DSM 7.x（x86_64）设计的原生 `.spk` 门户套件，自动发现本机部署的所有 Docker 容器，以 **App 图标网格** 形式展示在门户上，**点击直接在新标签页打开应用**（默认端口 `19880`）。

## 主要特性

- **自动发现所有 Docker 应用**：直接通过只读 Docker Engine API 发现所有容器（运行中与已停止），自动去重 IPv4/IPv6 端口映射，并智能识别 60+ 常见 NAS 自托管应用（Jellyfin、Emby、Plex、Immich、MT Photos、qBittorrent、AList、Vaultwarden、Home Assistant、Open WebUI、Portainer、Lucky、AdGuard Home 等）的名称、分类、品牌矢量图标与 `host` 网络默认端口。
- **点击直达，新标签页打开**：自动根据当前浏览器访问域名/IP 拼接应用地址（局域网 IP、DDNS、EasyTier/Tailscale 组网访问均可无缝直达），点击图标立即在新标签页打开。
- **高度可定制**：
  - 悬停点击 `✎` 可自定义任意容器的显示名称、端口/协议/路径或完整 URL、分类、图标（内置图标库 / Emoji / 图片 URL / 本地上传）、置顶与隐藏；
  - 支持读取容器 Labels（`syno.portal.*` 及兼容 `homepage.*`）；
  - 支持手动添加非 Docker 外部应用（如 DSM 管理页、路由器后台等）；
  - 支持 **App 图标网格** 与 **详细信息卡片** 双视图、实时搜索（`/` 或 `⌘K`）、分类筛选与浅色/深色主题切换。
- **DSM 7 最小权限模型**：遵循 `run-as: package` 规范，数据持久化在 `/var/packages/SynoDockerPortal/var`（升级不丢失）。

## 本地构建

```bash
chmod +x scripts/build.sh
./scripts/build.sh
```

构建产物位于 `dist/`：
- `dist/syno-docker-portal-linux-amd64`
- `dist/SynoDockerPortal-1.0.0-0002-x86_64.spk`
- `dist/SHA256SUMS.txt`

## 群晖安装与 Docker 授权

1. 打开 DSM **套件中心** → **手动安装** → 上传 `SynoDockerPortal-1.0.0-0002-x86_64.spk`。
2. 首次打开门户（`http://<NAS-IP>:19880`）时，因 DSM 7 套件以非 root 用户运行，需授权访问 `/var/run/docker.sock`（二选一）：
   - **方式 A（推荐，一次性授权）**：在 SSH 执行（或加入 DSM「控制面板 → 任务计划 → 触发的任务（开机 / root）」以保证重启后生效）：
     ```bash
     sudo /var/packages/SynoDockerPortal/target/scripts/setup-docker-access.sh
     ```
   - **方式 B（免 root）**：在门户右上角「设置」中将 Docker 接口地址改为你的 `docker-socket-proxy` 或 TCP 地址（如 `http://127.0.0.1:2375`）。
3. 刷新页面即可看到所有 Docker 应用图标，点击直接在新标签页打开！
