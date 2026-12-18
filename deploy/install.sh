#!/usr/bin/env bash
# 艾环梦控制系统 Linux 控制屏一键在线安装脚本（按目标节点独立安装版）
# 支持按节点安装：dual01~dual05（双棚养生系统）与 air01（空气能控制系统），并支持按项目目录（如 huyi01）隔离
# 单屏独占时双棚默认 8080、空气能默认 8082；同机安装多个节点时自动错开端口并隔离数据目录
# 纯 Go 单文件 + 原生 systemd 守护 + 单系统原生 --app 桌面快捷方式与开机自启
set -euo pipefail

BASE_URL="${IHMENG_BASE_URL:-__IHMENG_BASE_URL__}"
PRESET_SITE="${IHMENG_SITE:-__IHMENG_SITE__}"
PRESET_TARGET="${IHMENG_TARGET:-__IHMENG_TARGET__}"
SITE_SLUG=""
case "$PRESET_SITE" in
  ""|"__IHMENG_"*"SITE__") SITE_SLUG="" ;;
  *) SITE_SLUG="$PRESET_SITE" ;;
esac
KEY_SALT="ihmeng-install-v1"
FALLBACK_KEY_HASH="__IHMENG_KEY_HASH__"
INSTALL_TOKEN=""
CUSTOM_PORT="${IHMENG_PORT:-}"
CUSTOM_SITE_NAME="${IHMENG_SITE_NAME:-}"

