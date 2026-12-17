"""SSH 极速原生部署工具（零 Docker · 单文件 ~5MB · A/B 软链接原子切换 + 自动回滚）。"""
from __future__ import annotations

import argparse
from contextlib import contextmanager
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]

PRODUCTS = {
    "air": {
        "cn_name": "空气能控制系统",
        "slug": "air-energy",
        "port": 8082,
        "install_root": "/opt/ihmeng/air-energy",
        "service_name": "ihmeng-air-energy.service",
        "legacy_containers": "air-energy-cabinet-web-1 air-energy-cabinet-api-1",
        "legacy_updater": "air-energy-cabinet-updater.service",
    },
    "dual": {
        "cn_name": "双棚养生系统",
        "slug": "dual-shed",
        "port": 8080,
        "install_root": "/opt/ihmeng/dual-shed",
        "service_name": "ihmeng-dual-shed.service",
        "legacy_containers": "curing-screen-web-1 curing-screen-api-1",
        "legacy_updater": "curing-screen-updater.service",
    },
}


@contextmanager
def ssh_env(password_env: str):
    pw = os.environ.get(password_env, "")
    env = os.environ.copy()
    if not pw:
        yield env, False
        return
    # 先测试是否可免密公钥直连，若可免密则优先使用公钥
    yield env, True


def can_pubkey_login(target: str) -> bool:
    cmd = [
        "ssh.exe" if os.name == "nt" else "ssh",
        "-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=no",
        "-o", f"UserKnownHostsFile={'NUL' if os.name == 'nt' else '/dev/null'}",
        "-o", "ConnectTimeout=4",
        target, "true",
    ]
    res = subprocess.run(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False)
    return res.returncode == 0


def make_ssh_cmd(target: str, use_askpass: bool) -> list[str]:
    ssh_bin = "ssh.exe" if os.name == "nt" else "ssh"
    cmd = [
        ssh_bin, "-T",
        "-o", "StrictHostKeyChecking=no",
        "-o", f"UserKnownHostsFile={'NUL' if os.name == 'nt' else '/dev/null'}",
        "-o", "ConnectTimeout=10",
    ]
    if use_askpass:
        cmd.extend(["-o", "PreferredAuthentications=password,keyboard-interactive"])
    cmd.append(target)
    return cmd


@contextmanager
def askpass_wrap(target: str, password_env: str):
    if can_pubkey_login(target) or not os.environ.get(password_env):
        yield os.environ.copy(), False
        return
    fd, ask_str = tempfile.mkstemp(prefix="ihmeng_ask_", suffix=".cmd")
    os.close(fd)
    ask = Path(ask_str)
    ask.write_text(f"@echo off\r\necho %{password_env}%\r\n", encoding="ascii")
    env = os.environ.copy()
    env["SSH_ASKPASS"] = str(ask)
    env["SSH_ASKPASS_REQUIRE"] = "force"
    env.setdefault("DISPLAY", "1")
    try:
        yield env, True
    finally:
        ask.unlink(missing_ok=True)


def run_remote(target: str, script: str, env: dict, use_ask: bool) -> str:
    cmd = [*make_ssh_cmd(target, use_ask), "bash -s"]
    proc = subprocess.run(
        cmd,
        input=script.replace("\r\n", "\n").encode("utf-8"),
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        env=env,
        timeout=180,
        check=False,
    )
    out = proc.stdout.decode("utf-8", errors="replace")
    if proc.returncode != 0:
        raise SystemExit(f"[远程执行失败 rc={proc.returncode}]\n{out}")
    return out


def upload_stream(target: str, local_file: Path, remote_path: str, env: dict, use_ask: bool) -> None:
    cmd = [*make_ssh_cmd(target, use_ask), f"cat > '{remote_path}'"]
    with local_file.open("rb") as fh:
        proc = subprocess.run(cmd, stdin=fh, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, env=env, timeout=300, check=False)
    if proc.returncode != 0:
        raise SystemExit(f"[文件上传失败 rc={proc.returncode}]\n{proc.stdout.decode('utf-8', 'replace')}")


