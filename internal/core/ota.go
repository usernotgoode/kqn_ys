package core

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type UpdateCandidate struct {
	Version     string `json:"version"`
	ReleaseID   string `json:"release_id"`
	DownloadURL string `json:"download_url,omitempty"`
}

type UpdateStatusDTO struct {
	Available            bool             `json:"available"`
	Version              string           `json:"version"`
	NodeTarget           string           `json:"node_target,omitempty"`
	Phase                string           `json:"phase"`
	Message              string           `json:"message"`
	RequestID            *string          `json:"request_id"`
	Operation            *string          `json:"operation"`
	Candidate            *UpdateCandidate `json:"candidate"`
	InstalledVersion     string           `json:"installed_version"`
	TargetVersion        *string          `json:"target_version"`
	RebootedAfterInstall bool             `json:"rebooted_after_install"`
	CheckedAt            *string          `json:"checked_at"`
	Busy                 bool             `json:"busy"`
	Updating             bool             `json:"updating"`
	RecoveryRequired     bool             `json:"recovery_required"`
	InstallBlockedReason string           `json:"install_blocked_reason,omitempty"`
}

// OTAManager 原生单二进制 A/B 软链接原子升级管理器（兼容前端 /api/updates 四阶段进度交互）。
// 云端暂未配置时，检查更新立即返回 current ("当前已是最新版本。")；同时支持 manifest URL 或本地离线单文件包秒级切换。
type OTAManager struct {
	mu          sync.RWMutex
	appVersion  string
	productSlug string
	nodeTarget  string
	installRoot string
	serviceName string
	manifestURL string
	healthURL   string
	diag        *DiagnosticStore
	status      UpdateStatusDTO
}

func (m *OTAManager) SetHealthURL(healthURL string) {
	m.mu.Lock()
	m.healthURL = strings.TrimSpace(healthURL)
	m.mu.Unlock()
}

func (m *OTAManager) SetNodeTarget(target string) {
	m.mu.Lock()
	t := strings.TrimSpace(target)
	m.nodeTarget = t
	m.status.NodeTarget = t
	m.mu.Unlock()
}

type pendingOTAState struct {
	RequestID     string `json:"request_id"`
	TargetVersion string `json:"target_version"`
	At            string `json:"at"`
}

func NewOTAManager(appVersion, productSlug, installRoot, serviceName, manifestURL string, diag *DiagnosticStore) *OTAManager {
	status := UpdateStatusDTO{
		Available:        true,
		Version:          appVersion,
		Phase:            "idle",
		Message:          "单文件原生运行模式就绪。",
		InstalledVersion: appVersion,
	}
	if installRoot != "" {
		pendingPath := filepath.Join(installRoot, "ota-pending.json")
		if raw, err := os.ReadFile(pendingPath); err == nil {
			_ = os.Remove(pendingPath)
			var p pendingOTAState
			if json.Unmarshal(raw, &p) == nil && p.RequestID != "" && p.TargetVersion != "" {
				op := "install"
				reqID := p.RequestID
				tv := p.TargetVersion
				status.RequestID = &reqID
				status.Operation = &op
				status.TargetVersion = &tv
				if appVersion == p.TargetVersion {
					status.Phase = "succeeded"
					status.InstalledVersion = appVersion
					status.RebootedAfterInstall = true
					status.Message = "已更新至 " + appVersion + " 并自动重启生效。"
				} else {
					status.Phase = "failed"
					status.Message = "新版本 " + p.TargetVersion + " 启动健康检查未通过，已自动回滚至 " + appVersion + "。"
					if diag != nil {
						diag.Append(NewLogEntry(time.Now(), "update", "软件更新 · "+p.TargetVersion, status.Message, true))
					}
				}
			}
		}
	}
	return &OTAManager{
		appVersion:  appVersion,
		productSlug: productSlug,
		installRoot: installRoot,
		serviceName: serviceName,
		manifestURL: strings.TrimSpace(manifestURL),
		diag:        diag,
		status:      status,
	}
}

func (m *OTAManager) Status() UpdateStatusDTO {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (m *OTAManager) IsUpdating() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status.Updating
}

func (m *OTAManager) TriggerCheck() (string, error) {
	m.mu.Lock()
	if m.status.Busy || m.status.Updating {
		m.mu.Unlock()
		return "", errors.New("当前正在执行软件更新操作，请稍候。")
	}
	reqID := uuid.NewString()
	op := "check"
	m.status.RequestID = &reqID
	m.status.Operation = &op
	m.status.Phase = "checking"
	m.status.Busy = true
	m.status.Message = "正在检查新版本…"
	m.mu.Unlock()

	go m.runCheck(reqID)
	return reqID, nil
}

