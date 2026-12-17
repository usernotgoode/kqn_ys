package core

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func waitOTANotBusy(t *testing.T, m *OTAManager) UpdateStatusDTO {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := m.Status()
		if !st.Busy {
			return st
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("OTA 状态超时未结束: %+v", m.Status())
	return UpdateStatusDTO{}
}

func TestOTACheckAndGzipInstall(t *testing.T) {
	payload := []byte("#!/bin/sh\necho ihmeng-v0.2.1\n")
	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])

	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	if _, err := gzw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}

	manifestVersion := "0.2.0"
	var srvURL string
	var gotManifestCacheCtrl string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			gotManifestCacheCtrl = r.Header.Get("Cache-Control")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version":      manifestVersion,
				"sha256":       wantHash,
				"download_url": srvURL + "/pkg.gz",
			})
		case "/pkg.gz":
			_, _ = w.Write(gzBuf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	rootDir := t.TempDir()
	mgr := NewOTAManager("0.2.0", "dual-shed", rootDir, "", srv.URL+"/manifest.json", nil)

	// 1. 同版本比对 -> current
	if _, err := mgr.TriggerCheck(); err != nil {
		t.Fatalf("TriggerCheck(same) err=%v", err)
	}
	st := waitOTANotBusy(t, mgr)
	if st.Phase != "current" || st.Candidate != nil {
		t.Fatalf("期望 current，实际 %+v", st)
	}
	if gotManifestCacheCtrl != "no-cache" {
		t.Fatalf("请求 manifest 应携带 Cache-Control: no-cache，实际 %q", gotManifestCacheCtrl)
	}

	// 2. 服务端发布 0.2.1 -> available
	manifestVersion = "0.2.1"
	if _, err := mgr.TriggerCheck(); err != nil {
		t.Fatalf("TriggerCheck(new) err=%v", err)
	}
	st = waitOTANotBusy(t, mgr)
	if st.Phase != "available" || st.Candidate == nil || st.Candidate.Version != "0.2.1" {
		t.Fatalf("期望 available 0.2.1，实际 %+v", st)
	}

	// 3. 触发下载安装（自动解压 .gz 并按解压后 SHA-256 校验）
	reqID, err := mgr.TriggerInstall(st.Candidate.ReleaseID, nil)
	if err != nil {
		t.Fatalf("TriggerInstall err=%v", err)
	}
	st = waitOTANotBusy(t, mgr)
	if st.Phase != "succeeded" || st.InstalledVersion != "0.2.1" || st.RequestID == nil || *st.RequestID != reqID {
		t.Fatalf("期望 succeeded 0.2.1，实际 %+v", st)
	}
	gotBytes, err := os.ReadFile(filepath.Join(rootDir, "bin", "dual-shed-0.2.1"))
	if err != nil {
		t.Fatalf("读取安装后的二进制失败: %v", err)
	}
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("解压内容不一致: got=%q want=%q", gotBytes, payload)
	}

	// 4. 验证重启后加载 ota-pending.json 自动汇报 succeeded + rebooted_after_install
	rawPending, _ := json.Marshal(pendingOTAState{
		RequestID:     reqID,
		TargetVersion: "0.2.1",
		At:            time.Now().UTC().Format(time.RFC3339Nano),
	})
	pendingPath := filepath.Join(rootDir, "ota-pending.json")
	if err := os.WriteFile(pendingPath, rawPending, 0o644); err != nil {
		t.Fatal(err)
	}
	mgrAfterRestart := NewOTAManager("0.2.1", "dual-shed", rootDir, "", srv.URL+"/manifest.json", nil)
	st2 := mgrAfterRestart.Status()
	if st2.Phase != "succeeded" || !st2.RebootedAfterInstall || st2.Version != "0.2.1" || st2.RequestID == nil || *st2.RequestID != reqID {
		t.Fatalf("重启后 OTA 状态恢复不符合预期: %+v", st2)
	}
	if _, err := os.Stat(pendingPath); !os.IsNotExist(err) {
		t.Fatalf("ota-pending.json 应在启动读取后自动删除")
	}

	// 5. 验证若新版本启动失败被自动回滚回旧版本 0.2.0，应准确报告 failed 并提示已回滚
	if err := os.WriteFile(pendingPath, rawPending, 0o644); err != nil {
		t.Fatal(err)
	}
	mgrAfterRollback := NewOTAManager("0.2.0", "dual-shed", rootDir, "", srv.URL+"/manifest.json", nil)
	st3 := mgrAfterRollback.Status()
	if st3.Phase != "failed" || st3.RebootedAfterInstall || st3.Version != "0.2.0" || st3.RequestID == nil || *st3.RequestID != reqID {
		t.Fatalf("回滚后 OTA 状态不符合预期: %+v", st3)
	}
	if _, err := os.Stat(pendingPath); !os.IsNotExist(err) {
		t.Fatalf("回滚读取后也应清理 ota-pending.json")
	}
}

func TestOTARejectsMismatchedTarget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"target":       "dual01",
			"product":      "dual-shed",
			"version":      "0.2.5",
			"sha256":       "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"download_url": "https://ota.ihmeng.cn/releases/dual01/dual01-0.2.5-linux-arm64.gz",
		})
	}))
	defer srv.Close()

	mgr := NewOTAManager("0.2.3", "dual-shed", t.TempDir(), "", srv.URL, nil)
	mgr.SetNodeTarget("dual03")
	if _, err := mgr.TriggerCheck(); err != nil {
		t.Fatalf("TriggerCheck err=%v", err)
	}
	st := waitOTANotBusy(t, mgr)
	if st.Phase != "failed" || st.Candidate != nil {
		t.Fatalf("跨节点清单应被拦截返回 failed，实际: %+v", st)
	}
}
