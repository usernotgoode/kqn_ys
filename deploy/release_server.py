"""艾环梦公网 / 本地发布与一键在线安装服务器（按目标节点独立地址版）。

同时承担两项职责：
1. 提供按节点区分的一行在线安装引导脚本（/i、/i/dual01~dual04、/i/air01 等）与服务端密钥验证（POST /api/verify-key，带限流）。
2. 提供各节点独立的 OTA 版本清单（GET /releases/<target>/manifest.json）与带版本号不可变 .gz 单文件包下载。
"""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import hashlib
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import threading
import time
from urllib.parse import parse_qs, urlparse
import zlib

SCRIPT_DIR = Path(__file__).resolve().parent
ROOT = SCRIPT_DIR.parent
BIN_DIR = ROOT / "bin"

KEY_SALT = "ihmeng-install-v1"
DEFAULT_TARGETS = ("dual01", "dual02", "dual03", "dual04", "dual05", "air01")
TARGET_RE = re.compile(r"^(dual|air)([0-9]{2})$")
SITE_RE = re.compile(r"^[a-z][a-z0-9_-]{1,31}$")
RESERVED_SITES = {"server", "releases", "api", "i", "health", "tools"}
SAFE_GZ_RE = re.compile(r"^[a-z0-9][a-z0-9._-]*\.gz$")
SAFE_TOOL_RE = re.compile(r"^frpc-linux-(arm64|amd64)\.gz$")
HEX64_RE = re.compile(r"^[0-9a-f]{64}$")

# 密钥校验防爆破限流：单 IP 5 分钟内最多允许 10 次失败
RATE_LIMIT_WINDOW_SEC = 300
RATE_LIMIT_MAX_FAILS = 10


def target_to_product_slug(target: str) -> str | None:
    m = TARGET_RE.match(target)
    if not m:
        return None
    return "dual-shed" if m.group(1) == "dual" else "air-energy"


def compute_tunnel_ports(target: str, site: str = "") -> tuple[int, int] | None:
    """为各节点确定性分配 119 内部 127.0.0.1 映射端口 (ssh_port, web_port)，范围 10100~19899。"""
    m = TARGET_RE.match(target)
    if not m:
        return None
    kind, num = m.group(1), int(m.group(2))
    if not site:
        if kind == "dual" and 1 <= num <= 5:
            base = 10000 + num * 100
            return base + 22, base + 80
        if kind == "air" and 1 <= num <= 3:
            base = 10500 + num * 100
            return base + 22, base + 82
    # 多站点或扩展编号：映射到 11000~19800 区间内固定槽位（每槽 100 端口）
    slot = zlib.crc32(f"{site}:{target}".encode("utf-8")) % 88
    base = 11000 + slot * 100
    web_off = 80 if kind == "dual" else 82
    return base + 22, base + web_off


def compute_key_hash(plain_key: str) -> str:
    return hashlib.sha256(f"{KEY_SALT}:{plain_key}".encode("utf-8")).hexdigest()


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def detect_lan_ip() -> str:
    try:
        s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        try:
            s.connect(("192.168.31.215", 80))
            return s.getsockname()[0]
        finally:
            s.close()
    except Exception:
        return "127.0.0.1"


def resolve_install_script(explicit_path: str = "") -> Path:
    if explicit_path:
        p = Path(explicit_path)
        if p.is_file():
            return p
        raise SystemExit(f"指定的安装脚本不存在: {p}")
    for candidate in (SCRIPT_DIR / "install.sh", ROOT / "deploy" / "install.sh"):
        if candidate.is_file():
            return candidate
    raise SystemExit("未找到 install.sh 模板文件，请使用 --install-script 指定路径。")


