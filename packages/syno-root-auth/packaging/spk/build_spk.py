#!/usr/bin/env python3
"""Build a DSM 7.x x86_64/r1000 SPK package for SynoRootAuth with pure Python (no external deps)."""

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
BIN_PATH = os.path.join(DIST, "syno-root-auth-linux-amd64")

PKG_NAME = "SynoRootAuth"
PKG_VERSION = "1.0.1-0001"
SPK_ARCH = (
    "apollolake avoton braswell broadwell broadwellnk broadwellnkv2 "
    "broadwellntbap bromolow cedarview denverton epyc7002 geminilake "
    "geminilakenk grantley kvmx64 purley r1000 r1000nk v1000 v1000nk x86 x86_64"
)


def make_png(size: int) -> bytes:
    """Generate a crisp rounded-square teal->royal-blue gradient icon with a white shield & keyhole motif."""
    w = h = size
    rad = size * 0.22
    cx = cy = (size - 1) / 2.0
    rows = []

    for y in range(h):
        row = bytearray([0])  # PNG filter type 0
        for x in range(w):
            dx = max(abs(x - cx) - (w / 2.0 - rad), 0.0)
            dy = max(abs(y - cy) - (h / 2.0 - rad), 0.0)
            dist = math.hypot(dx, dy) - rad
            if dist > 0.8:
                row.extend((0, 0, 0, 0))
                continue
            alpha = 255 if dist <= -0.5 else int(max(0.0, min(1.0, (0.8 - dist) / 1.3)) * 255)

            # Deep emerald-teal (#0f766e) -> vivid royal blue (#2563eb)
            t = (x + y) / (2.0 * size)
            r = int(15 + (37 - 15) * t)
            g = int(118 + (99 - 118) * t)
            b = int(110 + (235 - 110) * t)

            # Normalized coordinates [-1, 1]
            nx = (x - cx) / (size * 0.5)
            ny = (y - cy) / (size * 0.5)

            # Shield silhouette
            in_shield = False
            if -0.56 <= ny <= 0.62:
                if ny < -0.34:
                    # Sloped top roof of shield
                    half_w = 0.54 * ((ny + 0.56) / 0.22)
                    in_shield = abs(nx) <= max(half_w, 0.08)
                elif ny <= 0.05:
                    in_shield = abs(nx) <= 0.54
                else:
                    # Tapered lower curve of shield
                    u = (ny - 0.05) / 0.57
                    half_w = 0.54 * math.sqrt(max(0.0, 1.0 - u * u))
                    in_shield = abs(nx) <= half_w

            # Inner shield hollow to create a clean crisp outline
            in_inner = False
            if -0.42 <= ny <= 0.48:
                if ny < -0.24:
                    half_w = 0.40 * ((ny + 0.42) / 0.18)
                    in_inner = abs(nx) <= max(half_w, 0.04)
                elif ny <= 0.04:
                    in_inner = abs(nx) <= 0.40
                else:
                    u = (ny - 0.04) / 0.44
                    half_w = 0.40 * math.sqrt(max(0.0, 1.0 - u * u))
                    in_inner = abs(nx) <= half_w

            on_shield_ring = in_shield and not in_inner

            # Keyhole center (circle + stem)
            in_key_head = math.hypot(nx, ny + 0.06) <= 0.14
            in_key_stem = abs(nx) <= 0.065 and (-0.02 <= ny <= 0.28)

            if on_shield_ring or in_key_head or in_key_stem:
                r, g, b = 255, 255, 255
            elif in_inner:
                # Subtle bright glass tint inside shield
                r = min(255, r + 18)
                g = min(255, g + 22)
                b = min(255, b + 24)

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
        add_file(pt, "bin/syno-root-auth", BIN_PATH, 0o755)
        add_dir(pt, "scripts")
        add_file(pt, "scripts/bootstrap-root.sh", os.path.join(SPK_SRC, "scripts", "bootstrap-root.sh"), 0o755)
        add_file(pt, "scripts/remove-root.sh", os.path.join(SPK_SRC, "scripts", "remove-root.sh"), 0o755)
        add_dir(pt, "ui")
        add_file(pt, "ui/config", os.path.join(SPK_SRC, "ui", "config"), 0o644)
        add_file(pt, "ui/Main.js", os.path.join(SPK_SRC, "ui", "Main.js"), 0o644)
        add_file(pt, "ui/index.cgi", os.path.join(SPK_SRC, "ui", "index.cgi"), 0o755)
        add_dir(pt, "ui/images")
        add_bytes(pt, "ui/images/icon_72.png", icon_72, 0o644)
        add_bytes(pt, "ui/images/icon_256.png", icon_256, 0o644)
    pkg_tgz = pkg_buf.getvalue()

    bin_size_kb = (os.path.getsize(BIN_PATH) // 1024) + 512
    icon_b64 = base64.b64encode(icon_72).decode("ascii")

    info_text = f'''package="{PKG_NAME}"
version="{PKG_VERSION}"
displayname="Root 授权中心 (SynoRootAuth)"
description="群晖 DSM 7.x 统一 Root 授权中心。支持第三方/自研套件一键原生提权与升级自动保活、基于 Linux SO_PEERCRED 的类 Magisk 实时 Root Broker 代理审批、套件 Root 脚本 SHA-256 防篡改开机执行、Linux Capabilities (setcap) 精细赋权与完整安全审计。"
arch="{SPK_ARCH}"
maintainer="szxypi"
os_min_ver="7.0-40000"
dsmuidir="ui"
dsmappname="SYNO.SDS.SynoRootAuth.Application"
reloadui="yes"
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
