#!/usr/bin/env python3
"""Build a DSM 7.x x86_64/r1000 SPK package for SynoDockerUpdater with pure Python (no external deps)."""

import base64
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
BIN_PATH = os.path.join(DIST, "syno-docker-updater-linux-amd64")

PKG_NAME = "SynoDockerUpdater"
PKG_VERSION = "1.0.2-0001"
SPK_ARCH = (
    "apollolake avoton braswell broadwell broadwellnk broadwellnkv2 "
    "broadwellntbap bromolow cedarview denverton epyc7002 geminilake "
    "geminilakenk grantley kvmx64 purley r1000 r1000nk v1000 v1000nk x86 x86_64"
)


def make_png(size: int) -> bytes:
    """Generate a crisp rounded-square gradient icon with a white container/sync motif."""
    w = h = size
    rad = size * 0.22
    cx = cy = (size - 1) / 2.0
    rows = []

    for y in range(h):
        row = bytearray([0])  # PNG filter type 0
        for x in range(w):
            # Rounded rectangle SDF
            dx = max(abs(x - cx) - (w / 2.0 - rad), 0.0)
            dy = max(abs(y - cy) - (h / 2.0 - rad), 0.0)
            dist = math.hypot(dx, dy) - rad
            if dist > 0.8:
                row.extend((0, 0, 0, 0))
                continue
            alpha = 255 if dist <= -0.5 else int(max(0.0, min(1.0, (0.8 - dist) / 1.3)) * 255)

            # Gradient background: deep royal blue -> vivid cyan-blue
            t = (x + y) / (2.0 * size)
            r = int(29 + (14 - 29) * t)
            g = int(78 + (165 - 78) * t)
            b = int(216 + (233 - 216) * t)

            # Normalized coordinates [-1, 1]
            nx = (x - cx) / (size * 0.5)
            ny = (y - cy) / (size * 0.5)
            rr = math.hypot(nx, ny)
            ang = math.atan2(ny, nx)

            # Draw outer circular refresh ring with two gaps
            on_ring = 0.50 <= rr <= 0.64 and not (
                (-0.35 <= ang <= 0.25) or (2.79 <= ang <= 3.15) or (-3.15 <= ang <= -2.89)
            )
            # Draw 3 stacked container blocks in center
            in_blocks = False
            if -0.34 <= nx <= 0.34:
                if (-0.30 <= ny <= -0.14) or (-0.08 <= ny <= 0.08) or (0.14 <= ny <= 0.30):
                    in_blocks = True
            # Small subtle accent dots on container blocks
            in_dot = (-0.26 <= nx <= -0.16) and (
                (-0.25 <= ny <= -0.19) or (-0.03 <= ny <= 0.03) or (0.19 <= ny <= 0.25)
            )

            if on_ring or (in_blocks and not in_dot):
                r, g, b = 255, 255, 255
            elif in_dot:
                r, g, b = 56, 189, 248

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


def main() -> None:
    if not os.path.isfile(BIN_PATH):
        print(f"ERROR: binary not found at {BIN_PATH}. Build linux/amd64 first.", file=sys.stderr)
        sys.exit(1)

    icon_72 = make_png(72)
    icon_256 = make_png(256)

    # 1. Build package.tgz in memory
    pkg_buf = io.BytesIO()
    with tarfile.open(fileobj=pkg_buf, mode="w:gz", format=tarfile.GNU_FORMAT) as pt:
        add_dir(pt, "bin")
        add_file(pt, "bin/syno-docker-updater", BIN_PATH, 0o755)
        add_dir(pt, "scripts")
        add_file(pt, "scripts/setup-root-helper.sh", os.path.join(SPK_SRC, "scripts", "setup-root-helper.sh"), 0o755)
        add_file(pt, "scripts/remove-root-helper.sh", os.path.join(SPK_SRC, "scripts", "remove-root-helper.sh"), 0o755)
        add_dir(pt, "ui")
        add_file(pt, "ui/config", os.path.join(SPK_SRC, "ui", "config"), 0o644)
        add_dir(pt, "ui/images")
        add_bytes(pt, "ui/images/icon_72.png", icon_72, 0o644)
        add_bytes(pt, "ui/images/icon_256.png", icon_256, 0o644)
    pkg_tgz = pkg_buf.getvalue()

    bin_size_kb = (os.path.getsize(BIN_PATH) // 1024) + 512
    icon_b64 = base64.b64encode(icon_72).decode("ascii")

    info_text = f'''package="{PKG_NAME}"
version="{PKG_VERSION}"
displayname="Docker 更新中心 (SynoDockerUpdater)"
description="群晖 Docker 容器与 Docker Compose 智能分组定时更新套件。支持自定义更新频次与时间、群晖 synowebapi 原生停机零误报、健康校验与失败自动回滚、按镜像源代理拉取及多通道通知。"
arch="{SPK_ARCH}"
maintainer="szxypi"
os_min_ver="7.0-40000"
dsmuidir="ui"
dsmappname="SYNO.SDS.SynoDockerUpdater.Application"
adminport="9878"
adminprotocol="http"
extractsize="{bin_size_kb}"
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

    size_mb = os.path.getsize(out_spk) / (1024 * 1024)
    print(f"Built SPK: {out_spk} ({size_mb:.2f} MB)")


if __name__ == "__main__":
    main()