func (m *OTAManager) runCheck(reqID string) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if m.manifestURL == "" {
		m.mu.Lock()
		m.status.Phase = "current"
		m.status.Busy = false
		m.status.Candidate = nil
		m.status.CheckedAt = &now
		m.status.Message = "当前已是最新版本。"
		m.mu.Unlock()
		if m.diag != nil {
			m.diag.Append(NewLogEntry(time.Now(), "update", "检查版本", "当前已是最新版本", false))
		}
		return
	}

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest(http.MethodGet, m.manifestURL, nil)
	if err != nil {
		m.failCheck("更新源地址无效。")
		return
	}
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Pragma", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		m.failCheck("无法连接更新源，请检查网络。")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		m.failCheck("更新服务器响应异常。")
		return
	}
	var manifest struct {
		Target      string `json:"target"`
		Product     string `json:"product"`
		Version     string `json:"version"`
		SHA256      string `json:"sha256"`
		DownloadURL string `json:"download_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&manifest); err != nil || manifest.Version == "" {
		m.failCheck("更新清单解析失败。")
		return
	}
	if mp := strings.TrimSpace(manifest.Product); mp != "" && m.productSlug != "" && mp != m.productSlug {
		m.failCheck("更新源产品类型与当前设备不匹配。")
		return
	}
	m.mu.RLock()
	nodeTarget := m.nodeTarget
	m.mu.RUnlock()
	if mt := strings.TrimSpace(manifest.Target); mt != "" && nodeTarget != "" && mt != nodeTarget {
		m.failCheck("更新源节点（" + mt + "）与当前设备节点（" + nodeTarget + "）不匹配，已拦截跨节点更新。")
		return
	}

	m.mu.Lock()
	m.status.Busy = false
	m.status.CheckedAt = &now
	if manifest.Version == m.appVersion {
		m.status.Phase = "current"
		m.status.Candidate = nil
		m.status.Message = "当前已是最新版本。"
	} else {
		m.status.Phase = "available"
		m.status.Candidate = &UpdateCandidate{
			Version:     manifest.Version,
			ReleaseID:   strings.ToLower(manifest.SHA256),
			DownloadURL: manifest.DownloadURL,
		}
		m.status.Message = "发现新版本 " + manifest.Version + "。"
	}
	m.mu.Unlock()
}

func (m *OTAManager) failCheck(msg string) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	m.mu.Lock()
	m.status.Phase = "failed"
	m.status.Busy = false
	m.status.CheckedAt = &now
	m.status.Message = msg
	m.mu.Unlock()
	if m.diag != nil {
		m.diag.Append(NewLogEntry(time.Now(), "update", "检查版本", msg, true))
	}
}

func (m *OTAManager) TriggerInstall(releaseID string, checkIdle func() error) (string, error) {
	if checkIdle != nil {
		if err := checkIdle(); err != nil {
			return "", err
		}
	}
	m.mu.Lock()
	if m.status.Busy || m.status.Updating {
		m.mu.Unlock()
		return "", errors.New("软件更新正在进行中。")
	}
	if m.status.Candidate == nil || m.status.Candidate.ReleaseID != strings.ToLower(releaseID) {
		m.mu.Unlock()
		return "", errors.New("未找到匹配的待安装版本，请先检查更新。")
	}
	cand := *m.status.Candidate
	reqID := uuid.NewString()
	op := "install"
	tv := cand.Version
	m.status.RequestID = &reqID
	m.status.Operation = &op
	m.status.TargetVersion = &tv
	m.status.Phase = "downloading"
	m.status.Busy = true
	m.status.Updating = true
	m.status.Message = "正在下载单文件升级包…"
	m.mu.Unlock()

	go m.runInstall(reqID, cand)
	return reqID, nil
}

func (m *OTAManager) runInstall(reqID string, cand UpdateCandidate) {
	fail := func(msg string) {
		m.mu.Lock()
		m.status.Phase = "failed"
		m.status.Busy = false
		m.status.Updating = false
		m.status.Message = msg
		m.mu.Unlock()
		if m.diag != nil {
			m.diag.Append(NewLogEntry(time.Now(), "update", "软件更新 · "+cand.Version, msg, true))
		}
	}

	if cand.DownloadURL == "" || m.installRoot == "" {
		fail("未配置升级包地址或安装目录。")
		return
	}
	client := &http.Client{Timeout: 180 * time.Second}
	req, err := http.NewRequest(http.MethodGet, cand.DownloadURL, nil)
	if err != nil {
		fail("升级包地址无效。")
		return
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		fail("下载升级包失败。")
		return
	}
	defer resp.Body.Close()

	// 自动兼容 Gzip 压缩单文件包（.gz）与未压缩二进制，均对最终可执行文件校验 SHA-256
	bufReader := bufio.NewReader(resp.Body)
	var src io.Reader = bufReader
	if magic, peekErr := bufReader.Peek(2); peekErr == nil && len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gzReader, gzErr := gzip.NewReader(bufReader)
		if gzErr != nil {
			fail("升级包压缩格式损坏。")
			return
		}
		defer gzReader.Close()
		src = gzReader
	}

	binDir := filepath.Join(m.installRoot, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		fail("创建版本目录失败。")
		return
	}
	targetBin := filepath.Join(binDir, m.productSlug+"-"+cand.Version)
	tmpBin := targetBin + ".downloading"
	outFile, err := os.OpenFile(tmpBin, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		fail("写入升级包失败。")
		return
	}
	hasher := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(outFile, hasher), src)
	_ = outFile.Close()
	if copyErr != nil {
		_ = os.Remove(tmpBin)
		fail("升级包传输中断。")
		return
	}
	gotHash := hex.EncodeToString(hasher.Sum(nil))
	if gotHash != strings.ToLower(cand.ReleaseID) {
		_ = os.Remove(tmpBin)
		fail("升级包 SHA-256 校验未通过。")
		return
	}
	if err := os.Rename(tmpBin, targetBin); err != nil {
		_ = os.Remove(tmpBin)
		fail("激活新二进制文件失败。")
		return
	}

	m.mu.Lock()
	m.status.Phase = "stopping"
	m.status.Message = "校验通过，正在原子切换版本…"
	m.mu.Unlock()

	if runtime.GOOS == "linux" {
		curLink := filepath.Join(m.installRoot, "current")
		prevLink := filepath.Join(m.installRoot, "previous")
		if oldTarget, err := os.Readlink(curLink); err == nil {
			_ = os.Remove(prevLink)
			_ = os.Symlink(oldTarget, prevLink)
		}
		tmpLink := curLink + ".next"
		_ = os.Remove(tmpLink)
		if err := os.Symlink(targetBin, tmpLink); err != nil || os.Rename(tmpLink, curLink) != nil {
			fail("切换 current 软链接失败。")
			return
		}
		if rawPending, err := json.Marshal(pendingOTAState{
			RequestID:     reqID,
			TargetVersion: cand.Version,
			At:            time.Now().UTC().Format(time.RFC3339Nano),
		}); err == nil {
			_ = os.WriteFile(filepath.Join(m.installRoot, "ota-pending.json"), rawPending, 0o644)
		}
		if m.diag != nil {
			m.diag.Append(NewLogEntry(time.Now(), "update", "安装完成 · "+cand.Version, "新版本已就绪，正在重启服务", false))
		}
		if m.serviceName != "" {
			healthURL := m.healthURL
			if healthURL == "" {
				if m.productSlug == "air-energy" {
					healthURL = "http://127.0.0.1:8082/api/health"
				} else {
					healthURL = "http://127.0.0.1:8080/api/health"
				}
			}
			watchdogPath := filepath.Join(m.installRoot, "ota-watchdog.sh")
			_ = os.WriteFile(watchdogPath, []byte(otaWatchdogScript), 0o755)
			unitName := "ihmeng-ota-wd-" + m.productSlug + "-" + time.Now().Format("150405")
			go func(wd, root, svc, hurl, unit string) {
				time.Sleep(400 * time.Millisecond)
				if err := exec.Command("systemd-run", "--no-block", "--collect", "--unit="+unit, wd, root, svc, hurl).Run(); err != nil {
					_ = exec.Command("systemctl", "restart", svc).Run()
				}
			}(watchdogPath, m.installRoot, m.serviceName, healthURL, unitName)
		}
	}

	m.mu.Lock()
	m.status.Phase = "succeeded"
	m.status.Busy = false
	m.status.Updating = false
	m.status.InstalledVersion = cand.Version
	if runtime.GOOS != "linux" || m.serviceName == "" {
		m.status.Version = cand.Version
		m.status.RebootedAfterInstall = true
	}
	m.status.Message = "单文件版本切换已完成。"
	m.mu.Unlock()
}

const otaWatchdogScript = `#!/usr/bin/env bash
set -u
ROOT="$1"
SVC="$2"
HEALTH_URL="$3"

systemctl restart "$SVC" || true

HEALTH_OK=0
for _ in $(seq 1 20); do
  if python3 -c "import urllib.request, sys; r = urllib.request.urlopen(sys.argv[1], timeout=2); sys.exit(0 if r.status == 200 else 1)" "$HEALTH_URL" >/dev/null 2>&1; then
    HEALTH_OK=1
    break
  fi
  sleep 0.4
done

if [ "$HEALTH_OK" -ne 1 ]; then
  echo "[OTA自动回滚] ${SVC} 新版本健康检查未通过，正在自动切回 previous..." >&2
  if [ -L "${ROOT}/previous" ]; then
    PREV="$(readlink -f "${ROOT}/previous" || true)"
    if [ -n "$PREV" ] && [ -f "$PREV" ]; then
      ln -sfn "$PREV" "${ROOT}/current.rollback"
      mv -Tf "${ROOT}/current.rollback" "${ROOT}/current"
      systemctl restart "$SVC" || true
    fi
  fi
  exit 1
fi
exit 0
`
