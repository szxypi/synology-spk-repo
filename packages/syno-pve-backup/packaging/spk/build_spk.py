#!/usr/bin/env python3
"""Build Synology DSM 7.x SPK packages (x86_64 & armv8) for SynoPVEBackup with pure Python."""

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

PKG_NAME = "SynoPVEBackup"
PKG_VERSION = "1.0.0-0001"

TARGETS = [
    {
        "label": "x86_64",
        "go_bin": os.path.join(DIST, "syno-pve-backup-linux-amd64"),
        "arch": (
            "apollolake avoton braswell broadwell broadwellnk broadwellnkv2 "
            "broadwellntbap bromolow cedarview denverton epyc7002 geminilake "
            "geminilakenk grantley kvmx64 purley r1000 r1000nk v1000 v1000nk x86 x86_64"
        ),
    },
    {
        "label": "armv8",
        "go_bin": os.path.join(DIST, "syno-pve-backup-linux-arm64"),
        "arch": "armv8 armada37xx rtd1296 rtd1619b",
    },
]


def rounded_rect_sdf(px: float, py: float, cx: float, cy: float, hw: float, hh: float, r: float) -> float:
    dx = max(abs(px - cx) - (hw - r), 0.0)
    dy = max(abs(py - cy) - (hh - r), 0.0)
    return math.hypot(dx, dy) - r


def make_icon_png(size: int) -> bytes:
    """Crisp pure-Python PNG icon: blue-teal rounded square with shield + stacked VM bars motif."""
    w = h = size
    rad = size * 0.22
    cx = cy = (size - 1) / 2.0
    rows = []
    for y in range(h):
        row = bytearray([0])
        for x in range(w):
            dist = rounded_rect_sdf(x, y, cx, cy, w / 2.0, h / 2.0, rad)
            if dist > 0.8:
                row.extend((0, 0, 0, 0))
                continue
            alpha = 255 if dist <= -0.5 else int(max(0.0, min(1.0, (0.8 - dist) / 1.3)) * 255)
            t = (x + y) / (2.0 * size)
            # Deep blue -> Proxmox orange-amber accent hint -> emerald teal
            r = int(20 + (15 - 20) * t)
            g = int(72 + (145 - 72) * t)
            b = int(196 + (132 - 196) * t)

            nx = (x - cx) / (size * 0.5)
            ny = (y - cy) / (size * 0.5)

            # Outer subtle ring
            ring = math.hypot(nx, ny)
            if 0.68 <= ring <= 0.75:
                r = min(255, r + 40)
                g = min(255, g + 45)
                b = min(255, b + 50)

            # Three horizontal VM stack bars + orange backup arrow dot
            in_bar = False
            for idx, dy_c in enumerate((-0.28, 0.0, 0.28)):
                if -0.44 <= nx <= 0.30 and abs(ny - dy_c) <= 0.085:
                    in_bar = True
                    break
                if idx == 1 and 0.35 <= nx <= 0.48 and abs(ny - dy_c) <= 0.085:
                    r, g, b = 249, 115, 22
                    break
            if in_bar:
                r, g, b = 248, 250, 252
            elif (0.35 <= nx <= 0.48 and (abs(ny + 0.28) <= 0.085 or abs(ny - 0.28) <= 0.085)):
                r, g, b = 249, 115, 22

            row.extend((r, g, b, alpha))
        rows.append(bytes(row))

    raw = b"".join(rows)

    def chunk(ctype: bytes, data: bytes) -> bytes:
        c = ctype + data
        return struct.pack(">I", len(data)) + c + struct.pack(">I", zlib.crc32(c) & 0xFFFFFFFF)

    ihdr = struct.pack(">IIBBBBB", w, h, 8, 6, 0, 0, 0)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b"")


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


