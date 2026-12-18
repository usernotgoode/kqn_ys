"""艾环梦公网 OTA 一键构建与按节点独立打包原子发布工具。

每个节点（dual01~dual04、air01）均编译为独立二进制包，内置各自的默认设备名称与设备编码：
  - dual01: 一号养生棚 (curing-001)
  - dual02: 二号养生棚 (curing-002)
  - dual03: 三号养生棚 (curing-003)
  - dual04: 四号养生棚 (curing-004)
  - air01:  空气能控制系统 (air1)

示例：
  # 编译并发布全部 5 个独立节点包（dual01~dual04 + air01）
  python deploy/publish.py --host 119 --target all --version 0.2.3

  # 仅发新版到 dual02 先行验证（不影响 dual01/dual03/dual04/air01）
  python deploy/publish.py --host 119 --target dual02 --version 0.2.4

  # 批量编译并发布全部 4 个双棚节点（前端只编一次，Go 按节点分别注入身份）
  python deploy/publish.py --host 119 --target dual-all --version 0.2.4
"""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
BIN_DIR = ROOT / "bin"

DEFAULT_DUAL_TARGETS = ["dual01", "dual02", "dual03", "dual04", "dual05"]
DEFAULT_AIR_TARGETS = ["air01"]
ALL_DEFAULT_TARGETS = [*DEFAULT_DUAL_TARGETS, *DEFAULT_AIR_TARGETS]
TARGET_RE = re.compile(r"^(dual|air)([0-9]{2})$")
SITE_RE = re.compile(r"^[a-z][a-z0-9_-]{1,31}$")
RESERVED_SITES = {"server", "releases", "api", "i", "health"}


def validate_site(site: str) -> str:
    s = site.strip()
    if not s:
        return ""
    if s in RESERVED_SITES or not SITE_RE.match(s):
        raise SystemExit(f"无效的项目目录名: {s}（须为 2-32 位小写字母开头，仅含字母/数字/-/_）")
    return s


def target_to_product_key(target: str) -> str:
    m = TARGET_RE.match(target)
    if not m:
        raise SystemExit(f"无效的目标节点名: {target}（示例：dual01、dual02、air01）")
    return m.group(1)


def target_to_product_slug(target: str) -> str:
    return "dual-shed" if target_to_product_key(target) == "dual" else "air-energy"


def parse_targets(raw: str) -> list[str]:
    result: list[str] = []
    for item in [x.strip() for x in raw.split(",") if x.strip()]:
        if item == "all":
            expanded = ALL_DEFAULT_TARGETS
        elif item in ("dual-all", "dual"):
            expanded = DEFAULT_DUAL_TARGETS
        elif item in ("air-all", "air"):
            expanded = DEFAULT_AIR_TARGETS
        else:
            target_to_product_key(item)
            expanded = [item]
        for t in expanded:
            if t not in result:
                result.append(t)
    if not result:
        raise SystemExit("未指定有效的 --target 目标节点。")
    return result


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def make_ssh_cmd(host: str, port: int | None, identity: str) -> list[str]:
    ssh_bin = "ssh.exe" if os.name == "nt" else "ssh"
    cmd = [
        ssh_bin,
        "-T",
        "-o",
        "BatchMode=yes",
        "-o",
        "StrictHostKeyChecking=accept-new",
        "-o",
        "ConnectTimeout=10",
    ]
    if port:
        cmd.extend(["-p", str(port)])
    if identity:
        cmd.extend(["-i", identity, "-o", "IdentitiesOnly=yes"])
    cmd.append(host)
    return cmd


def run_remote(host: str, port: int | None, identity: str, script: str, timeout: int = 120) -> str:
    cmd = [*make_ssh_cmd(host, port, identity), "bash -s"]
    proc = subprocess.run(
        cmd,
        input=script.replace("\r\n", "\n").encode("utf-8"),
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        timeout=timeout,
        check=False,
    )
    out = proc.stdout.decode("utf-8", errors="replace")
    if proc.returncode != 0:
        raise SystemExit(f"[远端命令失败 rc={proc.returncode}]\n{out}")
    return out


def upload_bytes(host: str, port: int | None, identity: str, data: bytes, remote_path: str, timeout: int = 120) -> None:
    qpath = shlex.quote(remote_path)
    cmd = [*make_ssh_cmd(host, port, identity), f"cat > {qpath}"]
    proc = subprocess.run(cmd, input=data, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=timeout, check=False)
    if proc.returncode != 0:
        raise SystemExit(f"[数据上传失败 rc={proc.returncode}]\n{proc.stdout.decode('utf-8', 'replace')}")