def read_local_bin_manifest(target: str, base_url: str, default_version: str) -> dict | None:
    slug = target_to_product_slug(target)
    if not slug:
        return None
    gz_path = BIN_DIR / f"{slug}-linux-arm64.gz"
    raw_path = BIN_DIR / f"{slug}-linux-arm64"
    meta_path = BIN_DIR / f"{slug}-linux-arm64.meta.json"
    if not gz_path.is_file() or not raw_path.is_file():
        return None

    version = default_version
    digest = ""
    arch = "arm64"
    built_at = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    if meta_path.is_file():
        try:
            meta = json.loads(meta_path.read_text(encoding="utf-8"))
            if meta.get("version"):
                version = str(meta["version"]).strip()
            if meta.get("sha256"):
                digest = str(meta["sha256"]).strip().lower()
            if meta.get("arch"):
                arch = str(meta["arch"]).strip().lower()
            if meta.get("built_at"):
                built_at = str(meta["built_at"])
        except Exception:
            pass
    if not digest:
        digest = sha256_file(raw_path)

    versioned_name = f"{slug}-{version}-linux-{arch}.gz"
    return {
        "target": target,
        "product": slug,
        "arch": arch,
        "version": version,
        "sha256": digest,
        "filename": versioned_name,
        "download_url": f"{base_url.rstrip('/')}/releases/{target}/{versioned_name}",
        "size_bytes": gz_path.stat().st_size,
        "raw_bytes": raw_path.stat().st_size,
        "published_at": built_at,
    }


def resolve_site_dir(releases_dir: Path | None, site: str = "") -> Path | None:
    if not site:
        return releases_dir
    if releases_dir is None or site in RESERVED_SITES or not SITE_RE.match(site):
        return None
    ota_root = releases_dir.parent.resolve()
    cand = (ota_root / site).resolve()
    if cand.parent == ota_root and cand.is_dir():
        return cand
    rel_root = releases_dir.resolve()
    cand2 = (rel_root / site).resolve()
    if cand2.parent == rel_root and cand2.is_dir():
        return cand2
    return None


def discover_sites(releases_dir: Path | None) -> list[str]:
    if releases_dir is None:
        return []
    found: list[str] = []
    ota_root = releases_dir.parent.resolve()
    if ota_root.is_dir():
        for d in sorted(ota_root.iterdir()):
            if not d.is_dir() or d.name.startswith(".") or d.name in RESERVED_SITES or not SITE_RE.match(d.name):
                continue
            if any(sub.is_dir() and TARGET_RE.match(sub.name) for sub in d.iterdir()):
                found.append(d.name)
    return found


def read_releases_dir_manifest(releases_dir: Path, target: str, base_url: str, site: str = "") -> dict | None:
    slug = target_to_product_slug(target)
    if not slug:
        return None
    site_dir = resolve_site_dir(releases_dir, site)
    if site_dir is None:
        return None
    manifest_path = site_dir / target / "manifest.json"
    if not manifest_path.is_file():
        return None
    try:
        data = json.loads(manifest_path.read_text(encoding="utf-8"))
    except Exception:
        return None
    if not isinstance(data, dict) or not data.get("version") or not data.get("sha256"):
        return None
    url_prefix = f"releases/{site}/{target}" if site else f"releases/{target}"
    fname = str(data.get("filename") or "").strip()
    if fname:
        data["download_url"] = f"{base_url.rstrip('/')}/{url_prefix}/{fname}"
    elif data.get("download_url") and base_url:
        dl = str(data["download_url"]).strip()
        if dl.startswith("/"):
            data["download_url"] = f"{base_url.rstrip('/')}{dl}"
    if site:
        data.setdefault("site", site)
    data.setdefault("target", target)
    data.setdefault("product", slug)
    data.setdefault("arch", "arm64")
    return data


def render_install_script(
    script_path: Path,
    base_url: str,
    preset_target: str = "",
    fallback_key_hash: str = "",
    preset_site: str = "",
) -> bytes:
    script_text = script_path.read_text(encoding="utf-8").replace("\r\n", "\n")
    script_text = script_text.replace("__IHMENG_BASE_URL__", base_url.rstrip("/"))
    script_text = script_text.replace("__IHMENG_SITE__", preset_site, 1)
    script_text = script_text.replace("__IHMENG_TARGET__", preset_target, 1)
    script_text = script_text.replace("__IHMENG_KEY_HASH__", fallback_key_hash)
    return script_text.encode("utf-8")


def list_known_targets(releases_dir: Path | None, site: str = "") -> list[str]:
    found = list(DEFAULT_TARGETS)
    site_dir = resolve_site_dir(releases_dir, site)
    if site_dir and site_dir.is_dir():
        for d in sorted(site_dir.iterdir()):
            if d.is_dir() and TARGET_RE.match(d.name) and d.name not in found:
                found.append(d.name)
    return found


