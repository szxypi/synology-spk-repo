# SynoDockerUpdater · 群晖 Docker & Compose 智能更新套件

专为群晖 DSM 7.x（x86_64 / DS923+ 等机型）设计的 Docker 容器与 Docker Compose 定时更新管理套件。

## 核心特性

1. **Docker Compose 与独立容器自动分类展示**：
   - 自动按 `com.docker.compose.project` 标签聚合 Compose 项目，并扫描 `/volume3/docker` 等目录发现磁盘上的项目；
   - 非 Compose 管理的单容器独立归类展示；
   - 支持创建**自定义业务分组**（可混合纳入 Compose 项目与独立容器），按组批量设定更新策略或一键检查/更新。
2. **灵活自定义更新时间与频次**：
   - 支持**每天 / 每周指定星期 / 每月指定日期 / 每隔 N 小时 / 5 位 Cron 表达式**；
   - 支持**自动更新**与**仅检查新版本（不重启）**两种模式；
   - 支持三层策略继承：`项目/容器独立策略 > 自定义分组策略 > 全局类型默认策略`；
   - 支持在 Compose 项目内排除特定服务（如数据库），默认跳过固定版本号标签（如 `postgres:14`、`v1.55.0`）。
3. **群晖原生 `synowebapi` 零误报停机**：
   - 重建容器前先调用 `/usr/syno/bin/synowebapi` 执行 `SYNO.Docker.Container method=stop`，彻底消除群晖 Container Manager 的“容器意外停止”误报。
4. **健康校验 + 失败自动回滚 + 旧镜像清理**：
   - Compose 服务更新前打回滚镜像标签；独立容器通过 Docker API 重命名旧容器实现**无损原子回滚**；
   - 更新后自动等待 Healthcheck 或运行稳定性校验，异常立即回滚至旧版本，成功则可选自动清理被替换的旧镜像。
5. **按镜像源配置拉取代理（无需重启 Docker）**：
   - 支持按域名规则路由（如 `docker.io -> http://192.168.50.240:6152`，`ghcr.io / *.aliyuncs.com -> DIRECT`）；
   - 命中代理的镜像由内置 Registry V2 客户端直接经代理下载并导入 Docker，无需修改全局 `dockerd` 配置或重启现有容器。
6. **多通道推送通知 & 登录保护**：
   - 内置 Webhook、Bark、Telegram、企业微信、钉钉推送，支持一键测试；
   - 可选开启面板登录密码保护。

## 构建

```bash
chmod +x scripts/build.sh
./scripts/build.sh
```

产物在 `dist/` 目录：
- `dist/syno-docker-updater-linux-amd64`（静态单二进制，约 7 MB）
- `dist/SynoDockerUpdater-1.0.0-0001-x86_64.spk`（DSM 7.x 套件安装包）

## 部署方式

### 方式一：群晖套件中心安装 `.spk`（推荐）

1. 打开群晖 **套件中心 → 手动安装**，上传 `dist/SynoDockerUpdater-1.0.0-0001-x86_64.spk`。
2. 因 DSM 7 限制第三方套件以低权限用户运行，请在 **控制面板 → 任务计划** 新建一个 **`root`** 用户脚本，运行一次即可永久启用开机自启的本地 Unix Socket Root Helper：
   ```sh
   /var/packages/SynoDockerUpdater/target/scripts/setup-root-helper.sh
   ```
3. 从 DSM 主菜单点击 **Docker 更新中心**，或浏览器打开 `http://<NAS_IP>:9878`。

### 方式二：宿主机单二进制 Direct Root 运行（快速验证 / 极简部署）

将 `syno-docker-updater-linux-amd64` 放到 `/volume3/docker/syno-docker-updater/`，在 DSM **控制面板 → 任务计划** 创建一条 **root** 开机触发任务：

```sh
nohup /volume3/docker/syno-docker-updater/syno-docker-updater serve \
  -addr :9878 \
  -data /volume3/docker/syno-docker-updater/data \
  > /volume3/docker/syno-docker-updater/app.log 2>&1 &
```

Direct Root 模式下无需额外 Helper，直接访问 `http://<NAS_IP>:9878`。
