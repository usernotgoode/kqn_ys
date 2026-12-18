"""艾环梦工地控制屏公网远程只读诊断抓错工具（经 119 云服务器 frp 私有隧道）。

特性：
- 严格只读：绝不修改现场配置、绝不触发任何设备动作、绝不重启服务。
- 脱离局域网：全程经由 119 跳板访问 frp 映射在 127.0.0.1 的私有端口，不依赖局域网 IP。
- 省流压缩：回传采用 gzip 压缩，单次抓错仅耗约 15~30 KB 4G 流量。

用法示例：
  # 1. 查看所有已接入的远程小屏在线状态与映射端口
  python deploy/fetch_diag.py list

  # 2. 只读抓取 dual01 诊断快照（健康状态、设备状态；传入 --pin 或 IHMENG_SCREEN_PIN 同时抓日志与 485 原始报文）
  python deploy/fetch_diag.py fetch --node dual01 --pin <锁屏密码>

  # 3. 顺带经隧道 SSH 抓取 Linux 系统日志与 USB 串口枚举（需本机配置免密或环境变量 IHMENG_SCREEN_SSH_PASSWORD）
  python deploy/fetch_diag.py fetch --node dual01 --pin <锁屏密码> --with-syslogs
"""
from __future__ import annotations

import argparse
import base64
from datetime import datetime
import gzip
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import zlib

TARGET_RE = re.compile(r"^(dual|air)([0-9]{2})$")


def compute_tunnel_ports(target: str, site: str = "") -> tuple[int, int]:
    m = TARGET_RE.match(target)
    if not m:
        raise SystemExit(f"无效节点名: {target}（示例：dual01、dual02、air01）")
    kind, num = m.group(1), int(m.group(2))
    if not site:
        if kind == "dual" and 1 <= num <= 5:
            base = 10000 + num * 100
            return base + 22, base + 80
        if kind == "air" and 1 <= num <= 3:
            base = 10500 + num * 100
            return base + 22, base + 82
    slot = zlib.crc32(f"{site}:{target}".encode("utf-8")) % 88
    base = 11000 + slot * 100
    web_off = 80 if kind == "dual" else 82
    return base + 22, base + web_off


def ssh_run_py(jump_host: str, py_code: str, args: list[str] | None = None, timeout: int = 30) -> str:
    b64 = base64.b64encode(py_code.encode("utf-8")).decode("ascii")
    arg_str = " ".join(subprocess.list2cmdline([a]) if os.name != "nt" else f"'{a}'" for a in (args or []))
    remote_cmd = f"echo {b64} | base64 -d | python3 - {arg_str}"
    cmd = ["ssh.exe" if os.name == "nt" else "ssh", "-n", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", jump_host, remote_cmd]
    proc = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout, check=False)
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", "replace").strip() or proc.stdout.decode("utf-8", "replace").strip()
        raise SystemExit(f"[远程调用失败 rc={proc.returncode}] {err}")
    return proc.stdout.decode("utf-8", "replace")


def cmd_list(jump_host: str) -> None:
    py = r"""
import base64, json, urllib.request
env = {}
with open("/home/zjs/ihmeng-ota/.env", "r", encoding="utf-8") as f:
    for line in f:
        line = line.strip()
        if "=" in line and not line.startswith("#"):
            k, v = line.split("=", 1)
            env[k.strip()] = v.strip()
pw = env.get("IHMENG_FRP_DASH_PASS", "")
auth = base64.b64encode(f"admin:{pw}".encode()).decode()
req = urllib.request.Request(
    "http://127.0.0.1:17500/api/proxy/tcp",
    headers={"Authorization": f"Basic {auth}"},
)
with urllib.request.urlopen(req, timeout=5) as resp:
    print(resp.read().decode("utf-8"))
"""
    raw = ssh_run_py(jump_host, py)
    data = json.loads(raw)
    proxies = data.get("proxies") or []
    if not proxies:
        print("当前暂无已注册的远程控制屏隧道。")
        return
    print(f"{'代理名称':<18} {'状态':<10} {'119内部端口':<12} {'最近上线':<22} {'今日流量(入/出)'}")
    print("-" * 86)
    for p in sorted(proxies, key=lambda x: x.get("name", "")):
        name = p.get("name", "")
        st = p.get("status", "")
        conf = p.get("conf") or {}
        rport = conf.get("remotePort", "-")
        last_on = p.get("lastStartTime", "-") or "-"
        tin = (p.get("todayTrafficIn") or 0) / 1024.0
        tout = (p.get("todayTrafficOut") or 0) / 1024.0
        print(f"{name:<18} {st:<10} 127.0.0.1:{str(rport):<6} {last_on:<22} {tin:.1f} KB / {tout:.1f} KB")


