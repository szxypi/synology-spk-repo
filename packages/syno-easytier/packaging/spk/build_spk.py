#!/usr/bin/env python3
"""Build a DSM 7.x x86_64/r1000 SPK package for SynoEasyTier with pure Python (no external deps)."""

import base64
import hashlib
import io
import math
import os
import struct
import sys
import tarfile
import time
import zlib

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
SPK_SRC = os.path.join(ROOT, "packaging", "spk")
DIST = os.path.join(ROOT, "dist")
BIN_PATH = os.path.join(DIST, "syno-easytier-linux-amd64")

EASYTIER_VERSION = "2.6.4"
ET_DIR = os.path.join(ROOT, "third_party", f"easytier-v{EASYTIER_VERSION}", "easytier-linux-x86_64")
ET_CORE_PATH = os.path.join(ET_DIR, "easytier-core")
ET_CLI_PATH = os.path.join(ET_DIR, "easytier-cli")

PKG_NAME = "SynoEasyTier"
PKG_VERSION = "1.0.0-0001"
SPK_ARCH = (
    "apollolake avoton braswell broadwell broadwellnk broadwellnkv2 "
    "broadwellntbap bromolow cedarview denverton epyc7002 geminilake "
    "geminilakenk grantley kvmx64 purley r1000 r1000nk v1000 v1000nk x86 x86_64"
)


def dist_point_to_segment(px: float, py: float, x1: float, y1: float, x2: float, y2: float) -> float:
    dx, dy = x2 - x1, y2 - y1
    l2 = dx * dx + dy * dy
    if l2 == 0:
        return math.hypot(px - x1, py - y1)
    t = max(0.0, min(1.0, ((px - x1) * dx + (py - y1) * dy) / l2))
    return math.hypot(px - (x1 + t * dx), py - (y1 + t * dy))


def make_png(size: int) -> bytes:
    """Generate a crisp rounded-square teal->indigo gradient icon with a white P2P mesh network motif."""
    w = h = size
    rad = size * 0.22
    cx = cy = (size - 1) / 2.0

    # Mesh node coordinates in normalized [-1, 1] space
    nodes = [
        (0.0, -0.44),
        (-0.42, 0.28),
        (0.42, 0.28),
        (0.0, 0.04),
    ]
    edges = [
        (0, 1), (0, 2), (1, 2), (0, 3), (1, 3), (2, 3),
    ]
    node_r = 0.135
    inner_r = 0.055
    edge_w = 0.048

    rows = []
    for y in range(h):
        row = bytearray([0])
        for x in range(w):
            dx = max(abs(x - cx) - (w / 2.0 - rad), 0.0)
            dy = max(abs(y - cy) - (h / 2.0 - rad), 0.0)
            dist = math.hypot(dx, dy) - rad
            if dist > 0.8:
                row.extend((0, 0, 0, 0))
                continue
            alpha = 255 if dist <= -0.5 else int(max(0.0, min(1.0, (0.8 - dist) / 1.3)) * 255)

            # Gradient background: deep teal (#0f766e) -> vibrant royal blue (#2563eb)
            t = (x + y) / (2.0 * size)
            r = int(15 + (37 - 15) * t)
            g = int(118 + (99 - 118) * t)
            b = int(110 + (235 - 110) * t)

            nx = (x - cx) / (size * 0.5)
            ny = (y - cy) / (size * 0.5)

            on_edge = False
            for a, b_idx in edges:
                x1, y1 = nodes[a]
                x2, y2 = nodes[b_idx]
                if dist_point_to_segment(nx, ny, x1, y1, x2, y2) <= edge_w:
                    on_edge = True
                    break

            on_node = False
            on_center_dot = False
            for idx, (vx, vy) in enumerate(nodes):
                d = math.hypot(nx - vx, ny - vy)
                nr = node_r * (1.15 if idx == 3 else 1.0)
                if d <= nr:
                    on_node = True
                    if d <= inner_r:
                        on_center_dot = True
                    break

            if on_node and not on_center_dot:
                r, g, b = 255, 255, 255
            elif on_center_dot:
                r, g, b = 45, 212, 191
            elif on_edge:
                r = int(r * 0.18 + 255 * 0.82)
                g = int(g * 0.18 + 255 * 0.82)
                b = int(b * 0.18 + 255 * 0.82)

            row.extend((r, g, b, alpha))
        rows.append(bytes(row))

    raw = b"".join(rows)

    def chunk(ctype: bytes, data: bytes) -> bytes:
        c = ctype + data
        return struct.pack(">I", len(data)) + c + struct.pack(">I", zlib.crc32(c) & 0xFFFFFFFF)

    ihdr = struct.pack(">IIBBBBB", w, h, 8, 6, 0, 0, 0)
    return (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", ihdr)
        + chunk(b"IDAT", zlib.compress(raw, 9))
        + chunk(b"IEND", b"")
    )


def add_bytes(tf: tarfile.TarFile, arcname: str, data: bytes, mode: int) -> None:
    ti = tarfile.TarInfo(name=arcname)
    ti.size = len(data)
    ti.mode = mode
    ti.uid = 0
    ti.gid = 0
    ti.uname = "root"
    ti.gname = "root"
    ti.mtime = int(time.time())
    tf.addfile(ti, io.BytesIO(data))