def upload_file(host: str, port: int | None, identity: str, local_path: Path, remote_path: str, timeout: int = 300) -> None:
    qpath = shlex.quote(remote_path)
    cmd = [*make_ssh_cmd(host, port, identity), f"cat > {qpath}"]
    with local_path.open("rb") as fh:
        proc = subprocess.run(cmd, stdin=fh, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=timeout, check=False)
    if proc.returncode != 0:
        raise SystemExit(f"[文件上传失败 rc={proc.returncode}]\n{proc.stdout.decode('utf-8', 'replace')}")


def sync_server_files(host: str, port: int | None, identity: str, remote_root: str) -> None:
    print(f"[同步] 上传 release_server.py 与 install.sh 至 {host}:{remote_root}/server ...", flush=True)
    run_remote(host, port, identity, f"mkdir -p {shlex.quote(remote_root)}/server {shlex.quote(remote_root)}/releases")
    for fname in ("release_server.py", "install.sh"):
        src = ROOT / "deploy" / fname
        data = src.read_text(encoding="utf-8").replace("\r\n", "\n").encode("utf-8")
        upload_bytes(host, port, identity, data, f"{remote_root}/server/{fname}.tmp")
    run_remote(
        host,
        port,
        identity,
        f"""set -euo pipefail
cd {shlex.quote(remote_root)}/server
mv -f release_server.py.tmp release_server.py
mv -f install.sh.tmp install.sh
chmod 755 release_server.py install.sh
bash -n install.sh
python3 -m py_compile release_server.py
""",
    )
    print("[同步完成] 如更新了 release_server.py，请在服务器执行 sudo systemctl restart ihmeng-ota.service 生效。", flush=True)


