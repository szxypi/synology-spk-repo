#!/usr/bin/env python3
"""
Generate Synology DSM 7.x Package Source metadata (site/packages.json),
extracted package icons (site/icons/*.png), and web catalog (site/index.html)
directly from built .spk files.
"""

import hashlib
import html
import json
import os
import sys
import tarfile
from datetime import datetime, timezone

OWNER = os.environ.get("SPK_REPO_OWNER", "szxypi")
REPO = os.environ.get("SPK_REPO_NAME", "synology-spk-repo")
PAGES_BASE = f"https://{OWNER}.github.io/{REPO}"
GH_REPO_URL = f"https://github.com/{OWNER}/{REPO}"

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
SITE_DIR = os.path.join(ROOT, "site")
ICONS_DIR = os.path.join(SITE_DIR, "icons")

# Registry mapping package name -> release tag & changelog
PACKAGE_META = {
    "SynoDBX": {
        "slug": "syno-dbx",
        "tag": "syno-dbx-v0.6.80",
        "changelog": "v0.6.80-0002: 基于 t8y2/dbx v0.6.80 静态二进制构建（支持 x86_64 与 ARMv8），支持 100+ 数据库、单端口反代模式 (/dbx)、SQLite WAL 一致性快照导出与原子恢复、NAS/Docker 数据库发现及 Web MCP Server。",
        "category": "数据库与开发",
    },
    "SynoDockerUpdater": {
        "slug": "syno-docker-updater",
        "tag": "syno-docker-updater-v1.0.2",
        "changelog": "v1.0.2: 支持 Compose/独立容器分组定时更新、群晖 synowebapi 原生停机零误报、健康检查失败自动回滚、按镜像源代理拉取与多通道通知。",
        "category": "运维与容器",
    },
    "SynoEasyTier": {
        "slug": "syno-easytier",
        "tag": "syno-easytier-v1.0.1",
        "changelog": "v1.0.1: 内置 EasyTier v2.7.2；兼容 v2.7.2 的 StunInfo 与 StatMetric 字符串/null JSON 字段，修复监控面板 rpc_reachable 异常与流量统计解析；新建实例模板改用 enable_ipv6 = true。",
        "category": "网络与组网",
    },
    "SynoRootAuth": {
        "slug": "syno-root-auth",
        "tag": "syno-root-auth-v1.0.1",
        "changelog": "v1.0.1: 群晖桌面原生内嵌窗口 + synocgid 会话无缝鉴权；支持套件一键原生提权与升级自动保活、类 Magisk 实时 Root Broker 审批、Root 脚本 SHA-256 防篡改开机执行及 setcap 能力管理。",
        "category": "系统与安全",
    },
    "SynoDockerPortal": {
        "slug": "syno-docker-portal",
        "tag": "syno-docker-portal-v1.2.0",
        "changelog": "v1.2.0: 自动发现全部 Docker 应用并内嵌 93+ 真实品牌图标；支持 5 套主题（默认 Sonoma 液态玻璃）、DSM 反向代理 HTTPS 域名自动发现、外网 DSM 2FA / 群晖 SSO OIDC 强制登录与局域网免登、Subs Check 自动密钥代理、拖拽排序、右键快捷菜单、端口延迟探测与配置导入导出。",
        "category": "运维与容器",
    },
    "SynoPVEBackup": {
        "slug": "syno-pve-backup",
        "tag": "syno-pve-backup-v1.0.0",
        "changelog": "v1.0.0-0001: 专为群晖 DSM 7.x 打造的自研 Proxmox VE 无代理虚拟机备份与恢复套件（支持 x86_64 与 ARMv8）。支持多 PVE 节点管理、QEMU/LXC 自动发现、零 PVE 临时空间 SSH 流式 vzdump（zstd/gzip/lzo）、PVE 宿主机配置打包（含 /etc/pve/nodes）、定时计划与自动保留清理、SHA256 校验、实时日志、一键流式恢复及群晖 DSM 2FA 登录认证。",
        "category": "备份与运维",
    },
}


def parse_info(raw_text: str) -> dict:
    res = {}
    for line in raw_text.splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        k = k.strip()
        v = v.strip()
        if len(v) >= 2 and v[0] == v[-1] and v[0] in ('"', "'"):
            v = v[1:-1]
        res[k] = v
    return res