def add_file(tf: tarfile.TarFile, arcname: str, filepath: str, mode: int) -> None:
    with open(filepath, "rb") as f:
        data = f.read()
    add_bytes(tf, arcname, data, mode)


def add_dir(tf: tarfile.TarFile, arcname: str, mode: int = 0o755) -> None:
    ti = tarfile.TarInfo(name=arcname)
    ti.type = tarfile.DIRTYPE
    ti.mode = mode
    ti.uid = 0
    ti.gid = 0
    ti.uname = "root"
    ti.gname = "root"
    ti.mtime = int(time.time())
    tf.addfile(ti)


def sha256_file(path: str) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for blk in iter(lambda: f.read(65536), b""):
            h.update(blk)
    return h.hexdigest()


def main() -> None:
    for required in (BIN_PATH, ET_CORE_PATH, ET_CLI_PATH):
        if not os.path.isfile(required):
            print(f"ERROR: required binary missing: {required}", file=sys.stderr)
            sys.exit(1)

    icon_72 = make_png(72)
    icon_256 = make_png(256)

    # 1. Build package.tgz in memory
    pkg_buf = io.BytesIO()
    with tarfile.open(fileobj=pkg_buf, mode="w:gz", format=tarfile.GNU_FORMAT) as pt:
        add_dir(pt, "bin")
        add_file(pt, "bin/syno-easytier", BIN_PATH, 0o755)
        add_file(pt, "bin/easytier-core", ET_CORE_PATH, 0o755)
        add_file(pt, "bin/easytier-cli", ET_CLI_PATH, 0o755)
        add_dir(pt, "scripts")
        add_file(pt, "scripts/setup-tun.sh", os.path.join(SPK_SRC, "scripts", "setup-tun.sh"), 0o755)
        add_file(pt, "scripts/remove-tun.sh", os.path.join(SPK_SRC, "scripts", "remove-tun.sh"), 0o755)
        add_dir(pt, "ui")
        add_file(pt, "ui/config", os.path.join(SPK_SRC, "ui", "config"), 0o644)
        add_dir(pt, "ui/images")
        add_bytes(pt, "ui/images/icon_72.png", icon_72, 0o644)
        add_bytes(pt, "ui/images/icon_256.png", icon_256, 0o644)
    pkg_tgz = pkg_buf.getvalue()

    total_bin_kb = (
        os.path.getsize(BIN_PATH)
        + os.path.getsize(ET_CORE_PATH)
        + os.path.getsize(ET_CLI_PATH)
    ) // 1024 + 1024
    icon_b64 = base64.b64encode(icon_72).decode("ascii")

    info_text = f'''package="{PKG_NAME}"
version="{PKG_VERSION}"
displayname="EasyTier 管理中心 (SynoEasyTier)"
description="群晖 EasyTier 组网管理与实时监控套件（内置 EasyTier v{EASYTIER_VERSION}）。支持多实例托管与开机自启、实时流量曲线与拓扑监控、Peer/Route/Proxy/VPN Portal 视图、可视化与 TOML 配置编辑（--check-config 安全校验与历史备份）、动态连接器/端口转发/STUN 诊断、实时日志及 DSM 7 TUN 模式向导。"
arch="{SPK_ARCH}"
maintainer="szxypi"
os_min_ver="7.0-40000"
dsmuidir="ui"
dsmappname="SYNO.SDS.SynoEasyTier.Application"
adminport="9879"
adminprotocol="http"
extractsize="{total_bin_kb}"
package_icon="{icon_b64}"
'''

    out_spk = os.path.join(DIST, f"{PKG_NAME}-{PKG_VERSION}-x86_64.spk")
    with tarfile.open(out_spk, mode="w", format=tarfile.GNU_FORMAT) as spk:
        add_bytes(spk, "INFO", info_text.encode("utf-8"), 0o644)
        add_bytes(spk, "PACKAGE_ICON.PNG", icon_72, 0o644)
        add_bytes(spk, "PACKAGE_ICON_256.PNG", icon_256, 0o644)
        add_bytes(spk, "package.tgz", pkg_tgz, 0o644)

        add_dir(spk, "conf")
        add_file(spk, "conf/privilege", os.path.join(SPK_SRC, "conf", "privilege"), 0o644)
        add_file(spk, "conf/resource", os.path.join(SPK_SRC, "conf", "resource"), 0o644)

        add_dir(spk, "scripts")
        for sname in [
            "start-stop-status",
            "preinst",
            "postinst",
            "preuninst",
            "postuninst",
            "preupgrade",
            "postupgrade",
        ]:
            add_file(spk, f"scripts/{sname}", os.path.join(SPK_SRC, "scripts", sname), 0o755)

    # Write SHA256SUMS.txt
    sums_path = os.path.join(DIST, "SHA256SUMS.txt")
    with open(sums_path, "w", encoding="utf-8") as sf:
        for fp in (BIN_PATH, out_spk):
            sf.write(f"{sha256_file(fp)}  {os.path.basename(fp)}\n")

    size_mb = os.path.getsize(out_spk) / (1024 * 1024)
    print(f"Built SPK: {out_spk} ({size_mb:.2f} MB)")


if __name__ == "__main__":
    main()
