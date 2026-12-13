#!/usr/bin/env python3
"""Build a DSM 7.x x86_64 SPK package for SynoDockerPortal with pure Python (no external deps)."""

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
BIN_PATH = os.path.join(DIST, "syno-docker-portal-linux-amd64")

PKG_NAME = "SynoDockerPortal"
PKG_VERSION = "1.2.0-0001"
SPK_ARCH = (
    "apollolake avoton braswell broadwell broadwellnk broadwellnkv2 "
    "broadwellntbap bromolow cedarview denverton epyc7002 geminilake "
    "geminilakenk grantley kvmx64 purley r1000 r1000nk v1000 v1000nk x86 x86_64"
)


def rounded_rect_sdf(px: float, py: float, cx: float, cy: float, hw: float, hh: float, r: float) -> float:
    dx = max(abs(px - cx) - (hw - r), 0.0)
    dy = max(abs(py - cy) - (hh - r), 0.0)
    return math.hypot(dx, dy) - r


def make_png(size: int) -> bytes:
    """Generate a crisp rounded-square sky-blue -> indigo icon with a 3x3 app-launchpad grid motif."""
    w = h = size
    rad = size * 0.22
    cx = cy = (size - 1) / 2.0

    # 3x3 app tile centers in normalized [-1, 1] space
    grid_coords = [-0.42, 0.0, 0.42]
    tile_half = 0.145
    tile_rad = 0.048

    rows = []
    for y in range(h):
        row = bytearray([0])
        for x in range(w):
            dist = rounded_rect_sdf(x, y, cx, cy, w / 2.0, h / 2.0, rad)
            if dist > 0.8:
                row.extend((0, 0, 0, 0))
                continue
            alpha = 255 if dist <= -0.5 else int(max(0.0, min(1.0, (0.8 - dist) / 1.3)) * 255)

            # Gradient background: bright sky blue (#0284c7) -> royal indigo (#4f46e5)
            t = (x + y) / (2.0 * size)
            r = int(2 + (79 - 2) * t)
            g = int(132 + (70 - 132) * t)
            b = int(199 + (229 - 199) * t)

            nx = (x - cx) / (size * 0.5)
            ny = (y - cy) / (size * 0.5)

            min_tile_d = 999.0
            accent_tile = False
            for gi, gx in enumerate(grid_coords):
                for gj, gy in enumerate(grid_coords):
                    d = rounded_rect_sdf(nx, ny, gx, gy, tile_half, tile_half, tile_rad)
                    if d < min_tile_d:
                        min_tile_d = d
                        accent_tile = (gi == 2 and gj == 0)

            if min_tile_d <= 0.015:
                blend = 1.0 if min_tile_d <= -0.015 else max(0.0, min(1.0, (0.015 - min_tile_d) / 0.03))
                tr, tg, tb = (56, 239, 125) if accent_tile else (255, 255, 255)
                r = int(r * (1.0 - blend) + tr * blend)
                g = int(g * (1.0 - blend) + tg * blend)
                b = int(b * (1.0 - blend) + tb * blend)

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
    if not os.path.isfile(BIN_PATH):
        print(f"ERROR: required binary missing: {BIN_PATH}", file=sys.stderr)
        sys.exit(1)

    icon_72 = make_png(72)
    icon_256 = make_png(256)

    # 1. Build package.tgz in memory
    pkg_buf = io.BytesIO()
    with tarfile.open(fileobj=pkg_buf, mode="w:gz", format=tarfile.GNU_FORMAT) as pt:
        add_dir(pt, "bin")
        add_file(pt, "bin/syno-docker-portal", BIN_PATH, 0o755)
        add_dir(pt, "scripts")
        add_file(
            pt,
            "scripts/setup-docker-access.sh",
            os.path.join(SPK_SRC, "scripts", "setup-docker-access.sh"),
            0o755,
        )
        add_dir(pt, "ui")
        add_file(pt, "ui/config", os.path.join(SPK_SRC, "ui", "config"), 0o644)
        add_dir(pt, "ui/images")
        add_bytes(pt, "ui/images/icon_72.png", icon_72, 0o644)
        add_bytes(pt, "ui/images/icon_256.png", icon_256, 0o644)
    pkg_tgz = pkg_buf.getvalue()

    total_bin_kb = os.path.getsize(BIN_PATH) // 1024 + 512
    icon_b64 = base64.b64encode(icon_72).decode("ascii")

    info_text = f'''package="{PKG_NAME}"
version="{PKG_VERSION}"
displayname="Docker 应用门户 (SynoDockerPortal)"
description="群晖 DSM 7.x Docker 应用门户套件。自动发现本机部署的所有 Docker 容器，智能识别常见自托管应用与端口，以 App 图标网格展示在门户上，点击直接在新标签页打开应用；支持自定义名称/图标/端口/分类、置顶与隐藏、搜索过滤、浅色/深色主题及自定义外部网址。"
arch="{SPK_ARCH}"
maintainer="szxypi"
os_min_ver="7.0-40000"
dsmuidir="ui"
dsmappname="SYNO.SDS.SynoDockerPortal.Application"
adminport="19880"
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

    sums_path = os.path.join(DIST, "SHA256SUMS.txt")
    with open(sums_path, "w", encoding="utf-8") as sf:
        for fp in (BIN_PATH, out_spk):
            sf.write(f"{sha256_file(fp)}  {os.path.basename(fp)}\n")

    size_mb = os.path.getsize(out_spk) / (1024 * 1024)
    print(f"Built SPK: {out_spk} ({size_mb:.2f} MB)")


if __name__ == "__main__":
    main()