def extract_spk_entry(spk_path: str) -> dict:
    with open(spk_path, "rb") as f:
        blob = f.read()
    size = len(blob)
    md5_hex = hashlib.md5(blob).hexdigest()
    sha256_hex = hashlib.sha256(blob).hexdigest()
    filename = os.path.basename(spk_path)

    with tarfile.open(spk_path, "r") as tf:
        info = parse_info(tf.extractfile("INFO").read().decode("utf-8", errors="replace"))
        pkg_name = info["package"]
        os.makedirs(ICONS_DIR, exist_ok=True)
        icon72_rel = None
        icon256_rel = None
        for member_name, out_suffix in [
            ("PACKAGE_ICON.PNG", "72"),
            ("PACKAGE_ICON_256.PNG", "256"),
        ]:
            try:
                icon_bytes = tf.extractfile(member_name).read()
                out_name = f"{pkg_name}_{out_suffix}.png"
                with open(os.path.join(ICONS_DIR, out_name), "wb") as out_f:
                    out_f.write(icon_bytes)
                if out_suffix == "72":
                    icon72_rel = f"icons/{out_name}"
                else:
                    icon256_rel = f"icons/{out_name}"
            except KeyError:
                pass

    meta = PACKAGE_META.get(pkg_name, {})
    tag = meta.get("tag", f"{pkg_name.lower()}-v{info['version'].split('-')[0]}")
    download_url = f"{GH_REPO_URL}/releases/download/{tag}/{filename}"

    archs = [a for a in info.get("arch", "noarch").split() if a]
    thumb_72 = f"{PAGES_BASE}/{icon72_rel}" if icon72_rel else ""
    thumb_256 = f"{PAGES_BASE}/{icon256_rel}" if icon256_rel else thumb_72

    return {
        "package": pkg_name,
        "version": info["version"],
        "dname": info.get("displayname", pkg_name),
        "desc": info.get("description", ""),
        "link": download_url,
        "md5": md5_hex,
        "sha256": sha256_hex,
        "size": size,
        "thumbnail": [u for u in [thumb_72, thumb_256] if u],
        "thumbnail_retina": [u for u in [thumb_256, thumb_256] if u],
        "snapshot": [],
        "qinst": False,
        "qstart": False,
        "qupgrade": False,
        "startable": "yes",
        "depsers": None,
        "deppkgs": None,
        "conflictpkgs": None,
        "maintainer": info.get("maintainer", OWNER),
        "maintainer_url": f"https://github.com/{OWNER}",
        "distributor": OWNER,
        "distributor_url": GH_REPO_URL,
        "changelog": meta.get("changelog", f"Release {info['version']}"),
        "beta": False,
        # Extra metadata used by dynamic CF/Vercel functions & web catalog (stripped before DSM output)
        "_archs": archs,
        "_os_min_ver": info.get("os_min_ver", "7.0-40000"),
        "_icon_rel": icon256_rel or icon72_rel or "",
        "_slug": meta.get("slug", pkg_name.lower()),
        "_tag": tag,
        "_filename": filename,
        "_category": meta.get("category", "实用工具"),
    }