def fetch_http_diag(jump_host: str, web_port: int, pin: str) -> dict:
    py = r"""
import base64, gzip, http.cookiejar, json, sys, urllib.error, urllib.request

port = int(sys.argv[1])
pin = sys.argv[2] if len(sys.argv) > 2 else ""
base = f"http://127.0.0.1:{port}"
jar = http.cookiejar.CookieJar()
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))

def call(method, path, payload=None, csrf=None):
    headers = {}
    data = json.dumps(payload).encode("utf-8") if payload is not None else None
    if payload is not None:
        headers["Content-Type"] = "application/json"
    if csrf:
        headers["X-CSRFToken"] = csrf
    req = urllib.request.Request(base + path, data=data, headers=headers, method=method)
    try:
        with opener.open(req, timeout=8) as r:
            return r.status, json.loads(r.read().decode("utf-8", "replace"))
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")
    except Exception as e:
        return -1, str(e)

out = {"web_port": port}
out["health_code"], out["health"] = call("GET", "/api/health")
out["status_code"], out["status"] = call("GET", "/api/status")

if pin and out["status_code"] == 200 and isinstance(out["status"], dict):
    csrf = out["status"].get("csrf_token", "")
    uc, ub = call("POST", "/api/access", {"password": pin}, csrf=csrf)
    out["unlock_code"] = uc
    if uc == 200 and isinstance(ub, dict):
        csrf2 = ub.get("csrf_token", csrf)
        try:
            out["logs_code"], out["logs"] = call("GET", "/api/logs")
            out["wiretap_code"], out["wiretap"] = call("GET", "/api/debug/wiretap")
            out["equipment_code"], eq = call("GET", "/api/equipment")
            if isinstance(eq, dict):
                out["serial_ports"] = eq.get("serial_ports", [])
                out["enabled_devices"] = [
                    {"id": d.get("id"), "name": d.get("name"), "address": d.get("address"), "protocol": d.get("protocol") or d.get("protocol_id")}
                    for d in (eq.get("devices") or []) if d.get("enabled")
                ]
        finally:
            call("DELETE", "/api/access", csrf=csrf2)

raw = json.dumps(out, ensure_ascii=False).encode("utf-8")
gz = gzip.compress(raw, compresslevel=9)
print(base64.b64encode(gz).decode("ascii"))
"""
    b64_gz = ssh_run_py(jump_host, py, [str(web_port), pin]).strip()
    return json.loads(gzip.decompress(base64.b64decode(b64_gz)).decode("utf-8"))


def fetch_syslogs(node: str, password_env: str) -> str:
    pw = os.environ.get(password_env, "")
    env = os.environ.copy()
    ask_path: Path | None = None
    ssh_bin = "ssh.exe" if os.name == "nt" else "ssh"
    cmd = [ssh_bin, "-n", "-o", "ConnectTimeout=10"]
    if pw:
        fd, p = tempfile.mkstemp(prefix="ihmeng_diag_ask_", suffix=".cmd" if os.name == "nt" else ".sh")
        os.close(fd)
        ask_path = Path(p)
        if os.name == "nt":
            ask_path.write_text(f"@echo off\r\necho %{password_env}%\r\n", encoding="ascii")
        else:
            ask_path.write_text(f"#!/bin/sh\nprintf '%s\\n' \"${password_env}\"\n", encoding="utf-8")
            ask_path.chmod(0o700)
        env["SSH_ASKPASS"] = str(ask_path)
        env["SSH_ASKPASS_REQUIRE"] = "force"
        env.setdefault("DISPLAY", "1")
    else:
        cmd.extend(["-o", "BatchMode=yes"])

    remote = (
        f"echo '=== UPTIME & DISK ==='; uptime; df -h /opt; "
        f"echo '=== SERIAL BY-ID ==='; ls -la /dev/serial/by-id 2>&1 || true; "
        f"echo '=== SERVICE STATUS ==='; systemctl is-active ihmeng-{node}.service ihmeng-tunnel.service 2>&1 || true; "
        f"echo '=== JOURNALCTL LAST 40 ==='; journalctl -u ihmeng-{node}.service -n 40 --no-pager 2>&1 || true"
    )
    cmd.extend([node, remote])
    try:
        proc = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, env=env, timeout=25, check=False)
        return proc.stdout.decode("utf-8", "replace")
    finally:
        if ask_path:
            ask_path.unlink(missing_ok=True)