SELF_PATH="${BASH_SOURCE[0]:-}"
cleanup() {
  if [ -n "$SELF_PATH" ] && [[ "$SELF_PATH" == /tmp/* ]]; then
    rm -f "$SELF_PATH" 2>/dev/null || true
  fi
}
trap cleanup EXIT

echo "========================================================"
echo "  艾环梦控制系统 · 一键原生安装"
echo "  安装源: ${BASE_URL}${SITE_SLUG:+ (项目: ${SITE_SLUG})}"
echo "========================================================"

if [ "$(id -u)" -ne 0 ]; then
  echo "[错误] 请先切换到 root 权限再运行（例如执行 su - 后再运行本命令）。" >&2
  exit 1
fi

ARCH="$(uname -m)"
case "$ARCH" in
  aarch64|arm64) ARCH_SLUG="arm64" ;;
  x86_64|amd64)  ARCH_SLUG="amd64" ;;
  *)
    echo "[错误] 不支持的 CPU 架构: $ARCH" >&2
    exit 1
    ;;
esac

if ! command -v python3 >/dev/null 2>&1; then
  echo "[错误] 缺少系统内置 python3，无法执行校验与安装。" >&2
  exit 1
fi

# ----------------------------------------------------------------------
# 1. 安装密钥验证（隐藏输入，最多 3 次机会；公网强制服务端校验）
# ----------------------------------------------------------------------
verify_key_once() {
  local input_key="$1"
  python3 - "$BASE_URL" "$input_key" "$KEY_SALT" "$FALLBACK_KEY_HASH" <<'PY'
import hashlib, hmac, json, re, sys, urllib.error, urllib.request

base_url, key, salt, fallback_hash = sys.argv[1:5]
if base_url.startswith("http://") or base_url.startswith("https://"):
    url = base_url.rstrip("/") + "/api/verify-key"
    req = urllib.request.Request(
        url,
        data=json.dumps({"key": key}).encode("utf-8"),
        headers={"Content-Type": "application/json", "Cache-Control": "no-cache"},
        method="POST",
    )
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            data = json.loads(resp.read().decode("utf-8", "replace"))
            if resp.status == 200 and data.get("ok"):
                print(data.get("token", ""))
                sys.exit(0)
            sys.exit(1)
    except urllib.error.HTTPError as e:
        if e.code == 429:
            sys.exit(3)
        if e.code in (401, 403):
            sys.exit(1)
        if e.code not in (404, 405):
            sys.exit(2)
    except Exception:
        sys.exit(2)

if re.fullmatch(r"[0-9a-fA-F]{64}", fallback_hash):
    digest = hashlib.sha256(f"{salt}:{key}".encode("utf-8")).hexdigest()
    if hmac.compare_digest(digest, fallback_hash.lower()):
        print("local-verified")
        sys.exit(0)
    sys.exit(1)
sys.exit(2)
PY
}

VERIFIED=0
for ATTEMPT in 1 2 3; do
  INPUT_KEY=""
  if [ -n "${IHMENG_INSTALL_KEY:-}" ]; then
    INPUT_KEY="$IHMENG_INSTALL_KEY"
  else
    read -rs -p "请输入安装验证密钥（第 ${ATTEMPT}/3 次）: " INPUT_KEY < /dev/tty
    echo ""
  fi
  set +e
  TOKEN_OUT="$(verify_key_once "$INPUT_KEY")"
  RC=$?
  set -e
  if [ "$RC" -eq 0 ]; then
    INSTALL_TOKEN="$TOKEN_OUT"
    VERIFIED=1
    break
  elif [ "$RC" -eq 3 ]; then
    echo "[终止] 密钥尝试过于频繁，请稍后再试。" >&2
    exit 1
  elif [ "$RC" -eq 2 ]; then
    echo "[错误] 无法连接安装服务器 ${BASE_URL}（请检查网络、DNS、系统时间或 CA 证书）。" >&2
    exit 1
  else
    echo "[提示] 密钥验证失败。"
    if [ -n "${IHMENG_INSTALL_KEY:-}" ]; then
      exit 1
    fi
  fi
done

if [ "$VERIFIED" -ne 1 ]; then
  echo "[终止] 密钥连续错误 3 次，已取消安装。" >&2
  exit 1
fi
echo "[通过] 安装密钥验证成功。"

# ----------------------------------------------------------------------
# 2. 确定目标节点（支持预设 /i/dual01、/i/dual02、/i/air01 等，或交互选择）
# ----------------------------------------------------------------------
TARGET=""
case "$PRESET_TARGET" in
  ""|"__IHMENG_"*"TARGET__")
    echo ""
    echo "请选择本屏要安装的控制系统节点："
    echo "  1) dual01 - 双棚养生系统 1号（一号养生棚）"
    echo "  2) dual02 - 双棚养生系统 2号（二号养生棚）"
    echo "  3) dual03 - 双棚养生系统 3号（三号养生棚）"
    echo "  4) dual04 - 双棚养生系统 4号（四号养生棚）"
    echo "  5) dual05 - 双棚养生系统 5号（五号养生棚）"
    echo "  6) air01  - 空气能控制系统"
    while true; do
      read -r -p "请输入编号 [1-6] 或节点名（如 dual01~dual05 / air01）: " CHOICE < /dev/tty
      case "$CHOICE" in
        1|dual01|dual) TARGET="dual01"; break ;;
        2|dual02)      TARGET="dual02"; break ;;
        3|dual03)      TARGET="dual03"; break ;;
        4|dual04)      TARGET="dual04"; break ;;
        5|dual05)      TARGET="dual05"; break ;;
        6|air01|air)   TARGET="air01"; break ;;
        *)
          if [[ "$CHOICE" =~ ^(dual|air)[0-9]{2}$ ]]; then
            TARGET="$CHOICE"
            break
          fi
          echo "[提示] 请输入 1~6 或有效节点名（dual01~dual05、air01）。"
          ;;
      esac
    done
    ;;
  dual|dual-shed) TARGET="dual01" ;;
  air|air-energy) TARGET="air01" ;;
  *) TARGET="$PRESET_TARGET" ;;
esac

if [[ "$TARGET" =~ ^dual([0-9]{2})$ ]]; then
  NUM_STR="${BASH_REMATCH[1]}"
  NUM_INT=$((10#$NUM_STR))
  case "$NUM_INT" in
    1) SHED_CN="一号养生棚" ;;
    2) SHED_CN="二号养生棚" ;;
    3) SHED_CN="三号养生棚" ;;
    4) SHED_CN="四号养生棚" ;;
    5) SHED_CN="五号养生棚" ;;
    6) SHED_CN="六号养生棚" ;;
    7) SHED_CN="七号养生棚" ;;
    8) SHED_CN="八号养生棚" ;;
    9) SHED_CN="九号养生棚" ;;
    10) SHED_CN="十号养生棚" ;;
    *) SHED_CN="${NUM_INT}号养生棚" ;;
  esac
  SLUG="dual-shed"
  CN_NAME="双棚养生系统"
  DISPLAY_NAME="${CUSTOM_SITE_NAME:-${SHED_CN}}"
  SITE_NAME_VALUE="${CUSTOM_SITE_NAME:-${SHED_CN}}"
  DEFAULT_PORT_NUM="8080"
  LEGACY_CONTAINERS="curing-screen-web-1 curing-screen-api-1"
  LEGACY_UPDATER="curing-screen-updater.service"
  OLD_AUTOSTART="curing-screen.desktop"
elif [[ "$TARGET" =~ ^air([0-9]{2})$ ]]; then
  NUM_STR="${BASH_REMATCH[1]}"
  NUM_INT=$((10#$NUM_STR))
  SLUG="air-energy"
  CN_NAME="空气能控制系统"
  if [ "$NUM_INT" -eq 1 ]; then
    DISPLAY_NAME="${CUSTOM_SITE_NAME:-空气能控制系统}"
  else
    DISPLAY_NAME="${CUSTOM_SITE_NAME:-空气能控制系统(${NUM_INT}号)}"
  fi
  SITE_NAME_VALUE=""
  DEFAULT_PORT_NUM="8082"
  LEGACY_CONTAINERS="air-energy-cabinet-web-1 air-energy-cabinet-api-1"
  LEGACY_UPDATER="air-energy-cabinet-updater.service"
  OLD_AUTOSTART="air-energy-cabinet.desktop"
else
  echo "[错误] 无效的目标节点标识: ${TARGET}（支持 dual01~dual99、air01~air99）。" >&2
  exit 1
fi

ROOT="/opt/ihmeng/${TARGET}"
SVC="ihmeng-${TARGET}.service"
if [ -n "$SITE_SLUG" ]; then
  MANIFEST_URL="${BASE_URL%/}/releases/${SITE_SLUG}/${TARGET}/manifest.json"
else
  MANIFEST_URL="${BASE_URL%/}/releases/${TARGET}/manifest.json"
fi

# ----------------------------------------------------------------------
# 3. 端口自动分配（独立屏始终使用默认端口 8080/8082；同机多实例自动顺延防冲突）
# ----------------------------------------------------------------------
PORT="$(python3 - "$SVC" "$SLUG" "$DEFAULT_PORT_NUM" "$CUSTOM_PORT" <<'PY'
import glob, re, socket, sys
from pathlib import Path

svc_name, slug, default_port_s, custom_port_s = sys.argv[1:5]
default_port = int(default_port_s)

if custom_port_s:
    p = int(custom_port_s)
    if not (1024 <= p <= 65535):
        raise SystemExit(f"端口无效: {p}")
    print(p)
    sys.exit(0)

# 若本节点 systemd 服务已存在，沿用原端口保持幂等
self_unit = Path(f"/etc/systemd/system/{svc_name}")
if self_unit.is_file():
    m = re.search(r"--addr=127\.0\.0\.1:(\d+)", self_unit.read_text(encoding="utf-8", errors="ignore"))
    if m:
        print(int(m.group(1)))
        sys.exit(0)

# 收集本机其他 ihmeng-* 服务已声明占用的端口
claimed = set()
for pth in glob.glob("/etc/systemd/system/ihmeng-*.service"):
    if Path(pth).name == svc_name:
        continue
    try:
        txt = Path(pth).read_text(encoding="utf-8", errors="ignore")
        for m in re.finditer(r"--addr=127\.0\.0\.1:(\d+)", txt):
            claimed.add(int(m.group(1)))
    except Exception:
        pass

def port_busy(port: int) -> bool:
    if port in claimed:
        return True
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.settimeout(0.3)
    try:
        return s.connect_ex(("127.0.0.1", port)) == 0
    finally:
        s.close()

# 同机安装时：双棚优先 8080 -> 8081 -> 8083..（避开空气能默认 8082）
if slug == "dual-shed":
    candidates = [8080, 8081, *range(8083, 8100)]
else:
    candidates = [8082, *range(8083, 8100)]

# 若本机没有其他 ihmeng-* 服务且默认端口只是被旧版 Docker 占用，仍保留默认端口以便后续停旧迁移
if default_port not in claimed and not claimed:
    print(default_port)
    sys.exit(0)

for cand in candidates:
    if not port_busy(cand):
        print(cand)
        sys.exit(0)

raise SystemExit("未找到可用本地端口（8080-8099 均已占用）")
PY
)"

# ----------------------------------------------------------------------
# 4. 环境预检与默认 RS-485 串口探测（同机已有其他节点占用同一串口时自动隔离）
# ----------------------------------------------------------------------
AVAIL_KB="$(df -Pk /opt 2>/dev/null | awk 'NR==2 {print $4}' || echo 0)"
if [ "${AVAIL_KB:-0}" -lt 102400 ]; then
  echo "[错误] /opt 剩余磁盘空间不足 100 MB（当前约 $((AVAIL_KB/1024)) MB）。" >&2
  exit 1
fi

DEF_PORT=""
for P in /dev/serial/by-id/*; do
  [ -e "$P" ] || continue
  case "$P" in
    *Quectel*|*EC20*|*quectel*) continue ;;
    *) DEF_PORT="$P"; break ;;
  esac
done

ISOLATE_SERIAL="${IHMENG_ISOLATED:-0}"
if [ -n "$DEF_PORT" ] && [ "$ISOLATE_SERIAL" != "1" ]; then
  for UNIT_FILE in /etc/systemd/system/ihmeng-*.service; do
    [ -f "$UNIT_FILE" ] || continue
    [ "$(basename "$UNIT_FILE")" = "$SVC" ] && continue
    if grep -qF -- "--default-port=${DEF_PORT}" "$UNIT_FILE" 2>/dev/null; then
      echo "[提示] 检测到本机已有其他节点绑定串口 ${DEF_PORT}，当前节点 ${TARGET} 自动启用串口隔离避免冲突。"
      DEF_PORT=""
      ISOLATE_SERIAL="1"
      break
    fi
  done
fi

IS_DEFAULT_PORT=0
[ "$PORT" = "$DEFAULT_PORT_NUM" ] && IS_DEFAULT_PORT=1

echo "[环境] 目标节点: ${TARGET} (${DISPLAY_NAME}) | 架构: linux-${ARCH_SLUG} | 端口: ${PORT} | 默认串口: ${DEF_PORT:-未绑定物理USB串口}"

# ----------------------------------------------------------------------
# 5. 下载校验 + A/B 原子切换 + systemd 守护 + 健康自检自动回滚
# ----------------------------------------------------------------------
PRODUCT_UPDATED=0

echo ""
echo "--------------------------------------------------------"
echo "[安装] ${DISPLAY_NAME} (${TARGET}) -> http://127.0.0.1:${PORT}"
echo "--------------------------------------------------------"

META_LINES="$(python3 - "$MANIFEST_URL" "$INSTALL_TOKEN" "$ARCH_SLUG" <<'PY'
import json, sys, urllib.request

url, token, local_arch = sys.argv[1:4]
headers = {"Cache-Control": "no-cache", "Pragma": "no-cache"}
if token:
    headers["X-Install-Token"] = token
req = urllib.request.Request(url, headers=headers, method="GET")
with urllib.request.urlopen(req, timeout=15) as resp:
    data = json.loads(resp.read().decode("utf-8"))
ver = str(data.get("version", "")).strip()
sha = str(data.get("sha256", "")).strip().lower()
dl = str(data.get("download_url", "")).strip()
pkg_arch = str(data.get("arch", "arm64")).strip().lower()
if not ver or not sha or not dl:
    raise SystemExit("manifest 字段不完整")
if pkg_arch and pkg_arch != local_arch:
    raise SystemExit(f"安装包架构不匹配: 服务端为 {pkg_arch}，本机为 {local_arch}")
print(ver)
print(sha)
print(dl)
PY
)"
VER="$(printf '%s\n' "$META_LINES" | sed -n '1p')"
EXPECTED_SHA="$(printf '%s\n' "$META_LINES" | sed -n '2p')"
DL_URL="$(printf '%s\n' "$META_LINES" | sed -n '3p')"
echo "[清单] 节点: ${TARGET} | 目标版本: v${VER} | SHA-256: ${EXPECTED_SHA:0:16}..."

SKIP_BIN=0
if [ -e "${ROOT}/current" ] && [ -f "/etc/systemd/system/${SVC}" ]; then
  CUR_SHA="$(sha256sum "${ROOT}/current" 2>/dev/null | awk '{print tolower($1)}' || true)"
  if [ "$CUR_SHA" = "$EXPECTED_SHA" ] \
    && grep -qF -- "--ota-manifest=${MANIFEST_URL}" "/etc/systemd/system/${SVC}" 2>/dev/null \
    && grep -qF -- "--addr=127.0.0.1:${PORT}" "/etc/systemd/system/${SVC}" 2>/dev/null \
    && systemctl is-active --quiet "$SVC" 2>/dev/null \
    && python3 -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:${PORT}/api/health', timeout=2).read()" >/dev/null 2>&1; then
    echo "[跳过] ${DISPLAY_NAME} 已安装相同版本（v${VER}，SHA-256 一致）且运行健康，跳过重复下载与重启。"
    SKIP_BIN=1
  fi
fi

if [ "$SKIP_BIN" -ne 1 ]; then
  PRODUCT_UPDATED=1

  # 若使用产品默认端口（8080/8082）且端口被旧版 Docker 容器占用，安全停止旧容器（保留旧数据）
  if [ "$IS_DEFAULT_PORT" -eq 1 ]; then
    if command -v docker >/dev/null 2>&1; then
      for C in $LEGACY_CONTAINERS; do
        if docker ps --format '{{.Names}}' | grep -qx "$C"; then
          echo "[迁移] 停止旧版 Docker 容器 ${C}（原数据目录完整保留）..."
          docker update --restart=no "$C" >/dev/null 2>&1 || true
          docker stop "$C" >/dev/null 2>&1 || true
        fi
      done
    fi
    if systemctl is-active --quiet "$LEGACY_UPDATER" 2>/dev/null; then
      systemctl stop "$LEGACY_UPDATER" || true
      systemctl disable "$LEGACY_UPDATER" >/dev/null 2>&1 || true
    fi
  fi

  install -d -m 755 "$ROOT/bin" "$ROOT/data"
  TARGET_BIN="${ROOT}/bin/${SLUG}-${VER}"
  TMP_BIN="${TARGET_BIN}.tmp"
  echo "[下载] 拉取并校验 ${DL_URL} ..."
  python3 - "$DL_URL" "$TMP_BIN" "$EXPECTED_SHA" "$INSTALL_TOKEN" <<'PY'
import gzip, hashlib, os, sys, urllib.request

dl_url, tmp_path, expected_sha, token = sys.argv[1:5]
headers = {"Cache-Control": "no-cache"}
if token:
    headers["X-Install-Token"] = token
req = urllib.request.Request(dl_url, headers=headers, method="GET")
with urllib.request.urlopen(req, timeout=180) as resp:
    raw = resp.read()

if len(raw) >= 2 and raw[0] == 0x1F and raw[1] == 0x8B:
    data = gzip.decompress(raw)
else:
    data = raw

got_sha = hashlib.sha256(data).hexdigest()
if got_sha != expected_sha.lower():
    raise SystemExit(f"SHA-256 校验失败: got={got_sha} expected={expected_sha}")

with open(tmp_path, "wb") as f:
    f.write(data)
os.chmod(tmp_path, 0o755)
print(f"[校验] SHA-256 通过（下载 {len(raw)/1048576:.2f} MB -> 解压 {len(data)/1048576:.2f} MB）")
PY
  mv -f "$TMP_BIN" "$TARGET_BIN"

  if [ -L "${ROOT}/current" ]; then
    PREV_TARGET="$(readlink -f "${ROOT}/current" || true)"
    if [ -n "$PREV_TARGET" ] && [ -f "$PREV_TARGET" ] && [ "$PREV_TARGET" != "$TARGET_BIN" ]; then
      ln -sfn "$PREV_TARGET" "${ROOT}/previous"
    fi
  fi
  ln -sfn "$TARGET_BIN" "${ROOT}/current.next"
  mv -Tf "${ROOT}/current.next" "${ROOT}/current"

  {
    cat <<EOF
[Unit]
Description=Ihmeng ${DISPLAY_NAME} (${TARGET}) Single-Binary Client
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=${ROOT}
EOF
    if [ "$SLUG" = "dual-shed" ] && [ -n "$SITE_NAME_VALUE" ]; then
      echo "Environment=\"SITE_NAME=${SITE_NAME_VALUE}\""
    fi
    if [ "$ISOLATE_SERIAL" = "1" ]; then
      echo "Environment=\"IHMENG_ISOLATED=1\""
    fi
    cat <<EOF
ExecStart=${ROOT}/current --addr=127.0.0.1:${PORT} --data-dir=${ROOT}/data --install-root=${ROOT} --service-name=${SVC} --default-port=${DEF_PORT} --ota-manifest=${MANIFEST_URL}
Restart=always
RestartSec=2
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
  } > "/etc/systemd/system/${SVC}"

  systemctl daemon-reload
  systemctl enable "$SVC" >/dev/null 2>&1
  systemctl restart "$SVC"

  HEALTH_OK=0
  HEALTH_BODY=""
  for _ in $(seq 1 20); do
    if HEALTH_BODY="$(python3 -c "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:${PORT}/api/health', timeout=2).read().decode())" 2>/dev/null)"; then
      HEALTH_OK=1
      break
    fi
    sleep 0.4
  done

  if [ "$HEALTH_OK" -ne 1 ]; then
    echo "[告警] ${DISPLAY_NAME} 健康检查未通过，触发自动回滚！" >&2
    if [ -L "${ROOT}/previous" ]; then
      ln -sfn "$(readlink -f "${ROOT}/previous")" "${ROOT}/current"
      systemctl restart "$SVC" || true
    fi
    journalctl -u "$SVC" -n 30 --no-pager >&2 || true
    exit 3
  fi
  echo "[就绪] ${DISPLAY_NAME} 运行正常: ${HEALTH_BODY}"
fi

# ----------------------------------------------------------------------
# 6. 配置独立原生 --app 桌面快捷方式与开机自启
# ----------------------------------------------------------------------
echo ""
echo "--------------------------------------------------------"
echo "[桌面] 配置 ${DISPLAY_NAME} 独立快捷方式与开机自启"
echo "--------------------------------------------------------"

install -d -m 755 "$ROOT"
LAUNCH_SCRIPT="${ROOT}/launch.sh"
cat > "$LAUNCH_SCRIPT" <<LAUNCHEOF
#!/usr/bin/env bash
set -u

CHROME_BIN="\$(command -v chromium || command -v chromium-browser || command -v google-chrome || echo /usr/bin/chromium)"
PROFILE_DIR="\${HOME}/.local/share/ihmeng-${TARGET}-browser"
mkdir -p "\$PROFILE_DIR"

# 等待本系统后台端口就绪后再拉起界面
python3 - <<'PY'
import time, urllib.request
url = "http://127.0.0.1:${PORT}/api/health"
deadline = time.time() + 15
while time.time() < deadline:
    try:
        with urllib.request.urlopen(url, timeout=1.5) as r:
            if r.status == 200:
                break
    except Exception:
        pass
    time.sleep(0.4)
PY

# 清理断电异常退出标志，避免弹出恢复提示框
PREFS="\${PROFILE_DIR}/Default/Preferences"
if [ -f "\$PREFS" ]; then
  python3 - "\$PREFS" <<'PY' || true
import json, sys
p = sys.argv[1]
try:
    with open(p, "r", encoding="utf-8") as f:
        d = json.load(f)
    d.setdefault("profile", {})["exit_type"] = "Normal"
    d["profile"]["exited_cleanly"] = True
    with open(p, "w", encoding="utf-8") as f:
        json.dump(d, f, ensure_ascii=False)
except Exception:
    pass
PY
fi

pkill -f "ihmeng-${TARGET}-browser" 2>/dev/null || true
sleep 0.3

exec "\$CHROME_BIN" \
  --app="http://127.0.0.1:${PORT}" \
  --user-data-dir="\$PROFILE_DIR" \
  --class="ihmeng-${TARGET}" \
  --start-maximized \
  --no-first-run \
  --no-default-browser-check \
  --disable-session-crashed-bubble \
  --disable-infobars \
  --password-store=basic
LAUNCHEOF
chmod 755 "$LAUNCH_SCRIPT"

DESK_USER=""
for U in curing cabinet peite ubuntu; do
  if id "$U" >/dev/null 2>&1 && [ -d "/home/$U" ]; then
    DESK_USER="$U"
    break
  fi
done
if [ -z "$DESK_USER" ]; then
  for H in /home/*; do
    [ -d "$H" ] || continue
    U="$(basename "$H")"
    if id "$U" >/dev/null 2>&1 && [ "$(id -u "$U")" -ge 1000 ] && { [ -d "$H/Desktop" ] || [ -d "$H/桌面" ]; }; then
      DESK_USER="$U"
      break
    fi
  done
fi

if [ -n "$DESK_USER" ]; then
  AUTO_DIR="/home/${DESK_USER}/.config/autostart"
  DESK_DIR="/home/${DESK_USER}/Desktop"
  [ -d "/home/${DESK_USER}/桌面" ] && DESK_DIR="/home/${DESK_USER}/桌面"
  install -d -m 755 -o "$DESK_USER" -g "$DESK_USER" "$AUTO_DIR" "$DESK_DIR"

  if [ "$IS_DEFAULT_PORT" -eq 1 ]; then
    rm -f "${AUTO_DIR}/${OLD_AUTOSTART}" 2>/dev/null || true
  fi

  DESK_FILE="${DESK_DIR}/${DISPLAY_NAME}.desktop"
  AUTO_FILE="${AUTO_DIR}/ihmeng-${TARGET}.desktop"
  cat > "$DESK_FILE" <<DESKEOF
[Desktop Entry]
Version=1.0
Type=Application
Name=${DISPLAY_NAME}
Comment=艾环梦${DISPLAY_NAME}
Exec=${LAUNCH_SCRIPT}
Terminal=false
Categories=Utility;
DESKEOF
  chown "${DESK_USER}:${DESK_USER}" "$DESK_FILE"
  chmod 755 "$DESK_FILE"

  # 仅本机默认端口主节点写入开机自启，避免同机多节点开机同时弹多个全屏窗口
  if [ "$IS_DEFAULT_PORT" -eq 1 ]; then
    cp -f "$DESK_FILE" "$AUTO_FILE"
    chown "${DESK_USER}:${DESK_USER}" "$AUTO_FILE"
    chmod 755 "$AUTO_FILE"
    echo "[桌面] 已为账号 ${DESK_USER} 生成桌面图标「${DISPLAY_NAME}」与开机自启。"
  else
    echo "[桌面] 已为账号 ${DESK_USER} 生成桌面图标「${DISPLAY_NAME}」（双击图标即可独立打开）。"
  fi

  if [ -S /tmp/.X11-unix/X0 ] && [ "$IS_DEFAULT_PORT" -eq 1 ]; then
    if [ "$PRODUCT_UPDATED" -eq 1 ] || ! pgrep -f "ihmeng-${TARGET}-browser" >/dev/null 2>&1; then
      UID_NUM="$(id -u "$DESK_USER")"
      su - "$DESK_USER" -c "DISPLAY=:0 XDG_RUNTIME_DIR=/run/user/${UID_NUM} setsid ${LAUNCH_SCRIPT} >/dev/null 2>&1 < /dev/null &"
      echo "[桌面] 已拉起「${DISPLAY_NAME}」触屏应用窗口。"
    else
      echo "[桌面] 「${DISPLAY_NAME}」应用窗口已在运行且本次无服务变更，保持当前窗口不中断。"
    fi
  fi
else
  echo "[提示] 未识别到标准桌面用户，跳过桌面快捷方式配置（后台 systemd 服务已正常运行）。"
fi

# ----------------------------------------------------------------------
# 7. 配置远程运维反向隧道（frpc WSS 443）+ 4G 保活看门狗 + 1GB物联卡省流加固
# ----------------------------------------------------------------------
TUNNEL_SUMMARY="未启用"
if [ "${IHMENG_SKIP_TUNNEL:-0}" != "1" ] && [ -n "$INSTALL_TOKEN" ]; then
  echo ""
  echo "--------------------------------------------------------"
  echo "[远程] 配置无人值守远程调试隧道与 4G 保活看门狗"
  echo "--------------------------------------------------------"
  TUNNEL_LINES="$(python3 - "$BASE_URL" "$TARGET" "$SITE_SLUG" "$ARCH_SLUG" "$INSTALL_TOKEN" <<'PY' || true
import json, sys, urllib.parse, urllib.request

base, target, site, arch, token = sys.argv[1:6]
qs = urllib.parse.urlencode({"target": target, "site": site, "arch": arch})
url = f"{base.rstrip('/')}/api/tunnel-config?{qs}"
req = urllib.request.Request(url, headers={"X-Install-Token": token, "Cache-Control": "no-cache"}, method="GET")
try:
    with urllib.request.urlopen(req, timeout=15) as resp:
        data = json.loads(resp.read().decode("utf-8"))
except Exception:
    sys.exit(0)
if not data.get("enabled"):
    sys.exit(0)
for k in ("server_addr", "server_port", "protocol", "token", "proxy_prefix", "ssh_remote_port", "web_remote_port", "frpc_url", "frpc_sha256"):
    print(data.get(k, ""))
PY
)"
  if [ -n "$TUNNEL_LINES" ]; then
    FRP_SERVER_ADDR="$(printf '%s\n' "$TUNNEL_LINES" | sed -n '1p')"
    FRP_SERVER_PORT="$(printf '%s\n' "$TUNNEL_LINES" | sed -n '2p')"
    FRP_PROTOCOL="$(printf '%s\n' "$TUNNEL_LINES" | sed -n '3p')"
    FRP_AUTH_TOKEN="$(printf '%s\n' "$TUNNEL_LINES" | sed -n '4p')"
    FRP_PREFIX="$(printf '%s\n' "$TUNNEL_LINES" | sed -n '5p')"
    FRP_SSH_RPORT="$(printf '%s\n' "$TUNNEL_LINES" | sed -n '6p')"
    FRP_WEB_RPORT="$(printf '%s\n' "$TUNNEL_LINES" | sed -n '7p')"
    FRPC_URL="$(printf '%s\n' "$TUNNEL_LINES" | sed -n '8p')"
    FRPC_SHA="$(printf '%s\n' "$TUNNEL_LINES" | sed -n '9p')"

    FRP_ROOT="/opt/ihmeng/frp"
    install -d -m 755 "$FRP_ROOT"
    install -d -m 700 "${FRP_ROOT}/conf.d"

    CUR_FRPC_SHA=""
    if [ -x "${FRP_ROOT}/frpc" ]; then
      CUR_FRPC_SHA="$(sha256sum "${FRP_ROOT}/frpc" 2>/dev/null | awk '{print tolower($1)}' || true)"
    fi
    if [ "$CUR_FRPC_SHA" != "$FRPC_SHA" ]; then
      echo "[远程] 下载并校验 frpc 客户端 (${FRPC_URL})..."
      python3 - "$FRPC_URL" "${FRP_ROOT}/frpc.tmp" "$FRPC_SHA" <<'PY'
import gzip, hashlib, os, sys, urllib.request

dl_url, tmp_path, expected_sha = sys.argv[1:4]
req = urllib.request.Request(dl_url, method="GET")
with urllib.request.urlopen(req, timeout=180) as resp:
    raw = resp.read()
data = gzip.decompress(raw) if len(raw) >= 2 and raw[0] == 0x1F and raw[1] == 0x8B else raw
got_sha = hashlib.sha256(data).hexdigest()
if got_sha != expected_sha.lower():
    raise SystemExit(f"frpc SHA-256 校验失败: got={got_sha} expected={expected_sha}")
with open(tmp_path, "wb") as f:
    f.write(data)
os.chmod(tmp_path, 0o755)
print(f"[远程] frpc 校验通过（下载 {len(raw)/1048576:.2f} MB -> 解压 {len(data)/1048576:.2f} MB）")
PY
      mv -f "${FRP_ROOT}/frpc.tmp" "${FRP_ROOT}/frpc"
    else
      echo "[远程] frpc 已是最新（SHA-256 一致），跳过重复下载。"
    fi

    cat > "${FRP_ROOT}/frpc.toml" <<FRPEOF
serverAddr = "${FRP_SERVER_ADDR}"
serverPort = ${FRP_SERVER_PORT}
loginFailExit = false

auth.method = "token"
auth.token = "${FRP_AUTH_TOKEN}"

transport.protocol = "${FRP_PROTOCOL}"
transport.tcpMux = true
transport.tls.enable = false
transport.heartbeatInterval = 45
transport.heartbeatTimeout = 135

log.to = "/var/log/ihmeng-tunnel.log"
log.level = "info"
log.maxDays = 7

includes = ["${FRP_ROOT}/conf.d/*.toml"]
FRPEOF
    chmod 600 "${FRP_ROOT}/frpc.toml"

    cat > "${FRP_ROOT}/conf.d/${FRP_PREFIX}.toml" <<PROXYEOF
[[proxies]]
name = "${FRP_PREFIX}-ssh"
type = "tcp"
localIP = "127.0.0.1"
localPort = 22
remotePort = ${FRP_SSH_RPORT}

[[proxies]]
name = "${FRP_PREFIX}-web"
type = "tcp"
localIP = "127.0.0.1"
localPort = ${PORT}
remotePort = ${FRP_WEB_RPORT}
PROXYEOF
    chmod 600 "${FRP_ROOT}/conf.d/${FRP_PREFIX}.toml"

    cat > /etc/systemd/system/ihmeng-tunnel.service <<'TUNEOF'
[Unit]
Description=Ihmeng Remote Debug Tunnel (frpc WSS)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/opt/ihmeng/frp/frpc -c /opt/ihmeng/frp/frpc.toml
Restart=always
RestartSec=5
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
TUNEOF

    # 4G 网络假死保活看门狗（每 5 分钟探测一次，连续 2 次失败=10分钟才触发网卡恢复，绝不重启业务）
    cat > "${FRP_ROOT}/netguard.sh" <<NETEOF
#!/usr/bin/env bash
set -u
PROBE_URL="${BASE_URL%/}/health"
FAIL_FILE="/run/ihmeng-netguard.fails"

if python3 -c "import urllib.request, sys; r = urllib.request.urlopen(sys.argv[1], timeout=8); sys.exit(0 if r.status == 200 else 1)" "\$PROBE_URL" >/dev/null 2>&1; then
  rm -f "\$FAIL_FILE"
  if ! systemctl is-active --quiet ihmeng-tunnel.service; then
    systemctl restart ihmeng-tunnel.service || true
  fi
  exit 0
fi

FAILS=0
[ -f "\$FAIL_FILE" ] && FAILS="\$(cat "\$FAIL_FILE" 2>/dev/null || echo 0)"
FAILS=\$((FAILS + 1))
echo "\$FAILS" > "\$FAIL_FILE"
logger -t ihmeng-netguard "公网探测失败（连续第 \${FAILS} 次）: \${PROBE_URL}"

if [ "\$FAILS" -ge 2 ]; then
  logger -t ihmeng-netguard "连续探测失败达到阈值，尝试恢复网络连接与远程隧道..."
  echo "0" > "\$FAIL_FILE"
  if systemctl is-active --quiet ModemManager.service 2>/dev/null; then
    systemctl restart ModemManager.service || true
    sleep 3
  fi
  if systemctl is-active --quiet NetworkManager.service 2>/dev/null; then
    systemctl restart NetworkManager.service || true
    sleep 5
  fi
  systemctl restart ihmeng-tunnel.service || true
fi
exit 0
NETEOF
    chmod 755 "${FRP_ROOT}/netguard.sh"

    cat > /etc/systemd/system/ihmeng-netguard.service <<'NGSEOF'
[Unit]
Description=Ihmeng 4G Network Keepalive Guard
After=network.target

[Service]
Type=oneshot
ExecStart=/opt/ihmeng/frp/netguard.sh
NGSEOF

    cat > /etc/systemd/system/ihmeng-netguard.timer <<'NGTEOF'
[Unit]
Description=Run Ihmeng 4G Network Keepalive Guard every 5 minutes

[Timer]
OnBootSec=2min
OnUnitActiveSec=5min
Unit=ihmeng-netguard.service

[Install]
WantedBy=timers.target
NGTEOF

    # 关闭 Ubuntu 后台静默更新，防止 1 GB/月物联卡被系统自动更新偷跑流量
    for APT_UNIT in apt-daily.timer apt-daily-upgrade.timer unattended-upgrades.service; do
      if systemctl list-unit-files "$APT_UNIT" --no-legend 2>/dev/null | grep -q "$APT_UNIT"; then
        systemctl disable --now "$APT_UNIT" >/dev/null 2>&1 || true
      fi
    done

    systemctl daemon-reload
    systemctl enable ihmeng-tunnel.service ihmeng-netguard.timer >/dev/null 2>&1
    systemctl restart ihmeng-tunnel.service
    systemctl restart ihmeng-netguard.timer
    sleep 1
    if systemctl is-active --quiet ihmeng-tunnel.service; then
      TUNNEL_SUMMARY="已启用 (${FRP_PREFIX}: 119 内部 SSH=${FRP_SSH_RPORT} / Web=${FRP_WEB_RPORT})"
      echo "[远程] 远程隧道已启动: ${TUNNEL_SUMMARY}（45秒省流心跳 + 5分钟网络看门狗 + 已禁用系统后台apt更新）"
    else
      TUNNEL_SUMMARY="启动异常（请查 journalctl -u ihmeng-tunnel）"
      echo "[告警] ihmeng-tunnel.service 启动异常，不影响业务服务运行。" >&2
    fi
  else
    echo "[远程] 当前发布服未启用远程隧道下发，跳过隧道配置。"
  fi
fi

echo ""
echo "========================================================"
echo "  ${DISPLAY_NAME} (${TARGET}) 安装完成！"
echo "  - 节点目录: ${ROOT}（独立数据目录: ${ROOT}/data）"
echo "  - 本地访问地址: http://127.0.0.1:${PORT} (systemd: ${SVC})"
echo "  - 桌面快捷方式: ${DISPLAY_NAME}"
echo "  - 云端更新清单: ${MANIFEST_URL}"
echo "  - 远程调试隧道: ${TUNNEL_SUMMARY}"
echo "========================================================"