def make_handler(
    script_path: Path,
    expected_hash: str,
    default_version: str,
    public_url: str = "",
    releases_dir: Path | None = None,
    frp_token: str = "",
    tools_dir: Path | None = None,
):
    lock = threading.Lock()
    valid_tokens: dict[str, float] = {}
    fail_records: dict[str, list[float]] = {}

    class ReleaseHandler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, fmt: str, *args) -> None:
            ts = datetime.now().strftime("%Y-%m-%d %H:%M:%S")
            print(f"[{ts}] {self._client_ip()} {fmt % args}", flush=True)

        def _client_ip(self) -> str:
            xff = self.headers.get("X-Forwarded-For", "")
            if xff:
                return xff.split(",", 1)[0].strip()
            xri = self.headers.get("X-Real-IP", "").strip()
            if xri:
                return xri
            return self.address_string()

        def _base_url(self) -> str:
            if public_url:
                return public_url.rstrip("/")
            proto = (self.headers.get("X-Forwarded-Proto") or "http").split(",", 1)[0].strip().lower()
            if proto not in ("http", "https"):
                proto = "http"
            host = (
                self.headers.get("X-Forwarded-Host")
                or self.headers.get("Host")
                or f"127.0.0.1:{self.server.server_port}"
            ).split(",", 1)[0].strip()
            return f"{proto}://{host}"

        def _send_bytes(
            self,
            code: int,
            content_type: str,
            raw: bytes,
            cache_control: str = "no-store, no-cache, must-revalidate",
            head_only: bool = False,
        ) -> None:
            self.send_response(code)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(raw)))
            self.send_header("Cache-Control", cache_control)
            self.send_header("X-Content-Type-Options", "nosniff")
            self.end_headers()
            if not head_only:
                self.wfile.write(raw)

        def _send_json(self, code: int, payload: dict, head_only: bool = False) -> None:
            raw = json.dumps(payload, ensure_ascii=False, indent=2).encode("utf-8")
            self._send_bytes(code, "application/json; charset=utf-8", raw, head_only=head_only)

        def _check_rate_limited(self, ip: str) -> bool:
            now = time.time()
            with lock:
                hist = [t for t in fail_records.get(ip, []) if now - t < RATE_LIMIT_WINDOW_SEC]
                fail_records[ip] = hist
                return len(hist) >= RATE_LIMIT_MAX_FAILS

        def _record_fail(self, ip: str) -> None:
            now = time.time()
            with lock:
                hist = [t for t in fail_records.get(ip, []) if now - t < RATE_LIMIT_WINDOW_SEC]
                hist.append(now)
                fail_records[ip] = hist

        def _clear_fails(self, ip: str) -> None:
            with lock:
                fail_records.pop(ip, None)

        def _is_valid_install_token(self) -> bool:
            tok = (self.headers.get("X-Install-Token") or "").strip()
            if not tok:
                return False
            now = time.time()
            with lock:
                exp = valid_tokens.get(tok, 0.0)
                return exp > now

        def _get_manifest(self, target: str, site: str = "") -> dict | None:
            base = self._base_url()
            if releases_dir is not None:
                return read_releases_dir_manifest(releases_dir, target, base, site=site)
            if site:
                return None
            return read_local_bin_manifest(target, base, default_version)

        def _resolve_gz_path(self, target: str, fname: str, site: str = "") -> Path | None:
            slug = target_to_product_slug(target)
            if not slug or not SAFE_GZ_RE.match(fname):
                return None
            if releases_dir is not None:
                site_dir = resolve_site_dir(releases_dir, site)
                if site_dir is None:
                    return None
                candidate = (site_dir / target / fname).resolve()
                expected_parent = (site_dir / target).resolve()
                if candidate.parent != expected_parent or not candidate.is_file():
                    return None
                return candidate
            if site:
                return None
            if fname.startswith(f"{slug}-") and fname.endswith("-linux-arm64.gz"):
                local_gz = BIN_DIR / f"{slug}-linux-arm64.gz"
                return local_gz if local_gz.is_file() else None
            return None

        def _health_payload(self) -> dict:
            targets = list_known_targets(releases_dir)
            versions: dict[str, str | None] = {}
            for t in targets:
                m = self._get_manifest(t)
                versions[t] = m["version"] if m else None
            payload: dict = {
                "ok": True,
                "mode": "releases-dir" if releases_dir is not None else "local-bin",
                "targets": versions,
            }
            sites = discover_sites(releases_dir)
            if sites:
                site_map: dict[str, dict[str, str | None]] = {}
                for s in sites:
                    s_targets = list_known_targets(releases_dir, site=s)
                    s_vers: dict[str, str | None] = {}
                    for t in s_targets:
                        m = self._get_manifest(t, site=s)
                        if m:
                            s_vers[t] = m["version"]
                    site_map[s] = s_vers
                payload["sites"] = site_map
            return payload

        def do_POST(self) -> None:
            path = self.path.split("?", 1)[0]
            if path == "/api/verify-key":
                ip = self._client_ip()
                if self._check_rate_limited(ip):
                    self._send_json(429, {"ok": False, "message": "尝试次数过多，请 5 分钟后再试"})
                    return
                length = int(self.headers.get("Content-Length", "0") or "0")
                raw = self.rfile.read(min(length, 4096))
                try:
                    body = json.loads(raw.decode("utf-8"))
                    key = str(body.get("key", ""))
                except Exception:
                    self._send_json(400, {"ok": False, "message": "请求格式无效"})
                    return
                got_hash = compute_key_hash(key)
                if hmac.compare_digest(got_hash, expected_hash):
                    self._clear_fails(ip)
                    tok = secrets.token_urlsafe(24)
                    now = time.time()
                    with lock:
                        expired = [k for k, exp in valid_tokens.items() if exp < now]
                        for k in expired:
                            valid_tokens.pop(k, None)
                        valid_tokens[tok] = now + 1800
                    self._send_json(200, {"ok": True, "token": tok})
                else:
                    self._record_fail(ip)
                    self._send_json(403, {"ok": False, "message": "安装密钥错误"})
                return
            self._send_json(404, {"error": "not_found"})

        def do_HEAD(self) -> None:
            self._handle_get(head_only=True)

        def do_GET(self) -> None:
            self._handle_get(head_only=False)

        def _handle_get(self, head_only: bool) -> None:
            path = self.path.split("?", 1)[0].rstrip("/") or "/"

            if path == "/health":
                self._send_json(200, self._health_payload(), head_only=head_only)
                return

            if path == "/api/tunnel-config":
                if not self._is_valid_install_token():
                    self._send_json(403, {"enabled": False, "error": "unauthorized"}, head_only=head_only)
                    return
                if not frp_token or tools_dir is None:
                    self._send_json(200, {"enabled": False}, head_only=head_only)
                    return
                qs = parse_qs(urlparse(self.path).query)
                target = (qs.get("target") or [""])[0].strip()
                site = (qs.get("site") or [""])[0].strip()
                arch = (qs.get("arch") or ["arm64"])[0].strip()
                if arch not in ("arm64", "amd64") or not TARGET_RE.match(target):
                    self._send_json(400, {"enabled": False, "error": "invalid_params"}, head_only=head_only)
                    return
                if site and resolve_site_dir(releases_dir, site) is None:
                    self._send_json(400, {"enabled": False, "error": "invalid_site"}, head_only=head_only)
                    return
                ports = compute_tunnel_ports(target, site=site)
                if not ports:
                    self._send_json(400, {"enabled": False, "error": "invalid_target"}, head_only=head_only)
                    return
                frpc_gz = tools_dir / f"frpc-linux-{arch}.gz"
                frpc_sha_file = tools_dir / f"frpc-linux-{arch}.sha256"
                if not frpc_gz.is_file() or not frpc_sha_file.is_file():
                    self._send_json(200, {"enabled": False, "reason": "frpc_binary_missing"}, head_only=head_only)
                    return
                base = self._base_url()
                parsed_base = urlparse(base)
                server_addr = parsed_base.hostname or "ota.ihmeng.cn"
                server_port = parsed_base.port or (443 if parsed_base.scheme == "https" else 80)
                proto = "wss" if parsed_base.scheme == "https" else "websocket"
                proxy_prefix = f"{site}-{target}" if site else target
                self._send_json(
                    200,
                    {
                        "enabled": True,
                        "server_addr": server_addr,
                        "server_port": server_port,
                        "protocol": proto,
                        "token": frp_token,
                        "proxy_prefix": proxy_prefix,
                        "ssh_remote_port": ports[0],
                        "web_remote_port": ports[1],
                        "frpc_url": f"{base}/tools/frpc-linux-{arch}.gz",
                        "frpc_sha256": frpc_sha_file.read_text(encoding="utf-8").strip().lower(),
                    },
                    head_only=head_only,
                )
                return

            parts_top = [p for p in path.split("/") if p]
            if len(parts_top) == 2 and parts_top[0] == "tools" and tools_dir is not None:
                tfname = parts_top[1]
                if SAFE_TOOL_RE.match(tfname):
                    tpath = (tools_dir / tfname).resolve()
                    if tpath.parent == tools_dir.resolve() and tpath.is_file():
                        size = tpath.stat().st_size
                        self.send_response(200)
                        self.send_header("Content-Type", "application/gzip")
                        self.send_header("Content-Length", str(size))
                        self.send_header("Cache-Control", "public, max-age=31536000, immutable")
                        self.send_header("X-Content-Type-Options", "nosniff")
                        self.end_headers()
                        if not head_only:
                            with tpath.open("rb") as fh:
                                shutil.copyfileobj(fh, self.wfile, length=262144)
                        return

            # 1. 一键安装脚本入口：
            #    /i, /install.sh -> 交互菜单选择节点
            #    /i/dual01 .. /i/dual99, /i/air01 .. /i/air99 -> 节点专属安装
            #    兼容简写: /i/dual -> dual01, /i/air -> air01
            if path in ("/i", "/install.sh"):
                raw = render_install_script(script_path, self._base_url(), "", fallback_key_hash="")
                self._send_bytes(200, "text/x-shellscript; charset=utf-8", raw, head_only=head_only)
                return

            parts = [p for p in path.split("/") if p]
            if len(parts) == 2 and parts[0] == "i":
                alias = {"dual": "dual01", "air": "air01"}.get(parts[1], parts[1])
                if TARGET_RE.match(alias):
                    raw = render_install_script(script_path, self._base_url(), alias, fallback_key_hash="")
                    self._send_bytes(200, "text/x-shellscript; charset=utf-8", raw, head_only=head_only)
                    return
                if resolve_site_dir(releases_dir, parts[1]) is not None:
                    raw = render_install_script(script_path, self._base_url(), "", fallback_key_hash="", preset_site=parts[1])
                    self._send_bytes(200, "text/x-shellscript; charset=utf-8", raw, head_only=head_only)
                    return

            if len(parts) == 3 and parts[0] == "i":
                site = parts[1]
                alias = {"dual": "dual01", "air": "air01"}.get(parts[2], parts[2])
                if resolve_site_dir(releases_dir, site) is not None and TARGET_RE.match(alias):
                    raw = render_install_script(script_path, self._base_url(), alias, fallback_key_hash="", preset_site=site)
                    self._send_bytes(200, "text/x-shellscript; charset=utf-8", raw, head_only=head_only)
                    return

            # 2. 节点独立发布目录：/releases/<target>/... 与项目目录 /releases/<site>/<target>/...
            if parts and parts[0] == "releases" and len(parts) in (3, 4):
                if len(parts) == 3:
                    site = ""
                    target = {"dual-shed": "dual01", "air-energy": "air01"}.get(parts[1], parts[1])
                    fname = parts[2]
                else:
                    site = parts[1]
                    target = {"dual-shed": "dual01", "air-energy": "air01"}.get(parts[2], parts[2])
                    fname = parts[3]
                if (not site or resolve_site_dir(releases_dir, site) is not None) and TARGET_RE.match(target):
                    if fname == "manifest.json":
                        manifest = self._get_manifest(target, site=site)
                        if not manifest:
                            label = f"{site}/{target}" if site else target
                            self._send_json(404, {"error": f"{label} 尚未发布版本"}, head_only=head_only)
                            return
                        self._send_json(200, manifest, head_only=head_only)
                        return

                    gz_path = self._resolve_gz_path(target, fname, site=site)
                    if gz_path is not None:
                        size = gz_path.stat().st_size
                        self.send_response(200)
                        self.send_header("Content-Type", "application/gzip")
                        self.send_header("Content-Length", str(size))
                        self.send_header("Cache-Control", "public, max-age=31536000, immutable")
                        self.send_header("X-Content-Type-Options", "nosniff")
                        self.end_headers()
                        if not head_only:
                            with gz_path.open("rb") as fh:
                                shutil.copyfileobj(fh, self.wfile, length=262144)
                        return

            self._send_json(404, {"error": "not_found"}, head_only=head_only)

    return ReleaseHandler