def print_summary(node: str, snap: dict) -> None:
    print("=" * 72)
    print(f"  远程只读诊断报告 · 节点: {node}")
    print("=" * 72)
    h = snap.get("health")
    print(f"[健康检查] HTTP {snap.get('health_code')} -> {json.dumps(h, ensure_ascii=False)}")

    st = snap.get("status")
    if isinstance(st, dict):
        dev = st.get("device") or st.get("identity") or {}
        print(f"[设备身份] 名称={dev.get('name')} | 编码={dev.get('code')} | 版本={st.get('version')} | 时间={st.get('server_time')}")
    if snap.get("serial_ports"):
        print(f"[串口配置] {json.dumps(snap['serial_ports'], ensure_ascii=False)}")
    if "enabled_devices" in snap:
        print(f"[已启用设备] 共 {len(snap['enabled_devices'])} 个: {json.dumps(snap['enabled_devices'], ensure_ascii=False)}")

    logs = snap.get("logs")
    if isinstance(logs, dict):
        items = logs.get("items") or []
        print(f"\n[诊断日志 /api/logs] 共 {len(items)} 条（显示最近 15 条）：")
        if not items:
            print("  (无诊断日志)")
        for it in items[:15]:
            flag = "ERROR" if it.get("error") else "INFO "
            print(f"  [{flag}] {it.get('at')} | {it.get('category')} | {it.get('subject')} -> {it.get('message')}")
    elif snap.get("logs_code"):
        print(f"\n[诊断日志] HTTP {snap.get('logs_code')}: {logs}")

    wt = snap.get("wiretap")
    if isinstance(wt, dict):
        frames = wt.get("items") or []
        print(f"\n[RS-485 实时抓包 /api/debug/wiretap] latest_seq={wt.get('latest_seq')}，返回 {len(frames)} 帧（显示最近 10 帧）：")
        if not frames:
            print("  (当前进程尚未产生 485 收发帧)")
        for fr in frames[:10]:
            err = f" ERR={fr.get('error')}" if fr.get("error") else ""
            print(f"  #{fr.get('seq')} {fr.get('at')} [{fr.get('port')}] {fr.get('duration_ms', 0):.1f}ms TX=[{fr.get('tx_hex')}] RX=[{fr.get('rx_hex')}]{err}")


def main() -> None:
    parser = argparse.ArgumentParser(description="艾环梦工地控制屏远程只读诊断抓错工具")
    parser.add_argument("--jump-host", default=os.environ.get("IHMENG_OTA_SSH_HOST", "119"), help="云端跳板机 SSH 别名，默认 119")
    sub = parser.add_subparsers(dest="cmd", required=True)

    sub.add_parser("list", help="列出当前在线/离线的所有远程控制屏隧道")

    p_fetch = sub.add_parser("fetch", help="只读抓取指定节点的运行状态、诊断日志与 485 报文")
    p_fetch.add_argument("--node", required=True, help="目标节点名，如 dual01、dual02、air01")
    p_fetch.add_argument("--site", default="", help="可选项目目录名（如 huyi01）")
    p_fetch.add_argument("--pin", default=os.environ.get("IHMENG_SCREEN_PIN", ""), help="可选锁屏密码（用于只读读取 /api/logs 与 /api/debug/wiretap，读完立即退出解锁）")
    p_fetch.add_argument("--with-syslogs", action="store_true", help="同时经隧道 SSH 拉取 journalctl 与串口枚举")
    p_fetch.add_argument("--ssh-password-env", default="IHMENG_SCREEN_SSH_PASSWORD", help="可选屏端 root SSH 密码环境变量名")
    p_fetch.add_argument("--save", default="", help="将完整 JSON 快照保存到指定路径")

    args = parser.parse_args()
    if args.cmd == "list":
        cmd_list(args.jump_host)
        return

    _, web_port = compute_tunnel_ports(args.node, site=args.site)
    snap = fetch_http_diag(args.jump_host, web_port, args.pin)
    if args.with_syslogs:
        snap["syslogs"] = fetch_syslogs(args.node, args.ssh_password_env)

    print_summary(args.node, snap)
    if args.with_syslogs and snap.get("syslogs"):
        print("\n[系统底层日志与串口]")
        print(snap["syslogs"])

    if args.save:
        out_path = Path(args.save)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(json.dumps(snap, ensure_ascii=False, indent=2), encoding="utf-8")
        print(f"\n[已保存] 完整诊断快照写入: {out_path}")
    else:
        ts = datetime.now().strftime("%Y%m%d-%H%M%S")
        tmp_out = Path(tempfile.gettempdir()) / f"ihmeng-diag-{args.node}-{ts}.json"
        tmp_out.write_text(json.dumps(snap, ensure_ascii=False, indent=2), encoding="utf-8")
        print(f"\n[已缓存] 完整快照路径: {tmp_out}")


if __name__ == "__main__":
    main()
