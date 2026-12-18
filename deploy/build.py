"""艾环梦客户端一键构建工具：构建 Vue 3 触屏前端并编译内嵌前端的单文件 Go 可执行程序。"""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess

ROOT = Path(__file__).resolve().parents[1]

PRODUCTS = {
    "air": {
        "name": "空气能控制系统",
        "slug": "air-energy",
        "npm_pkg": "air-energy-cabinet-web",
        "web_dir": ROOT / "web/air-energy",
        "cmd_dir": ROOT / "cmd/air-energy",
        "pkg_path": "ihmeng.cn/linux-client/internal/air",
    },
    "dual": {
        "name": "双棚养生系统",
        "slug": "dual-shed",
        "npm_pkg": "curing-screen-web",
        "web_dir": ROOT / "web/dual-shed",
        "cmd_dir": ROOT / "cmd/dual-shed",
        "pkg_path": "ihmeng.cn/linux-client/internal/dual",
    },
}

CN_NUM = {
    1: "一",
    2: "二",
    3: "三",
    4: "四",
    5: "五",
    6: "六",
    7: "七",
    8: "八",
    9: "九",
    10: "十",
}
NODE_RE = re.compile(r"^(dual|air)([0-9]{2})$")
SITE_RE = re.compile(r"^[a-z][a-z0-9_-]{1,31}$")
RESERVED_SITES = {"server", "releases", "api", "i", "health"}


def validate_site(site: str) -> str:
    s = site.strip()
    if not s:
        return ""
    if s in RESERVED_SITES or not SITE_RE.match(s):
        raise SystemExit(f"无效项目目录名: {s}（须为 2-32 位小写字母开头，仅含字母/数字/-/_，且非保留名）")
    return s


def default_identity_for_node(node: str) -> tuple[str, str, str]:
    """根据节点名推导 (product_key, default_device_name, default_device_code)。"""
    m = NODE_RE.match(node)
    if not m:
        raise SystemExit(f"无效节点名: {node}（示例：dual01~dual05、air01）")
    kind, num_s = m.group(1), m.group(2)
    num = int(num_s)
    if kind == "dual":
        prefix = CN_NUM.get(num, str(num))
        return "dual", f"{prefix}号养生棚", f"curing-{num:03d}"
    if num == 1:
        return "air", "空气能控制系统", "air1"
    return "air", f"{CN_NUM.get(num, str(num))}号空气能控制系统", f"air{num}"


def find_go_exe() -> str:
    local_go = ROOT / ".toolchain/go/bin" / ("go.exe" if os.name == "nt" else "go")
    if local_go.is_file():
        return str(local_go)
    found = shutil.which("go")
    if found:
        return found
    raise SystemExit("未找到 Go 编译器，请安装 Go 1.24+ 或放置于 .toolchain/go。")


def sync_dist(src: Path, dst: Path) -> None:
    if dst.exists():
        shutil.rmtree(dst)
    shutil.copytree(src, dst)


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def find_pnpm_cmd() -> list[str]:
    direct = shutil.which("pnpm.cmd" if os.name == "nt" else "pnpm")
    if direct:
        return [direct]
    cp = shutil.which("corepack.cmd" if os.name == "nt" else "corepack")
    if cp:
        return [cp, "pnpm"]
    raise SystemExit("未找到 pnpm 或 corepack，请先安装 Node.js/pnpm。")