def sha256_of(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def deploy_one(key: str, target: str, version: str, switch_browser: bool, password_env: str) -> None:
    cfg = PRODUCTS[key]
    gz_file = ROOT / "bin" / f"{cfg['slug']}-linux-arm64.gz"
    raw_file = ROOT / "bin" / f"{cfg['slug']}-linux-arm64"
    if not gz_file.is_file() or not raw_file.is_file():
        print(f"[构建] 本地缺少 {gz_file.name}，正在执行交叉编译...", flush=True)
        subprocess.run([sys.executable, str(ROOT / "deploy/build.py"), "--product", key, "--target", "linux-arm64", "--version", version], check=True)

    expected_sha = sha256_of(raw_file)
    gz_mb = gz_file.stat().st_size / (1024 * 1024)

    with askpass_wrap(target, password_env) as (env, use_ask):
        remote_gz = f"/tmp/{cfg['slug']}-{version}.gz"
        print(f"[上传] {cfg['cn_name']} -> {target} ({gz_mb:.2f} MB Gzip 单文件包)...", flush=True)
        upload_stream(target, gz_file, remote_gz, env, use_ask)

        browser_snippet = f"""
# 为桌面用户生成/更新原生单文件客户端桌面启动图标（支持在屏端桌面一键打开双棚 8080 或空气能 8082）
DESK_USER=""
for U in curing cabinet peite ubuntu; do
  if id "$U" >/dev/null 2>&1 && [ -d "/home/$U" ]; then
    DESK_USER="$U"
    break
  fi
done

if [ -n "$DESK_USER" ]; then
  DESK_DIR="/home/$DESK_USER/Desktop"
  [ -d "/home/$DESK_USER/桌面" ] && DESK_DIR="/home/$DESK_USER/桌面"
  install -d -m 755 -o "$DESK_USER" -g "$DESK_USER" "$DESK_DIR"
  CHROME_BIN=$(command -v chromium || command -v chromium-browser || command -v google-chrome || echo "/usr/bin/chromium")
  DESK_FILE="$DESK_DIR/{cfg['cn_name']}.desktop"
  cat > "$DESK_FILE" <<DESKEOF
[Desktop Entry]
Version=1.0
Type=Application
Name={cfg['cn_name']}
Comment=艾环梦{cfg['cn_name']}
Exec=$CHROME_BIN --app=http://127.0.0.1:{cfg['port']} --user-data-dir=/home/$DESK_USER/.local/share/ihmeng-{cfg['slug']}-browser --class=ihmeng-{cfg['slug']} --start-maximized --no-first-run --no-default-browser-check
Terminal=false
Categories=Utility;
DESKEOF
  chown "$DESK_USER:$DESK_USER" "$DESK_FILE"
  chmod 755 "$DESK_FILE"
fi
"""
        if switch_browser:
            browser_snippet += f"""
# 刷新或拉起屏端桌面 Chromium 窗口展示当前系统
OLD_CHROME=$(pgrep -f "chromium.*--app=http://127.0.0.1:{cfg['port']}" | head -n1 || true)
if [ -n "$OLD_CHROME" ]; then
  kill -9 "$OLD_CHROME" || true
elif [ -n "$DESK_USER" ] && [ -S /tmp/.X11-unix/X0 ]; then
  pkill -9 -f "chromium.*--app=http://127.0.0.1:" || true
  UID_NUM=$(id -u "$DESK_USER")
  su - "$DESK_USER" -c "DISPLAY=:0 XDG_RUNTIME_DIR=/run/user/$UID_NUM setsid $CHROME_BIN --app=http://127.0.0.1:{cfg['port']} --user-data-dir=/home/$DESK_USER/.local/share/ihmeng-{cfg['slug']}-browser --class=ihmeng-{cfg['slug']} --start-maximized --no-first-run --no-default-browser-check >/dev/null 2>&1 < /dev/null &"
fi
"""

        install_script = f"""
set -euo pipefail
ROOT="{cfg['install_root']}"
SVC="{cfg['service_name']}"
PORT="{cfg['port']}"
VER="{version}"
EXPECTED_SHA="{expected_sha}"

# 1. 若端口被旧版 Docker 容器占用，安全停止旧容器（完整保留旧 /opt/*/data 数据不删除）
if command -v docker >/dev/null 2>&1; then
  for C in {cfg['legacy_containers']}; do
    if docker ps --format '{{{{.Names}}}}' | grep -qx "$C"; then
      echo "[迁移] 停止旧版 Docker 容器 $C（原数据目录完整保留）..."
      docker update --restart=no "$C" >/dev/null 2>&1 || true
      docker stop "$C" >/dev/null 2>&1 || true
    fi
  done
fi
if systemctl is-active --quiet "{cfg['legacy_updater']}" 2>/dev/null; then
  systemctl stop "{cfg['legacy_updater']}" || true
fi

# 2. 解压单文件可执行程序并校验 SHA-256
install -d -m 755 "$ROOT/bin" "$ROOT/data"
TARGET_BIN="$ROOT/bin/{cfg['slug']}-$VER"
gzip -dc "{remote_gz}" > "${{TARGET_BIN}}.tmp"
rm -f "{remote_gz}"
ACTUAL_SHA=$(sha256sum "${{TARGET_BIN}}.tmp" | awk '{{print $1}}')
if [ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]; then
  rm -f "${{TARGET_BIN}}.tmp"
  echo "ERROR: SHA-256 校验失败 ($ACTUAL_SHA != $EXPECTED_SHA)" >&2
  exit 2
fi
chmod 755 "${{TARGET_BIN}}.tmp"
mv -f "${{TARGET_BIN}}.tmp" "$TARGET_BIN"

# 3. 自动探测默认 RS-485 USB 串口（优先 FTDI/CH34x/CP210x by-id，排除 Quectel EC20）
DEF_PORT=""
for P in /dev/serial/by-id/*; do
  [ -e "$P" ] || continue
  case "$P" in
    *Quectel*|*EC20*|*quectel*) continue ;;
    *) DEF_PORT="$P"; break ;;
  esac
done

# 4. A/B 软链接备份与原子切换
if [ -L "$ROOT/current" ]; then
  PREV_TARGET=$(readlink -f "$ROOT/current" || true)
  if [ -n "$PREV_TARGET" ] && [ -f "$PREV_TARGET" ] && [ "$PREV_TARGET" != "$TARGET_BIN" ]; then
    ln -sfn "$PREV_TARGET" "$ROOT/previous"
  fi
fi
ln -sfn "$TARGET_BIN" "$ROOT/current.next"
mv -Tf "$ROOT/current.next" "$ROOT/current"

# 5. 写入原生 systemd 服务单元并启动
cat > "/etc/systemd/system/$SVC" <<EOF
[Unit]
Description=Ihmeng {cfg['cn_name']} Single-Binary Client
After=network.target

[Service]
Type=simple
WorkingDirectory=$ROOT
ExecStart=$ROOT/current --addr=127.0.0.1:$PORT --data-dir=$ROOT/data --install-root=$ROOT --service-name=$SVC --default-port=$DEF_PORT
Restart=always
RestartSec=2
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable "$SVC" >/dev/null 2>&1
systemctl restart "$SVC"

# 6. 健康自检与失败自动回滚保护（使用系统内置 python3 urllib，不依赖外部 curl）
HEALTH_OK=0
for i in $(seq 1 15); do
  if python3 -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:$PORT/api/health', timeout=2).read()" >/dev/null 2>&1; then
    HEALTH_OK=1
    break
  fi
  sleep 0.4
done

if [ "$HEALTH_OK" -ne 1 ]; then
  echo "[告警] 新版本健康检查未通过，触发自动回滚！" >&2
  if [ -L "$ROOT/previous" ]; then
    ln -sfn "$(readlink -f "$ROOT/previous")" "$ROOT/current"
    systemctl restart "$SVC"
  fi
  journalctl -u "$SVC" -n 30 --no-pager >&2
  exit 3
fi

{browser_snippet}

echo "=== DEPLOY SUCCESS ({cfg['cn_name']}) ==="
ls -lh "$TARGET_BIN"
python3 -c "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:$PORT/api/health', timeout=3).read().decode())"
"""
        print(run_remote(target, install_script, env, use_ask))


def main() -> None:
    parser = argparse.ArgumentParser(description="SSH 部署单文件客户端至 Linux 控制屏")
    parser.add_argument("--product", choices=["air", "dual", "all"], required=True)
    parser.add_argument("--host", required=True, help="目标屏 SSH 地址，如 root@192.168.31.215")
    parser.add_argument("--version", default="0.2.0")
    parser.add_argument("--switch-browser", action="store_true", help="将屏端桌面 Chromium 切换显示至当前产品端口")
    parser.add_argument("--password-env", default="IHMENG_SSH_PASSWORD")
    args = parser.parse_args()

    target = args.host if "@" in args.host else f"root@{args.host}"
    if args.product == "all":
        deploy_one("dual", target, args.version, False, args.password_env)
        deploy_one("air", target, args.version, args.switch_browser, args.password_env)
    else:
        deploy_one(args.product, target, args.version, args.switch_browser, args.password_env)


if __name__ == "__main__":
    main()