def render_html(entries: list) -> str:
    now = datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M UTC")
    cards = []
    for e in entries:
        size_mb = e["size"] / (1024 * 1024)
        archs = e.get("_archs", [])
        arch_label = "ARMv8 (rtd1296 / rtd1619b)" if "armv8" in archs else "x86_64 / r1000"
        cards.append(f"""
        <article class="card">
          <div class="card-head">
            <img class="icon" src="./{html.escape(e['_icon_rel'])}" alt="{html.escape(e['dname'])}" />
            <div class="title-wrap">
              <div class="title-row">
                <h3>{html.escape(e['dname'])}</h3>
                <span class="badge">v{html.escape(e['version'])}</span>
              </div>
              <div class="meta">
                <code>{html.escape(e['package'])}</code> · {html.escape(e['_category'])} · DSM 7.0+ · {arch_label} · {size_mb:.2f} MB
              </div>
            </div>
          </div>
          <p class="desc">{html.escape(e['desc'])}</p>
          <div class="changelog"><strong>更新说明：</strong>{html.escape(e['changelog'])}</div>
          <div class="hashes">
            <div><span>MD5:</span> <code>{e['md5']}</code></div>
            <div><span>SHA-256:</span> <code>{e['sha256'][:24]}...</code></div>
          </div>
          <div class="actions">
            <a class="btn btn-primary" href="{html.escape(e['link'])}">⬇ 下载 .spk 安装包</a>
            <a class="btn btn-outline" href="{GH_REPO_URL}/tree/main/packages/{html.escape(e['_slug'])}" target="_blank" rel="noopener">查看源码</a>
            <a class="btn btn-ghost" href="{GH_REPO_URL}/releases/tag/{html.escape(e['_tag'])}" target="_blank" rel="noopener">Release</a>
          </div>
        </article>""")

    return f"""<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>{OWNER} 群晖 DSM 7.x 套件源 · Synology SPK Repository</title>
  <style>
    :root {{
      --bg: #f1f5f9; --surface: #ffffff; --border: #e2e8f0; --text: #0f172a;
      --muted: #64748b; --primary: #0f766e; --primary-dark: #115e59; --accent: #2563eb;
    }}
    * {{ box-sizing: border-box; }}
    body {{ margin: 0; font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif; background: var(--bg); color: var(--text); line-height: 1.6; }}
    .hero {{ background: linear-gradient(135deg, #0f172a 0%, #0f766e 55%, #1d4ed8 100%); color: #fff; padding: 42px 20px 48px; }}
    .wrap {{ max-width: 1080px; margin: 0 auto; }}
    .hero h1 {{ margin: 0 0 8px; font-size: 28px; }}
    .hero p {{ margin: 0; opacity: 0.9; font-size: 15px; }}
    .feed-box {{
      margin-top: 22px; background: rgba(15, 23, 42, 0.45); border: 1px solid rgba(255,255,255,0.22);
      border-radius: 12px; padding: 14px 16px; backdrop-filter: blur(8px);
    }}
    .feed-label {{ font-size: 12.5px; opacity: 0.85; margin-bottom: 6px; }}
    .feed-row {{ display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }}
    .feed-url {{
      flex: 1; min-width: 240px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
      background: rgba(0,0,0,0.35); color: #e2e8f0; padding: 8px 12px; border-radius: 8px; font-size: 13.5px; word-break: break-all;
    }}
    .main {{ padding: 28px 20px 60px; }}
    .notice {{ background: #fffbeb; border: 1px solid #fcd34d; color: #92400e; border-radius: 12px; padding: 14px 16px; margin-bottom: 22px; font-size: 13.5px; }}
    .notice code {{ background: rgba(0,0,0,0.06); padding: 1px 5px; border-radius: 4px; }}
    .grid {{ display: grid; grid-template-columns: repeat(auto-fit, minmax(320px, 1fr)); gap: 18px; }}
    .card {{ background: var(--surface); border: 1px solid var(--border); border-radius: 14px; padding: 20px; box-shadow: 0 2px 10px rgba(15,23,42,0.05); display: flex; flex-direction: column; gap: 12px; }}
    .card-head {{ display: flex; gap: 14px; align-items: flex-start; }}
    .icon {{ width: 58px; height: 58px; border-radius: 14px; flex-shrink: 0; border: 1px solid var(--border); }}
    .title-wrap {{ flex: 1; min-width: 0; }}
    .title-row {{ display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }}
    .title-row h3 {{ margin: 0; font-size: 16.5px; }}
    .badge {{ background: #ecfdf5; color: #047857; border: 1px solid #a7f3d0; font-size: 12px; font-weight: 600; padding: 1px 8px; border-radius: 999px; }}
    .meta {{ color: var(--muted); font-size: 12.5px; margin-top: 4px; }}
    .desc {{ margin: 0; font-size: 13.5px; color: #334155; }}
    .changelog {{ background: #f8fafc; border-left: 3px solid var(--primary); padding: 8px 10px; border-radius: 6px; font-size: 12.5px; color: #334155; }}
    .hashes {{ font-size: 12px; color: var(--muted); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; display: flex; flex-direction: column; gap: 2px; }}
    .hashes span {{ font-family: sans-serif; font-weight: 600; }}
    .actions {{ margin-top: auto; padding-top: 8px; display: flex; gap: 8px; flex-wrap: wrap; }}
    .btn {{ display: inline-flex; align-items: center; justify-content: center; padding: 7px 13px; border-radius: 8px; font-size: 13px; font-weight: 500; text-decoration: none; cursor: pointer; border: 1px solid transparent; }}
    .btn-primary {{ background: var(--primary); color: #fff; }}
    .btn-primary:hover {{ background: var(--primary-dark); }}
    .btn-light {{ background: #fff; color: #0f172a; }}
    .btn-outline {{ background: #fff; color: var(--text); border-color: var(--border); }}
    .btn-outline:hover {{ background: #f8fafc; }}
    .btn-ghost {{ background: transparent; color: var(--muted); }}
    .btn-ghost:hover {{ background: #e2e8f0; color: var(--text); }}
    footer {{ text-align: center; color: var(--muted); font-size: 12.5px; padding: 10px 20px 36px; }}
    footer a {{ color: var(--accent); text-decoration: none; }}
  </style>
</head>
<body>
  <header class="hero">
    <div class="wrap">
      <h1>{OWNER} 群晖 DSM 7.x 套件源</h1>
      <p>自研群晖 DSM 7.x 套件仓库与套件中心源（x86_64 / AMD Ryzen R1000 / DS923+ 等主流机型）</p>
      <div class="feed-box">
        <div class="feed-label">DSM 套件中心 → 设置 → 套件来源 → 新增，粘贴当前套件源地址：</div>
        <div class="feed-row">
          <div class="feed-url" id="feed-url"></div>
          <button class="btn btn-light" id="btn-copy">复制套件源地址</button>
          <a class="btn btn-outline" href="./packages.json" style="background:rgba(255,255,255,0.12);color:#fff;border-color:rgba(255,255,255,0.3)">查看 packages.json</a>
        </div>
      </div>
    </div>
  </header>

  <main class="main">
    <div class="wrap">
      <div class="notice" id="gh-pages-notice" style="display:none">
        <strong>提示：</strong>你当前访问的是 GitHub Pages 静态镜像（仅支持浏览器预览与手动下载 <code>.spk</code>）。由于群晖 DSM 7 套件中心固定使用 HTTP <code>POST</code> 请求套件源，而 GitHub Pages 拒绝 POST，请在 Cloudflare Pages 或 Vercel 关联本仓库 <code>{OWNER}/{REPO}</code> 后使用生成的 HTTPS 域名作为群晖套件源地址。
      </div>
      <div class="grid">
        {"".join(cards)}
      </div>
    </div>
  </main>

  <footer>
    共收录 {len(entries)} 个自研套件 · 最近更新：{now} ·
    <a href="{GH_REPO_URL}" target="_blank" rel="noopener">GitHub 仓库</a>
  </footer>

  <script>
    const originUrl = window.location.origin + window.location.pathname.replace(/index\\.html$/, '');
    document.getElementById('feed-url').textContent = originUrl;
    if (window.location.hostname.endsWith('github.io')) {{
      document.getElementById('gh-pages-notice').style.display = 'block';
    }}
    document.getElementById('btn-copy').onclick = async () => {{
      await navigator.clipboard.writeText(originUrl).catch(() => {{}});
      const btn = document.getElementById('btn-copy');
      btn.textContent = '已复制 ✓';
      setTimeout(() => btn.textContent = '复制套件源地址', 2000);
    }};
  </script>
</body>
</html>
"""


def main():
    spk_paths = sys.argv[1:]
    if not spk_paths:
        print("Usage: generate_repo.py <pkg1.spk> [pkg2.spk ...]", file=sys.stderr)
        sys.exit(1)

    os.makedirs(SITE_DIR, exist_ok=True)
    entries = [extract_spk_entry(p) for p in spk_paths]
    entries.sort(key=lambda x: x["package"])

    # 1. Write full catalog (with _archs for CF/Vercel dynamic filtering + clean DSM fields)
    catalog_path = os.path.join(SITE_DIR, "packages.json")
    with open(catalog_path, "w", encoding="utf-8") as f:
        json.dump({"packages": entries}, f, ensure_ascii=False, indent=2)
        f.write("\n")

    # 2. Write static HTML showcase page
    html_path = os.path.join(SITE_DIR, "index.html")
    with open(html_path, "w", encoding="utf-8") as f:
        f.write(render_html(entries))

    print(f"Generated {catalog_path} and {html_path} with {len(entries)} packages:")
    for e in entries:
        print(f"  - {e['package']} v{e['version']} ({e['size']} bytes, md5={e['md5']})")


if __name__ == "__main__":
    main()