def main() -> None:
    parser = argparse.ArgumentParser(description="艾环梦公网 / 本地发布与一键在线安装服务器")
    parser.add_argument("--host", default=os.environ.get("IHMENG_OTA_HOST", "0.0.0.0"), help="监听地址")
    parser.add_argument("--port", type=int, default=int(os.environ.get("IHMENG_OTA_PORT", "9000")), help="监听端口")
    parser.add_argument("--version", default="0.2.0", help="本地模式缺少 .meta.json 时的回退版本号")
    parser.add_argument("--key", default=os.environ.get("IHMENG_INSTALL_KEY", ""), help="安装密钥明文（仅运行时内存计算摘要）")
    parser.add_argument("--key-hash", default=os.environ.get("IHMENG_INSTALL_KEY_HASH", ""), help="安装密钥加盐 SHA-256 摘要")
    parser.add_argument("--public-url", default=os.environ.get("IHMENG_PUBLIC_URL", ""), help="公网基础地址，如 https://ota.ihmeng.cn")
    parser.add_argument("--releases-dir", default=os.environ.get("IHMENG_RELEASES_DIR", ""), help="云端发布目录（按节点存储）")
    parser.add_argument("--install-script", default=os.environ.get("IHMENG_INSTALL_SCRIPT", ""), help="install.sh 模板路径")
    parser.add_argument("--frp-token", default=os.environ.get("IHMENG_FRP_TOKEN", ""), help="frp 隧道鉴权 Token（可选，配置后随首装自动下发）")
    parser.add_argument("--tools-dir", default=os.environ.get("IHMENG_TOOLS_DIR", ""), help="frpc 等辅助工具包目录")
    args = parser.parse_args()

    script_path = resolve_install_script(args.install_script)
    releases_dir = Path(args.releases_dir).resolve() if args.releases_dir else None
    tools_dir = Path(args.tools_dir).resolve() if args.tools_dir else (releases_dir.parent / "tools" if releases_dir else None)
    if tools_dir is not None and not tools_dir.is_dir():
        tools_dir = None
    frp_token = args.frp_token.strip()

    if args.key_hash:
        expected_hash = args.key_hash.strip().lower()
        if not HEX64_RE.match(expected_hash):
            raise SystemExit("IHMENG_INSTALL_KEY_HASH / --key-hash 必须是 64 位十六进制 SHA-256 摘要。")
    elif args.key:
        expected_hash = compute_key_hash(args.key)
    else:
        raise SystemExit("必须通过环境变量 IHMENG_INSTALL_KEY_HASH / IHMENG_INSTALL_KEY（或 --key-hash / --key）提供安装验证密钥。")

    base = args.public_url.rstrip("/") if args.public_url else f"http://{detect_lan_ip()}:{args.port}"
    print("=" * 72, flush=True)
    print(f"  艾环梦发布与一键安装服务器已启动: {args.host}:{args.port}", flush=True)
    print(f"  对外地址: {base}", flush=True)
    print(f"  产物来源: {releases_dir if releases_dir else BIN_DIR}", flush=True)
    print("  实屏一行安装命令：", flush=True)
    print(f"    通用选单: wget -qO- {base}/i | bash", flush=True)
    for t in DEFAULT_TARGETS:
        print(f"    {t:8s}: wget -qO- {base}/i/{t} | bash", flush=True)
    print("=" * 72, flush=True)

    srv = ThreadingHTTPServer(
        (args.host, args.port),
        make_handler(
            script_path,
            expected_hash,
            args.version,
            args.public_url,
            releases_dir,
            frp_token=frp_token,
            tools_dir=tools_dir,
        ),
    )
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        print("\n[停止] 发布服务器已关闭。")


if __name__ == "__main__":
    main()