def build_product(
    key: str,
    targets: list[tuple[str, str]],
    skip_web: bool,
    version: str,
    node: str = "",
    device_name: str = "",
    device_code: str = "",
    public_url: str = "https://ota.ihmeng.cn",
    site: str = "",
) -> None:
    site = validate_site(site)
    cfg = PRODUCTS[key]
    if not skip_web:
        print(f"[前端构建] {cfg['name']} ({cfg['npm_pkg']})...", flush=True)
        subprocess.run([*find_pnpm_cmd(), "--filter", cfg["npm_pkg"], "build"], cwd=ROOT, check=True)

    dist_src = cfg["web_dir"] / "dist"
    if not (dist_src / "index.html").is_file():
        raise SystemExit(f"缺少前端构建产物: {dist_src / 'index.html'}")
    sync_dist(dist_src, cfg["cmd_dir"] / "dist")

    ota_manifest_url = ""
    if node:
        node_key, def_name, def_code = default_identity_for_node(node)
        if node_key != key:
            raise SystemExit(f"节点 {node} 属于 {node_key}，与 --product {key} 不一致。")
        if not device_name:
            device_name = def_name
        if not device_code:
            device_code = def_code
        if public_url:
            if site:
                ota_manifest_url = f"{public_url.rstrip('/')}/releases/{site}/{node}/manifest.json"
            else:
                ota_manifest_url = f"{public_url.rstrip('/')}/releases/{node}/manifest.json"

    go_exe = find_go_exe()
    bin_dir = ROOT / "bin"
    bin_dir.mkdir(parents=True, exist_ok=True)
    logical_name = node if node else cfg["slug"]
    out_prefix = f"{site}-{logical_name}" if site else logical_name

    for goos, goarch in targets:
        ext = ".exe" if goos == "windows" else ""
        out_name = f"{out_prefix}-{goos}-{goarch}{ext}"
        out_path = bin_dir / out_name
        env = os.environ.copy()
        env["CGO_ENABLED"] = "0"
        env["GOOS"] = goos
        env["GOARCH"] = goarch

        ld_parts = ["-s", "-w", f"-X main.AppVersion={version}"]
        if node:
            ld_parts.append(f"-X 'main.DefaultNodeTarget={node}'")
        if ota_manifest_url:
            ld_parts.append(f"-X 'main.DefaultOTAManifestURL={ota_manifest_url}'")
        if device_name:
            ld_parts.append(f"-X '{cfg['pkg_path']}.DefaultDeviceName={device_name}'")
        if device_code:
            ld_parts.append(f"-X '{cfg['pkg_path']}.DefaultDeviceCode={device_code}'")
        ldflags = " ".join(ld_parts)

        id_note = f" | 默认设备: {device_name} ({device_code})" if (device_name or device_code) else ""
        print(f"[Go 交叉编译] {out_name} (v{version}{id_note})...", flush=True)
        subprocess.run(
            [go_exe, "build", "-trimpath", f"-ldflags={ldflags}", "-o", str(out_path), f"./cmd/{cfg['slug']}"],
            cwd=ROOT,
            env=env,
            check=True,
        )
        raw_mb = out_path.stat().st_size / (1024 * 1024)
        digest = sha256_file(out_path)

        if goos == "linux":
            gz_path = bin_dir / f"{out_name}.gz"
            with out_path.open("rb") as f_in, gzip.open(gz_path, "wb", compresslevel=9) as f_out:
                shutil.copyfileobj(f_in, f_out)
            gz_size = gz_path.stat().st_size
            gz_mb = gz_size / (1024 * 1024)
            meta_path = bin_dir / f"{out_name}.meta.json"
            meta_payload = {
                "product": cfg["slug"],
                "site": site,
                "node": node or cfg["slug"],
                "cn_name": cfg["name"],
                "arch": goarch,
                "version": version,
                "device_name": device_name or ("一号养生棚" if key == "dual" else "空气能控制系统"),
                "device_code": device_code or ("curing-001" if key == "dual" else "air1"),
                "ota_manifest_url": ota_manifest_url,
                "sha256": digest,
                "raw_bytes": out_path.stat().st_size,
                "gz_bytes": gz_size,
                "versioned_gz_name": f"{logical_name}-{version}-{goos}-{goarch}.gz",
                "built_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
            }
            meta_path.write_text(json.dumps(meta_payload, ensure_ascii=False, indent=2), encoding="utf-8")
            print(f"  -> 原始单文件: {raw_mb:.2f} MB | Gzip 传输包: {gz_mb:.2f} MB | SHA-256: {digest[:16]}...", flush=True)
        else:
            print(f"  -> 可执行文件: {raw_mb:.2f} MB | SHA-256: {digest[:16]}...", flush=True)


def main() -> None:
    parser = argparse.ArgumentParser(description="构建艾环梦单文件客户端程序")
    parser.add_argument("--product", choices=["air", "dual", "all"], default="all")
    parser.add_argument("--target", choices=["linux-arm64", "linux-amd64", "windows-amd64", "all"], default="all")
    parser.add_argument("--version", default="0.2.0")
    parser.add_argument("--node", default="", help="可选节点名（如 dual01~dual05、air01），自动注入对应默认设备名称、编码与更新源")
    parser.add_argument("--site", default="", help="可选项目/场站目录名（如 huyi01），注入对应 /releases/<site>/<node>/manifest.json")
    parser.add_argument("--device-name", default="", help="可选覆盖内置默认顶部栏/设备名称（如 二号养生棚）")
    parser.add_argument("--device-code", default="", help="可选覆盖内置默认设备编码（如 curing-002）")
    parser.add_argument("--public-url", default="https://ota.ihmeng.cn", help="节点默认绑定的公网 OTA 基础地址")
    parser.add_argument("--skip-web", action="store_true")
    args = parser.parse_args()

    targets: list[tuple[str, str]] = []
    if args.target in ("linux-arm64", "all"):
        targets.append(("linux", "arm64"))
    if args.target == "linux-amd64":
        targets.append(("linux", "amd64"))
    if args.target in ("windows-amd64", "all"):
        targets.append(("windows", "amd64"))

    if args.node:
        node_key, _, _ = default_identity_for_node(args.node)
        if args.product not in ("all", node_key):
            raise SystemExit(f"--node {args.node} 与 --product {args.product} 冲突。")
        build_product(
            node_key,
            targets,
            args.skip_web,
            args.version,
            args.node,
            args.device_name,
            args.device_code,
            args.public_url,
            args.site,
        )
        return

    prods = ["air", "dual"] if args.product == "all" else [args.product]
    for k in prods:
        build_product(k, targets, args.skip_web, args.version, "", args.device_name, args.device_code, args.public_url, args.site)


if __name__ == "__main__":
    main()
