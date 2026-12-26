# szxypi 群晖 DSM 7.x 套件仓库与套件源 (`synology-spk-repo`)

汇总并发布自研群晖 DSM 7.x（x86_64 / AMD Ryzen R1000 / DS923+ 等）套件，同时内置 **Cloudflare Pages Functions**、**Vercel Serverless** 与 **GitHub Pages** 三套部署方案，支持直接在群晖「套件中心 → 套件来源」添加并一键安装与升级。

## 收录套件

| 套件 | 版本 | 说明 | 源码目录 |
| --- | --- | --- | --- |
| **Root 授权中心 (SynoRootAuth)** | `1.0.1-0001` | 群晖桌面内嵌窗口、套件一键原生提权与升级自动保活、类 Magisk `SO_PEERCRED` 实时 Root Broker 审批、Root 脚本 SHA-256 防篡改开机执行、`setcap` 能力管理与安全审计 | [packages/syno-root-auth](packages/syno-root-auth) |
| **Docker 更新中心 (SynoDockerUpdater)** | `1.0.2-0001` | Docker 容器与 Compose 智能分组定时更新、`synowebapi` 原生停机零误报、健康校验与失败自动回滚、按镜像源代理拉取及多通道通知 | [packages/syno-docker-updater](packages/syno-docker-updater) |
| **EasyTier 管理中心 (SynoEasyTier)** | `1.0.1-0002` | 内置 EasyTier v2.7.2，兼容 v2.7.2 监控 JSON 字段解析，支持多实例托管与开机自启、实时流量与拓扑监控、可视化/TOML 配置编辑、STUN 诊断与 DSM 7 TUN 向导 | [packages/syno-easytier](packages/syno-easytier) |
| **Docker 应用门户 (SynoDockerPortal)** | `1.2.0-0001` | 自动发现本机全部 Docker 应用，内嵌 93+ 真实品牌图标与 5 套风格主题，支持 DSM 反代域名自动发现、外网 DSM 2FA / 群晖 SSO OIDC 登录保护、Subs Check 自动密钥代理、拖拽排序、右键菜单与实时延迟探测 | [packages/syno-docker-portal](packages/syno-docker-portal) |
| **PVE 虚拟机备份中心 (SynoPVEBackup)** | `1.0.0-0001` | 原生无代理 Proxmox VE 虚拟机备份与恢复套件（支持 x86_64 与 ARMv8），SSH 流式 `vzdump --stdout` 零 PVE 临时空间占用、宿主机配置打包、定时计划与自动清理、SHA256 校验、实时日志及一键流式恢复 | [packages/syno-pve-backup](packages/syno-pve-backup) |

- **群晖 DSM 7 套件源正式地址（Cloudflare Worker，已绑定自定义域名，国内直连 & 支持 `POST`）**：`https://spk.szxylee.cc/`
- Cloudflare Workers 备用地址：`https://synology-spk-repo.szxypi7285.workers.dev/`
- GitHub Pages 展示与直链下载页：`https://szxypi.github.io/synology-spk-repo/`
- 所有 `.spk` 安装包均托管在 [GitHub Releases](https://github.com/szxypi/synology-spk-repo/releases)，Worker 会自动从 `packages.json` 拉取最新清单（3 分钟边缘缓存）并代理 `/icons/*` 与 `/download/*` 加速群晖安装。

## 一键部署为群晖 HTTPS 套件源（支持 DSM 7 `POST` 请求）

> **为什么需要 Cloudflare Pages 或 Vercel？**
> 群晖 DSM 7 套件中心请求套件源时固定使用 HTTP **`POST`**（携带 `arch`、`major`、`build` 等表单参数），而纯静态 GitHub Pages 对 `POST` 会返回 `405 Method Not Allowed`。本仓库已内置零配置函数，关联 Cloudflare Pages 或 Vercel 后即可自动处理群晖 `POST` 请求并按机型架构动态筛选套件，**每次向 GitHub 推送新版本会自动重新部署**。

### 方式 A：Cloudflare Pages（推荐，永久免费）
1. 登录 [Cloudflare Dashboard](https://dash.cloudflare.com/) → **Workers & Pages** → **Create** → **Pages** → **Connect to Git**。
2. 选择仓库 `szxypi/synology-spk-repo`，配置如下（已配合 `wrangler.toml` 与 `functions/`）：
   - Production branch：`main`
   - Build command：留空
   - Build output directory：`site`
3. 点击 **Save and Deploy**，部署完成后会获得 `https://synology-spk-repo.pages.dev`（也可绑定自己的自定义域名）。

### 方式 B：Vercel（零配置一键导入）
1. 登录 [Vercel](https://vercel.com/new) → 导入 Git 仓库 `szxypi/synology-spk-repo`。
2. 无需修改任何配置（仓库根目录已内置 `vercel.json` 与 `api/spk.js`），直接点击 **Deploy**。
3. 部署完成后获得 `https://<your-project>.vercel.app`。

## 在群晖 DSM 7 中添加套件源

1. 打开 DSM **套件中心 → 设置 → 常规**，将信任层级设为 **「任何发行者」**（自研未签名套件需此选项）。
2. 切换到 **「套件来源」** 标签页 → 点击 **「新增」**：
   - 名称：`szxypi 自研套件源`
   - 位置：`https://spk.szxylee.cc/`
3. 点击确定后，回到套件中心左侧 **「社群」** 分类即可看到全部 4 个套件，直接点击安装或更新。

## 后续新增或升级套件流程

```bash
# 1. 进入对应套件目录构建新版本 .spk
cd packages/<package-slug>
./scripts/build.sh

# 2. 发布新的 GitHub Release 并上传 .spk
gh release create <package-slug>-v<semver> packages/<package-slug>/dist/*.spk --title "<Name> v<semver>"

# 3. 更新套件源索引 site/packages.json、图标与 site/index.html
python3 scripts/generate_repo.py \
  packages/syno-docker-updater/dist/SynoDockerUpdater-*.spk \
  packages/syno-easytier/dist/SynoEasyTier-*.spk \
  packages/syno-root-auth/dist/SynoRootAuth-*.spk

# 4. 提交并推送，GitHub Pages / Cloudflare Pages / Vercel 自动更新
git add . && git commit -m "chore: update package source" && git push
```