def build_target(target: dict, icon_72: bytes, icon_256: bytes) -> list[str]:
    label = target["label"]
    go_bin = target["go_bin"]
    if not os.path.isfile(go_bin):
        raise FileNotFoundError(f"missing binary for {label}: {go_bin}")

    pkg_buf = io.BytesIO()
    with tarfile.open(fileobj=pkg_buf, mode="w:gz", format=tarfile.GNU_FORMAT) as pt:
        add_dir(pt, "bin")
        add_file(pt, "bin/syno-pve-backup", go_bin, 0o755)

        add_dir(pt, "conf")
        add_file(pt, "conf/SynoPVEBackup.sc", os.path.join(SPK_SRC, "conf", "SynoPVEBackup.sc"), 0o644)

        add_dir(pt, "ui")
        add_file(pt, "ui/config", os.path.join(SPK_SRC, "ui", "config"), 0o644)
        add_dir(pt, "ui/images")
        add_bytes(pt, "ui/images/icon_72.png", icon_72, 0o644)
        add_bytes(pt, "ui/images/icon_256.png", icon_256, 0o644)
    pkg_tgz = pkg_buf.getvalue()

    total_bin_kb = os.path.getsize(go_bin) // 1024 + 2048
    icon_b64 = base64.b64encode(icon_72).decode("ascii")

    info_text = f'''package="{PKG_NAME}"
version="{PKG_VERSION}"
displayname="PVE 虚拟机备份中心 (SynoPVEBackup)"
description="专为群晖 DSM 7.x 打造的原生 Proxmox VE 无代理虚拟机备份与恢复套件（弥补标准 DSM 版 Active Backup for Business 仅支持 vSphere/Hyper-V 的空白）。支持多 PVE 节点管理、QEMU/LXC 自动发现、SSH 流式 vzdump（zstd/gzip/lzo，零 PVE 临时空间占用）、PVE 宿主机配置打包、定时备份与自动保留清理、SHA256 校验、实时日志与一键流式恢复。"
arch="{target["arch"]}"
maintainer="szxypi"
distributor="SynoPVEBackup"
thirdparty="yes"
os_min_ver="7.0-40000"
dsmuidir="ui"
dsmappname="SYNO.SDS.SynoPVEBackup.Application"
adminport="9886"
adminprotocol="http"
extractsize="{total_bin_kb}"
package_icon="{icon_b64}"
'''

    out_spk = os.path.join(DIST, f"{PKG_NAME}-{PKG_VERSION}-{label}.spk")
    with tarfile.open(out_spk, mode="w", format=tarfile.GNU_FORMAT) as spk:
        add_bytes(spk, "INFO", info_text.encode("utf-8"), 0o644)
        add_bytes(spk, "PACKAGE_ICON.PNG", icon_72, 0o644)
        add_bytes(spk, "PACKAGE_ICON_256.PNG", icon_256, 0o644)
        add_bytes(spk, "package.tgz", pkg_tgz, 0o644)

        add_dir(spk, "conf")
        add_file(spk, "conf/privilege", os.path.join(SPK_SRC, "conf", "privilege"), 0o644)
        add_file(spk, "conf/resource", os.path.join(SPK_SRC, "conf", "resource"), 0o644)

        add_dir(spk, "WIZARD_UIFILES")
        add_file(spk, "WIZARD_UIFILES/install_uifile", os.path.join(SPK_SRC, "WIZARD_UIFILES", "install_uifile"), 0o644)
        add_file(spk, "WIZARD_UIFILES/uninstall_uifile", os.path.join(SPK_SRC, "WIZARD_UIFILES", "uninstall_uifile"), 0o644)

        add_dir(spk, "scripts")
        for sname in (
            "start-stop-status",
            "preinst",
            "postinst",
            "preuninst",
            "postuninst",
            "preupgrade",
            "postupgrade",
        ):
            add_file(spk, f"scripts/{sname}", os.path.join(SPK_SRC, "scripts", sname), 0o755)

    size_mb = os.path.getsize(out_spk) / (1024 * 1024)
    print(f"Built SPK: {out_spk} ({size_mb:.2f} MB)")
    return [go_bin, out_spk]


def main() -> None:
    icon_72 = make_icon_png(72)
    icon_256 = make_icon_png(256)
    built_files: list[str] = []
    only_target = sys.argv[1] if len(sys.argv) > 1 else ""

    for target in TARGETS:
        if only_target and target["label"] != only_target:
            continue
        if not os.path.isfile(target["go_bin"]):
            print(f"Skipping {target['label']} (binary not built)", file=sys.stderr)
            continue
        built_files.extend(build_target(target, icon_72, icon_256))

    if not built_files:
        print("ERROR: no SPK targets were built", file=sys.stderr)
        sys.exit(1)

    sums_path = os.path.join(DIST, "SHA256SUMS.txt")
    with open(sums_path, "w", encoding="utf-8") as sf:
        for fp in built_files:
            sf.write(f"{sha256_file(fp)}  {os.path.basename(fp)}\n")


if __name__ == "__main__":
    main()