def read_node_artifact(target: str, arch: str, fallback_version: str, site: str = "") -> tuple[Path, dict]:
    slug = target_to_product_slug(target)
    prefix = f"{site}-{target}" if site else target
    gz_path = BIN_DIR / f"{prefix}-linux-{arch}.gz"
    raw_path = BIN_DIR / f"{prefix}-linux-{arch}"
    meta_path = BIN_DIR / f"{prefix}-linux-{arch}.meta.json"
    if not gz_path.is_file() or not raw_path.is_file():
        raise SystemExit(f"缺少节点独立编译产物: {gz_path}，请重新编译（不要传入 --skip-build）。")
    meta: dict = {}
    if meta_path.is_file():
        meta = json.loads(meta_path.read_text(encoding="utf-8"))
    version = str(meta.get("version") or fallback_version).strip()
    if not version:
        raise SystemExit(f"无法确定 {target} 版本号，请显式传入 --version。")
    raw_sha = str(meta.get("sha256") or sha256_file(raw_path)).strip().lower()
    built_at = str(meta.get("built_at") or datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"))
    info = {
        "site": site,
        "target": target,
        "product": slug,
        "arch": arch,
        "version": version,
        "device_name": str(meta.get("device_name") or ""),
        "device_code": str(meta.get("device_code") or ""),
        "sha256": raw_sha,
        "filename": f"{target}-{version}-linux-{arch}.gz",
        "size_bytes": gz_path.stat().st_size,
        "raw_bytes": raw_path.stat().st_size,
        "published_at": built_at,
    }
    return gz_path, info


def publish_single_target(
    target: str,
    arch: str,
    version_arg: str,
    host: str,
    port: int | None,
    identity: str,
    remote_root: str,
    public_url: str,
    keep_versions: int,
    site: str = "",
) -> dict:
    gz_path, info = read_node_artifact(target, arch, version_arg, site=site)
    if version_arg and info["version"] != version_arg:
        raise SystemExit(f"本地 {target} 产物版本为 {info['version']}，与传入 --version {version_arg} 不一致。")

    version = info["version"]
    filename = info["filename"]
    expected_sha = info["sha256"]
    rel_dir = f"{remote_root}/{site}/{target}" if site else f"{remote_root}/releases/{target}"
    url_prefix = f"releases/{site}/{target}" if site else f"releases/{target}"
    tmp_gz = f"{rel_dir}/{filename}.tmp"
    final_gz = f"{rel_dir}/{filename}"
    tmp_manifest = f"{rel_dir}/manifest.json.tmp"
    final_manifest = f"{rel_dir}/manifest.json"

    manifest = {
        **({"site": site} if site else {}),
        "target": target,
        "product": info["product"],
        "arch": arch,
        "version": version,
        "device_name": info["device_name"],
        "device_code": info["device_code"],
        "sha256": expected_sha,
        "filename": filename,
        "download_url": f"{public_url.rstrip('/')}/{url_prefix}/{filename}",
        "size_bytes": info["size_bytes"],
        "raw_bytes": info["raw_bytes"],
        "published_at": info["published_at"],
    }

    print(
        f"[发布] {target} ({info['device_name']} / {info['device_code']}) v{version} "
        f"| {info['size_bytes']/1048576:.2f} MB | SHA-256: {expected_sha[:16]}...",
        flush=True,
    )
    run_remote(host, port, identity, f"mkdir -p {shlex.quote(rel_dir)}")
    upload_file(host, port, identity, gz_path, tmp_gz)
    upload_bytes(host, port, identity, json.dumps(manifest, ensure_ascii=False, indent=2).encode("utf-8") + b"\n", tmp_manifest)

    cfg_json = json.dumps(
        {
            "rel_dir": rel_dir,
            "tmp_gz": tmp_gz,
            "final_gz": final_gz,
            "tmp_manifest": tmp_manifest,
            "final_manifest": final_manifest,
            "expected_sha": expected_sha,
            "active_name": filename,
            "keep_versions": int(keep_versions),
        },
        ensure_ascii=False,
    )
    commit_script = f"""set -euo pipefail
python3 - <<'PY'
import gzip, hashlib, json, os
from pathlib import Path

cfg = json.loads({cfg_json!r})
tmp_gz = Path(cfg["tmp_gz"])
tmp_m = Path(cfg["tmp_manifest"])
expected_sha = cfg["expected_sha"].lower()

h = hashlib.sha256()
with gzip.open(tmp_gz, "rb") as fh:
    for chunk in iter(lambda: fh.read(1048576), b""):
        h.update(chunk)
got_sha = h.hexdigest()
if got_sha != expected_sha:
    tmp_gz.unlink(missing_ok=True)
    tmp_m.unlink(missing_ok=True)
    raise SystemExit(f"远端 SHA-256 校验失败: got={{got_sha}} expected={{expected_sha}}")

os.chmod(tmp_gz, 0o644)
os.chmod(tmp_m, 0o644)
tmp_gz.replace(Path(cfg["final_gz"]))
tmp_m.replace(Path(cfg["final_manifest"]))

rel_dir = Path(cfg["rel_dir"])
active = cfg["active_name"]
keep_n = cfg["keep_versions"]
if keep_n > 0:
    gz_files = sorted(rel_dir.glob("*.gz"), key=lambda p: p.stat().st_mtime, reverse=True)
    kept = 0
    for p in gz_files:
        if p.name == active or kept < keep_n:
            kept += 1
            continue
        p.unlink(missing_ok=True)
print("COMMIT_OK", cfg["final_gz"])
PY
"""
    out = run_remote(host, port, identity, commit_script).strip()
    print(f"  -> {out}", flush=True)
    return manifest


def verify_public_releases(
    host: str,
    port: int | None,
    identity: str,
    public_url: str,
    manifests: list[dict],
    site: str = "",
) -> None:
    check_list = [
        {
            "target": f"{site}/{m['target']}" if site else m["target"],
            "version": m["version"],
            "device_name": m["device_name"],
            "device_code": m["device_code"],
            "sha256": m["sha256"],
            "manifest_url": f"{public_url.rstrip('/')}/releases/{site}/{m['target']}/manifest.json"
            if site
            else f"{public_url.rstrip('/')}/releases/{m['target']}/manifest.json",
        }
        for m in manifests
    ]
    cfg_json = json.dumps(check_list, ensure_ascii=False)
    verify_script = f"""set -euo pipefail
python3 - <<'PY'
import json, urllib.request

items = json.loads({cfg_json!r})
for it in items:
    req = urllib.request.Request(it["manifest_url"], headers={{"Cache-Control": "no-cache"}}, method="GET")
    with urllib.request.urlopen(req, timeout=15) as r:
        if r.status != 200:
            raise SystemExit(f"{{it['target']}} manifest HTTP {{r.status}}")
        cc = r.headers.get("Cache-Control", "")
        data = json.loads(r.read().decode("utf-8"))
    if data.get("version") != it["version"] or str(data.get("sha256", "")).lower() != it["sha256"].lower():
        raise SystemExit(f"{{it['target']}} manifest 不匹配: {{data}}")
    dl_url = data["download_url"]
    with urllib.request.urlopen(urllib.request.Request(dl_url, method="HEAD"), timeout=15) as hr:
        if hr.status != 200:
            raise SystemExit(f"{{it['target']}} HEAD HTTP {{hr.status}}")
        clen = hr.headers.get("Content-Length", "0")
        pkg_cc = hr.headers.get("Cache-Control", "")
    print(f"[公网校验通过] {{it['target']:6s}} | {{data.get('device_name','')}} ({{data.get('device_code','')}}) | v{{data['version']}} | SHA={{data['sha256'][:12]}} | {{int(clen)/1048576:.2f}} MB | manifest_cc='{{cc}}' | pkg_cc='{{pkg_cc}}'")
PY
"""
    print(run_remote(host, port, identity, verify_script).strip(), flush=True)


def main() -> None:
    parser = argparse.ArgumentParser(description="艾环梦公网 OTA 一键构建与按节点独立打包原子发布工具")
    parser.add_argument(
        "--target",
        required=True,
        help="目标节点列表（逗号分隔），如 dual01~dual05、dual-all、air01 或 all（全部 6 个节点）",
    )
    parser.add_argument("--site", default="", help="可选项目/场站目录名（如 huyi01），上传至 <remote_root>/<site>/<target>/")
    parser.add_argument("--version", default="", help="发布版本号（构建模式必填）")
    parser.add_argument("--arch", choices=["arm64", "amd64"], default="arm64", help="目标 Linux 架构")
    parser.add_argument("--skip-build", action="store_true", help="跳过本地编译，直接发布 bin/ 下现有各节点独立产物")
    parser.add_argument("--skip-web", action="store_true", help="跳过前端重新打包，仅按节点重新交叉编译 Go")
    parser.add_argument("--sync-server", action="store_true", help="同步 release_server.py 和 install.sh 至云端 server/ 目录")
    parser.add_argument("--host", default=os.environ.get("IHMENG_OTA_SSH_HOST", ""), help="云端 SSH 目标（如 119 或 zjs@x.x.x.x）")
    parser.add_argument("--port", type=int, default=int(os.environ.get("IHMENG_OTA_SSH_PORT", "0")) or None, help="SSH 端口（可选）")
    parser.add_argument("--identity", default=os.environ.get("IHMENG_OTA_SSH_KEY", ""), help="SSH 私钥路径（可选）")
    parser.add_argument("--remote-root", default=os.environ.get("IHMENG_OTA_REMOTE_ROOT", "/home/zjs/ihmeng-ota"), help="云端发布根目录")
    parser.add_argument("--public-url", default=os.environ.get("IHMENG_OTA_PUBLIC_URL", "https://ota.ihmeng.cn"), help="公网基础域名")
    parser.add_argument("--keep-versions", type=int, default=5, help="每个节点保留的历史版本包数量")
    parser.add_argument("--no-verify", action="store_true", help="跳过发布后公网 HTTPS 自检")
    args = parser.parse_args()

    if not args.host:
        raise SystemExit("请通过 --host 或环境变量 IHMENG_OTA_SSH_HOST 指定云端 SSH 目标（例如 --host 119）。")

    if args.sync_server:
        sync_server_files(args.host, args.port, args.identity, args.remote_root)

    site = validate_site(args.site)
    targets = parse_targets(args.target)

    if not args.skip_build:
        if not args.version:
            raise SystemExit("构建发布必须传入 --version（或使用 --skip-build）。")
        built_web_products: set[str] = set()
        for t in targets:
            pkey = target_to_product_key(t)
            skip_this_web = args.skip_web or (pkey in built_web_products)
            build_cmd = [
                sys.executable,
                str(ROOT / "deploy/build.py"),
                "--product",
                pkey,
                "--node",
                t,
                "--target",
                f"linux-{args.arch}",
                "--version",
                args.version,
                "--public-url",
                args.public_url,
            ]
            if site:
                build_cmd.extend(["--site", site])
            if skip_this_web:
                build_cmd.append("--skip-web")
            subprocess.run(build_cmd, cwd=ROOT, check=True)
            built_web_products.add(pkey)

    published: list[dict] = []
    for t in targets:
        m = publish_single_target(
            t,
            args.arch,
            args.version,
            args.host,
            args.port,
            args.identity,
            args.remote_root,
            args.public_url,
            args.keep_versions,
            site=site,
        )
        published.append(m)

    if not args.no_verify:
        verify_public_releases(args.host, args.port, args.identity, args.public_url, published, site=site)

    base = args.public_url.rstrip("/")
    install_prefix = f"{base}/i/{site}" if site else f"{base}/i"
    print("=" * 78, flush=True)
    print("  公网按节点独立打包发布完成，实屏一行安装命令（root 终端执行）：", flush=True)
    if site:
        print(f"    [选单]   {site} 交互选择 -> wget -qO- {install_prefix} | bash", flush=True)
    for m in published:
        print(
            f"    [{m['target']}] {m['device_name']} ({m['device_code']}) v{m['version']} -> "
            f"wget -qO- {install_prefix}/{m['target']} | bash",
            flush=True,
        )
    print("=" * 78, flush=True)


if __name__ == "__main__":
    main()
