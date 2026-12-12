# SynoRootAuth（群晖 DSM 7.x Root 授权中心）

为群晖 DSM 7.x（已针对 DS923+ / DSM 7.4.1 验证适配）开发的统一 Root 授权套件。彻底解决自研或第三方群晖套件因 DSM 7 强制 `run-as: package` 限制而需要反复手工进 SSH / 任务计划提权的痛点。

## 核心能力（综合授权模式）

1. **套件一键原生提权（含升级自动保活）**
   - 自动扫描 `/var/packages/*`，区分官方套件与第三方/自研套件，展示真实图标、运行状态与 `conf/privilege` 权限。
   - 一键备份原始 `conf/privilege`、切换为 `"run-as": "root"` 并重启目标套件生效。
   - **升级自动保活**：后台巡检守护进程定期检测受管套件，若在套件中心覆盖升级后权限被 DSM 重置为 `package`，自动重新写入 root 并重启恢复。
   - **安全撤销**：撤销 Root 时从备份恢复原始 `conf/privilege`，并自动将 `var/tmp/etc` 属主修复回套件用户，防止降权后因 root 属主文件崩溃。

2. **统一 Root Broker 代理（类 Magisk 实时审批 + 策略白名单）**
   - 暴露全局 Unix Socket `/var/run/syno-root-auth/broker.sock` 与全局命令行工具 `/usr/local/bin/syno-root-exec`。
   - 通过 Linux 内核 **`SO_PEERCRED`** + `/proc/<pid>/exe` 验证调用方真实 PID/UID/GID 与所属套件名（不可伪造）。
   - 未配置策略的套件发起提权时，会实时挂起并推送到 Web 面板「实时审批」，管理员可一键选择**单次允许 / 永久允许此命令 / 永久信任套件 / 拒绝 / 永久拉黑**。
   - 内置**全局熔断锁**，一键立即拒绝所有 Broker 提权请求。

3. **套件 Root 脚本与 Linux Capabilities 中心**
   - 自动发现各套件的声明式清单 `target/conf/root-request.json` 与常见提权脚本（如 `SynoDockerUpdater` 的 `setup-root-helper.sh`、`SynoEasyTier` 的 `setup-tun.sh`）。
   - 面板中可完整预览脚本源码与 **SHA-256 哈希**，一键以 root 执行并查看实时输出；开启「开机自启」后会锁定批准时的 SHA-256，若文件被篡改自动拒绝运行。
   - 支持直接给任意套件二进制授予/撤销 `setcap` 能力（如 `cap_net_admin,cap_net_raw+ep`）并在升级后自动补发。

4. **双模式安全鉴权 + 完整安全审计**
   - **DSM 管理员会话无缝登录**：通过 `/usr/syno/synoman/webman/authenticate.cgi` 校验同域名 DSM `id` Cookie 并确认用户属于 `administrators` 组。
   - **独立管理密码**：PBKDF2-HMAC-SHA256 哈希 + HMAC 签名 HttpOnly 会话 Cookie + CSRF 校验 + 登录爆破限流，支持直连 `:9880` 端口访问。
   - 全部操作与提权记录写入 `/var/lib/syno-root-auth/audit.jsonl` 并在面板按分类检索。

## 安装与一次性初始化

1. 在 DSM「套件中心」→「手动安装」上传 `SynoRootAuth-1.0.0-0001-x86_64.spk` 并安装启动。
2. 在 DSM「控制面板」→「任务计划」→「新增」→「触发的任务」→「用户定义的脚本」：
   - 用户账号选择 **root**
   - 任务设置运行命令：
     ```sh
     /var/packages/SynoRootAuth/target/scripts/bootstrap-root.sh
     ```
   - 保存后选中该任务点击**「运行」**一次即可（之后可删除该任务，守护进程已注册为开机自启 `syno-root-authd.service`）。
3. 从 DSM 桌面点击 **Root 授权中心**（或访问 `http://<NAS-IP>:9880`）即可管理所有套件的 Root 授权。

## 开发者接入示例

```bash
# 查询当前套件身份与 Broker 策略状态
/usr/local/bin/syno-root-exec --status

# 申请以 root 执行单条命令（若未预授权，将在 Web 面板弹出实时审批）
/usr/local/bin/syno-root-exec \
  --reason "加载 TUN 内核模块" \
  --timeout 30 --wait 60 \
  -- /sbin/insmod /lib/modules/tun.ko
```

## 构建与测试

```bash
./scripts/build.sh
```

输出产物位于 `dist/SynoRootAuth-1.0.0-0001-x86_64.spk` 与 `dist/syno-root-auth-linux-amd64`。
