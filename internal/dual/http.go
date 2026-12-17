package dual

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"ihmeng.cn/linux-client/internal/core"
	"ihmeng.cn/linux-client/internal/serialbus"
)

type equipConfirmationGrant struct {
	Revision     int
	BaseRevision int
	Fingerprint  string
	ExpiresAt    time.Time
	CommandID    string
}

type DualHTTPServer struct {
	db         *sql.DB
	dataDir    string
	appVersion string
	siteName   string
	auth       *core.AuthManager
	diag       *core.DiagnosticStore
	ota        *core.OTAManager
	rt         *DualRuntime

	grantMu    sync.Mutex
	grants     map[string]equipConfirmationGrant // key: sessionID
}

func NewDualHTTPServer(db *sql.DB, dataDir, appVersion, siteName string, auth *core.AuthManager, diag *core.DiagnosticStore, ota *core.OTAManager, rt *DualRuntime) *DualHTTPServer {
	return &DualHTTPServer{
		db:         db,
		dataDir:    dataDir,
		appVersion: appVersion,
		siteName:   siteName,
		auth:       auth,
		diag:       diag,
		ota:        ota,
		rt:         rt,
		grants:     make(map[string]equipConfirmationGrant),
	}
}

func writeDualPasswordRequired(w http.ResponseWriter) {
	core.WriteJSON(w, http.StatusForbidden, map[string]any{
		"code":    "password_required",
		"message": "请重新输入密码。",
	})
}

func (s *DualHTTPServer) requireUnlocked(w http.ResponseWriter, r *http.Request, checkCSRF bool) (*core.SessionData, bool) {
	sess, unlocked := s.auth.IsUnlocked(r)
	if !unlocked {
		core.WriteError(w, http.StatusForbidden, "请先输入密码解锁。")
		return nil, false
	}
	if checkCSRF && !s.auth.VerifyCSRF(r, sess) {
		core.WriteJSON(w, http.StatusForbidden, map[string]any{
			"error":   "csrf_failed",
			"message": "页面令牌过期，请刷新页面后重试。",
		})
		return nil, false
	}
	return sess, true
}

func (s *DualHTTPServer) Handler(spa http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, "/api/") {
			spa.ServeHTTP(w, r)
			return
		}

		switch {
		case p == "/api/health" && r.Method == http.MethodGet:
			core.WriteJSON(w, http.StatusOK, map[string]any{"healthy": s.rt.Healthy(), "version": s.appVersion})
		case p == "/api/status" && r.Method == http.MethodGet:
			s.handleStatus(w, r)
		case p == "/api/access" && (r.Method == http.MethodPost || r.Method == http.MethodDelete):
			s.handleAccess(w, r)
		case p == "/api/access/confirmation" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
			s.handleAccessConfirmation(w, r)
		case p == "/api/access/password" && r.Method == http.MethodPost:
			s.handleChangePassword(w, r)
		case p == "/api/device-settings" && (r.Method == http.MethodGet || r.Method == http.MethodPut):
			s.handleDeviceSettings(w, r)
		case p == "/api/display-adjustments" && r.Method == http.MethodPut:
			s.handleDisplayAdjustments(w, r)
		case p == "/api/acquisition-settings" && (r.Method == http.MethodGet || r.Method == http.MethodPut):
			s.handleAcquisitionSettings(w, r)
		case p == "/api/equipment" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
			s.handleEquipment(w, r)
		case p == "/api/equipment/serial-ports" && r.Method == http.MethodGet:
			s.handleDetectedPorts(w, r)
		case p == "/api/commands" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
			s.handleCommands(w, r)
		case strings.HasPrefix(p, "/api/commands/") && r.Method == http.MethodGet:
			s.handleGetCommand(w, r, strings.TrimPrefix(p, "/api/commands/"))
		case p == "/api/samples" && r.Method == http.MethodGet:
			s.handleSamples(w, r)
		case p == "/api/beams" && r.Method == http.MethodGet:
			s.handleBeams(w, r)
		case p == "/api/tasks" && r.Method == http.MethodGet:
			s.handleTasks(w, r)
		case p == "/api/events" && r.Method == http.MethodGet:
			s.handleEvents(w, r)
		case strings.HasPrefix(p, "/api/events/") && strings.HasSuffix(p, "/ack") && r.Method == http.MethodPost:
			idStr := strings.TrimSuffix(strings.TrimPrefix(p, "/api/events/"), "/ack")
			s.handleAckEvent(w, r, idStr)
		case p == "/api/maintenance-scripts" && r.Method == http.MethodGet:
			s.handleGetMaintenanceScripts(w, r)
		case p == "/api/maintenance-scripts/rebuild-beam-catalog/run" && r.Method == http.MethodPost:
			s.handleRunRebuildBeams(w, r)
		case p == "/api/upload-settings":
			if _, ok := s.requireUnlocked(w, r, false); !ok {
				return
			}
			core.WriteError(w, http.StatusGone, "上传间隔已改为按目标设置，请刷新页面后编辑上传目标。")
		case p == "/api/mqtt-targets" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
			s.handleMqttTargets(w, r)
		case strings.HasPrefix(p, "/api/mqtt-targets/"):
			s.handleMqttTargetItem(w, r, strings.TrimPrefix(p, "/api/mqtt-targets/"))
		case p == "/api/logs" && r.Method == http.MethodGet:
			s.handleLogs(w, r)
		case p == "/api/updates" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
			s.handleUpdates(w, r)
		case p == "/api/debug/wiretap" && r.Method == http.MethodGet:
			s.handleWireTap(w, r)
		default:
			core.WriteError(w, http.StatusNotFound, "请求的接口不存在。")
		}
	})
}

func (s *DualHTTPServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	sess := s.auth.GetOrCreateSession(w, r)
	_, unlocked := s.auth.IsUnlocked(r)

	var sincePtr *int64
	waitDur := 1500 * time.Millisecond
	if raw := r.URL.Query().Get("since_seq"); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			sincePtr = &v
		}
	}
	if raw := r.URL.Query().Get("wait"); raw != "" {
		if wf, err := strconv.ParseFloat(raw, 64); err == nil {
			waitDur = time.Duration(wf * float64(time.Second))
		}
	}
	seq := s.rt.StateTracker().Current()
	if sincePtr != nil {
		seq = s.rt.StateTracker().Wait(r.Context(), sincePtr, waitDur)
	}

	devFile, devRev, _ := ReadDualDeviceFile(s.dataDir)
	state := s.rt.Snapshot()

	core.WriteJSON(w, http.StatusOK, map[string]any{
		"seq": seq,
		"device": map[string]any{
			"id":               devFile.DeviceCode,
			"lock_screen_name": devFile.LockScreenName,
			"name":             devFile.DeviceName,
			"code":             devFile.DeviceCode,
			"revision":         devRev,
			"code_editable":    true,
			"site":             s.siteName,
			"sheds": []map[string]string{
				{"id": "front", "name": "高温前棚"},
				{"id": "rear", "name": "低温后棚"},
			},
		},
		"api_schema":          2,
		"display_adjustments": devFile.DisplayAdjustments,
		"acquisition_only":    false,
		"unlocked":            unlocked,
		"version":             s.appVersion,
		"updating":            s.ota.IsUpdating(),
		"server_time":         time.Now().UTC().Format(time.RFC3339Nano),
		"healthy":             s.rt.Healthy(),
		"csrf_token":          sess.CSRFToken,
		"state":               state,
	})
}

func (s *DualHTTPServer) handleAccess(w http.ResponseWriter, r *http.Request) {
	sess := s.auth.GetOrCreateSession(w, r)
	if !s.auth.VerifyCSRF(r, sess) {
		core.WriteJSON(w, http.StatusForbidden, map[string]any{
			"error":   "csrf_failed",
			"message": "页面令牌过期，请刷新页面后重试。",
		})
		return
	}
	if r.Method == http.MethodDelete {
		s.auth.LockSession(w, r)
		core.WriteJSON(w, http.StatusOK, map[string]any{"unlocked": false})
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	fp, pErr := s.auth.VerifyOrUpdatePIN(body.Password, nil)
	if pErr != nil {
		core.WriteError(w, pErr.Status, pErr.Message)
		return
	}
	unlockedSess := s.auth.UnlockSession(w, r, fp)
	s.auth.ConfirmFiveMinutes(unlockedSess)
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"unlocked":   true,
		"csrf_token": unlockedSess.CSRFToken,
	})
}

func (s *DualHTTPServer) handleAccessConfirmation(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		sess, ok := s.requireUnlocked(w, r, false)
		if !ok {
			return
		}
		confirmed, _ := s.auth.IsConfirmed(sess)
		core.WriteJSON(w, http.StatusOK, map[string]any{"confirmed": confirmed})
		return
	}
	sess, ok := s.requireUnlocked(w, r, true)
	if !ok {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, pErr := s.auth.VerifyOrUpdatePIN(body.Password, nil); pErr != nil {
		core.WriteError(w, pErr.Status, pErr.Message)
		return
	}
	s.auth.ConfirmFiveMinutes(sess)
	core.WriteJSON(w, http.StatusOK, map[string]any{"confirmed": true})
}

func (s *DualHTTPServer) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireUnlocked(w, r, true)
	if !ok {
		return
	}
	var body struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	fp, pErr := s.auth.VerifyOrUpdatePIN(body.OldPassword, &body.NewPassword)
	if pErr != nil {
		core.WriteError(w, pErr.Status, pErr.Message)
		return
	}
	s.auth.UnlockSession(w, r, fp)
	s.auth.ConfirmFiveMinutes(sess)
	core.WriteJSON(w, http.StatusOK, map[string]any{"changed": true})
}

func (s *DualHTTPServer) handleDeviceSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, ok := s.requireUnlocked(w, r, false); !ok {
			return
		}
		rec, rev, err := ReadDualDeviceFile(s.dataDir)
		if err != nil {
			core.WriteError(w, http.StatusServiceUnavailable, "读取设备身份失败。")
			return
		}
		core.WriteJSON(w, http.StatusOK, map[string]any{
			"lock_screen_name": rec.LockScreenName,
			"name":             rec.DeviceName,
			"code":             rec.DeviceCode,
			"revision":         rev,
			"code_editable":    true,
		})
		return
	}
	if _, ok := s.requireUnlocked(w, r, true); !ok {
		return
	}
	if s.ota.IsUpdating() {
		core.WriteError(w, http.StatusConflict, "软件更新中，暂不能修改设备配置。")
		return
	}
	var body struct {
		Name           string  `json:"name"`
		Code           string  `json:"code"`
		Revision       string  `json:"revision"`
		LockScreenName *string `json:"lock_screen_name"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, rev, status, err := SaveDualIdentity(s.dataDir, body.Name, body.Code, body.LockScreenName, body.Revision)
	if err != nil {
		core.WriteError(w, status, err.Error())
		return
	}
	s.rt.StateTracker().Notify()
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"lock_screen_name": rec.LockScreenName,
		"name":             rec.DeviceName,
		"code":             rec.DeviceCode,
		"revision":         rev,
		"code_editable":    true,
	})
}

func (s *DualHTTPServer) handleDisplayAdjustments(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireUnlocked(w, r, true)
	if !ok {
		return
	}
	if s.ota.IsUpdating() {
		core.WriteError(w, http.StatusConflict, "软件更新中，暂不能修改显示设置。")
		return
	}
	if confirmed, _ := s.auth.IsConfirmed(sess); !confirmed {
		writeDualPasswordRequired(w)
		return
	}
	var body struct {
		Revision int                       `json:"revision"`
		Sheds    map[string]ShedAdjustment `json:"sheds"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	adj, status, err := SaveDualDisplayAdjustments(s.dataDir, body.Sheds, body.Revision)
	if err != nil {
		core.WriteError(w, status, err.Error())
		return
	}
	s.rt.SetDisplayAdjustments(adj)
	core.WriteJSON(w, http.StatusOK, adj)
}

func (s *DualHTTPServer) handleAcquisitionSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, ok := s.requireUnlocked(w, r, false); !ok {
			return
		}
		var sec, rev int
		_ = s.db.QueryRow(`SELECT interval_seconds, revision FROM dual_acq_settings WHERE id = 1`).Scan(&sec, &rev)
		core.WriteJSON(w, http.StatusOK, map[string]any{"interval_seconds": sec, "revision": rev})
		return
	}
	if _, ok := s.requireUnlocked(w, r, true); !ok {
		return
	}
	if s.ota.IsUpdating() {
		core.WriteError(w, http.StatusConflict, "软件更新中，暂不能修改采集间隔。")
		return
	}
	var body struct {
		IntervalSeconds int `json:"interval_seconds"`
		Revision        int `json:"revision"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil || body.IntervalSeconds < 1 || body.IntervalSeconds > 3600 || body.Revision < 1 {
		core.WriteError(w, http.StatusBadRequest, "采集保存间隔须为 1–3600 秒的整数，并提交有效版本。")
		return
	}
	res, err := s.db.Exec(`UPDATE dual_acq_settings SET interval_seconds = ?, revision = revision + 1 WHERE id = 1 AND revision = ?`, body.IntervalSeconds, body.Revision)
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "保存采集间隔失败。")
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		core.WriteError(w, http.StatusConflict, "采集间隔已被修改，请重新载入。")
		return
	}
	s.rt.SetAcquisitionInterval(body.IntervalSeconds)
	core.WriteJSON(w, http.StatusOK, map[string]any{"interval_seconds": body.IntervalSeconds, "revision": body.Revision + 1})
}

func (s *DualHTTPServer) handleEquipment(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rev, ports, devs, _, rearInst, err := s.rt.LoadActiveConfigRow()
		if err != nil {
			core.WriteError(w, http.StatusServiceUnavailable, "读取设备配置失败。")
			return
		}
		for i := range ports {
			serialbus.DefaultPortFormat(&ports[i])
		}
		fixedCatalog := BaseDualCatalog(rearInst)
		fullCatalog := make([]DualCatalogSlot, 0, len(fixedCatalog)+4)
		fullCatalog = append(fullCatalog, fixedCatalog...)
		for _, d := range devs {
			if IsDualRelayID(d.ID) {
				fullCatalog = append(fullCatalog, BuildRelayCatalogSlot(d))
			}
		}
		core.WriteJSON(w, http.StatusOK, map[string]any{
			"catalog_version":            CatalogVersion,
			"revision":                   rev,
			"rear_instruments_installed": rearInst,
			"simulation":                 false,
			"access_methods":             map[string]string{"rs485": "RS-485", "tcp": "TCP", "electrical": "电控"},
			"serial_ports":               ports,
			"relay_drivers":              AllowedDualRelayDrivers(),
			"devices":                    devs,
			"catalog":                    fullCatalog,
		})
		return
	}

	// POST /api/equipment: 创建不可变草稿并授予 60s equipment_confirmation
	sess, ok := s.requireUnlocked(w, r, true)
	if !ok {
		return
	}
	s.grantMu.Lock()
	delete(s.grants, sess.ID)
	s.grantMu.Unlock()

	var body struct {
		BaseRevision             int                    `json:"base_revision"`
		Devices                  []DualDeviceRow        `json:"devices"`
		SerialPorts              *[]serialbus.PortConfig `json:"serial_ports"`
		RearInstrumentsInstalled *bool                  `json:"rear_instruments_installed"`
		Password                 *string                `json:"password"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	curRev, curPorts, _, curInactive, _, err := s.rt.LoadActiveConfigRow()
	if err != nil {
		core.WriteError(w, http.StatusServiceUnavailable, "读取当前配置失败。")
		return
	}
	if curRev != body.BaseRevision {
		core.WriteError(w, http.StatusConflict, "配置已被修改，请重新载入。")
		return
	}

	nextPorts := curPorts
	if body.SerialPorts != nil {
		legacy := make(map[string]string)
		for _, p := range curPorts {
			legacy[p.ID] = p.Path
		}
		vp, pErr := serialbus.ValidatePorts(*body.SerialPorts, legacy)
		if pErr != nil {
			core.WriteError(w, http.StatusBadRequest, pErr.Error())
			return
		}
		nextPorts = vp
	}

	nextDevs := body.Devices
	nextInactive := curInactive
	if body.RearInstrumentsInstalled != nil {
		nextDevs, nextInactive = ApplyRearInstrumentsSwitch(nextDevs, nextInactive, *body.RearInstrumentsInstalled, nextPorts)
	}
	validatedDevs, _, vErr := ValidateDualConfiguration(nextDevs, nextPorts)
	if vErr != nil {
		core.WriteError(w, http.StatusBadRequest, vErr.Error())
		return
	}

	var fp string
	if body.Password != nil {
		verifiedFP, pErr := s.auth.VerifyOrUpdatePIN(*body.Password, nil)
		if pErr != nil {
			core.WriteError(w, pErr.Status, pErr.Message)
			return
		}
		s.auth.ConfirmFiveMinutes(sess)
		fp = verifiedFP
	} else {
		if confirmed, _ := s.auth.IsConfirmed(sess); !confirmed {
			writeDualPasswordRequired(w)
			return
		}
		fp = s.auth.CurrentFingerprint()
	}

	pBytes, _ := json.Marshal(nextPorts)
	dBytes, _ := json.Marshal(validatedDevs)
	inactBytes, _ := json.Marshal(nextInactive)
	res, err := s.db.Exec(`INSERT INTO dual_config_revisions(base_revision, catalog_version, serial_ports_json, devices_json, inactive_rear_json, created_at) VALUES(?, 7, ?, ?, ?, ?)`,
		curRev, string(pBytes), string(dBytes), string(inactBytes), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "创建配置草稿失败。")
		return
	}
	newRev64, _ := res.LastInsertId()
	newRev := int(newRev64)

	s.grantMu.Lock()
	s.grants[sess.ID] = equipConfirmationGrant{
		Revision:     newRev,
		BaseRevision: curRev,
		Fingerprint:  fp,
		ExpiresAt:    time.Now().Add(60 * time.Second),
	}
	s.grantMu.Unlock()

	core.WriteJSON(w, http.StatusCreated, map[string]any{
		"revision":      newRev,
		"base_revision": curRev,
	})
}

func (s *DualHTTPServer) handleDetectedPorts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, false); !ok {
		return
	}
	ports := serialbus.DetectedSystemPorts()
	adapters := make([]map[string]string, 0, len(ports))
	for _, p := range ports {
		adapters = append(adapters, map[string]string{"path": p, "label": p})
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{"ports": ports, "adapters": adapters})
}

func (s *DualHTTPServer) queryCommandByID(id string) (*CommandRecord, error) {
	var rec CommandRecord
	var pStr, rStr string
	var fin sql.NullString
	err := s.db.QueryRow(`SELECT id, action, payload_json, source, expires_at, created_at, status, result_json, finished_at FROM dual_commands WHERE id = ?`, id).
		Scan(&rec.ID, &rec.Action, &pStr, &rec.Source, &rec.ExpiresAt, &rec.CreatedAt, &rec.Status, &rStr, &fin)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(pStr), &rec.Payload)
	_ = json.Unmarshal([]byte(rStr), &rec.Result)
	if fin.Valid {
		rec.FinishedAt = &fin.String
	}
	return &rec, nil
}

func (s *DualHTTPServer) handleGetCommand(w http.ResponseWriter, _ *http.Request, cmdID string) {
	rec, err := s.queryCommandByID(cmdID)
	if errors.Is(err, sql.ErrNoRows) {
		core.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "命令不存在。"})
		return
	}
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "查询命令失败。")
		return
	}
	core.WriteJSON(w, http.StatusOK, rec)
}

func (s *DualHTTPServer) handleCommands(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		limit := parseLimitParam(r, 100, 1000)
		rows, err := s.db.Query(`SELECT id, action, payload_json, source, expires_at, created_at, status, result_json, finished_at FROM dual_commands ORDER BY created_at DESC LIMIT ?`, limit)
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "查询命令列表失败。")
			return
		}
		defer rows.Close()
		var items []CommandRecord
		for rows.Next() {
			var rec CommandRecord
			var pStr, rStr string
			var fin sql.NullString
			if rows.Scan(&rec.ID, &rec.Action, &pStr, &rec.Source, &rec.ExpiresAt, &rec.CreatedAt, &rec.Status, &rStr, &fin) == nil {
				_ = json.Unmarshal([]byte(pStr), &rec.Payload)
				_ = json.Unmarshal([]byte(rStr), &rec.Result)
				if fin.Valid {
					rec.FinishedAt = &fin.String
				}
				items = append(items, rec)
			}
		}
		if items == nil {
			items = []CommandRecord{}
		}
		core.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}

	// POST /api/commands
	sess, ok := s.requireUnlocked(w, r, true)
	if !ok {
		return
	}
	var body struct {
		ID        string         `json:"id"`
		Action    string         `json:"action"`
		Payload   map[string]any `json:"payload"`
		ExpiresAt string         `json:"expires_at"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := uuid.Parse(body.ID); err != nil || body.Action == "" || body.Payload == nil || body.ExpiresAt == "" {
		core.WriteError(w, http.StatusBadRequest, "命令字段格式不正确。")
		return
	}
	if _, err := parseTimeFlexible(body.ExpiresAt); err != nil {
		core.WriteError(w, http.StatusBadRequest, "命令有效期时间格式无效。")
		return
	}

	// 幂等检查
	if existing, err := s.queryCommandByID(body.ID); err == nil {
		p1, _ := json.Marshal(existing.Payload)
		p2, _ := json.Marshal(body.Payload)
		if existing.Action == body.Action && string(p1) == string(p2) && existing.ExpiresAt == body.ExpiresAt {
			core.WriteJSON(w, http.StatusOK, existing)
			return
		}
		core.WriteJSON(w, http.StatusConflict, map[string]any{"error": "id_conflict", "message": "命令编号已用于不同请求或来源。"})
		return
	}

	if body.Action == "set_stage_durations" {
		if confirmed, _ := s.auth.IsConfirmed(sess); !confirmed {
			writeDualPasswordRequired(w)
			return
		}
	}
	if body.Action == "activate_configuration" {
		rev := toIntDefault(body.Payload["revision"], 0)
		expRev := toIntDefault(body.Payload["expected_revision"], 0)
		s.grantMu.Lock()
		grant, hasG := s.grants[sess.ID]
		validGrant := hasG && grant.Revision == rev && grant.BaseRevision == expRev &&
			time.Now().Before(grant.ExpiresAt) && grant.Fingerprint == s.auth.CurrentFingerprint() &&
			(grant.CommandID == "" || grant.CommandID == body.ID)
		if validGrant {
			grant.CommandID = body.ID
			s.grants[sess.ID] = grant
		}
		s.grantMu.Unlock()
		if !validGrant {
			core.WriteError(w, http.StatusForbidden, "请重新输入密码确认设备配置。")
			return
		}
	}

	cmd := CommandRecord{
		ID:        body.ID,
		Action:    body.Action,
		Payload:   body.Payload,
		Source:    "local",
		ExpiresAt: body.ExpiresAt,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Status:    "accepted",
		Result:    map[string]any{},
	}
	if err := s.rt.EnqueueCommand(cmd); err != nil {
		core.WriteError(w, http.StatusInternalServerError, "写入控制命令失败。")
		return
	}
	core.WriteJSON(w, http.StatusAccepted, cmd)
}

func parseLimitParam(r *http.Request, def, max int) int {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return def
	}
	if v > max {
		return max
	}
	return v
}

func (s *DualHTTPServer) handleSamples(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := parseLimitParam(r, 300, 2000)
	fields := q.Get("fields")
	if fields == "" {
		fields = "full"
	}
	_, _, _, _, rearInst, _ := s.rt.LoadActiveConfigRow()
	cols := DualHistoryColumns(rearInst)

	hasFrom := q.Get("from") != ""
	hasTo := q.Get("to") != ""
	paginated := q.Get("page") != "" || q.Get("page_size") != "" || q.Get("snapshot_id") != ""

	if !hasFrom && !hasTo {
		rows, err := s.db.Query(`SELECT id, recorded_at, devices_json FROM dual_samples ORDER BY id DESC LIMIT ?`, limit)
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "查询采样记录失败。")
			return
		}
		defer rows.Close()
		var items []map[string]any
		for rows.Next() {
			var id int64
			var at, raw string
			if rows.Scan(&id, &at, &raw) == nil {
				var devs map[string]any
				_ = json.Unmarshal([]byte(raw), &devs)
				items = append(items, map[string]any{"id": id, "recorded_at": at, "devices": devs})
			}
		}
		// 翻转为时间升序
		for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
			items[i], items[j] = items[j], items[i]
		}
		if items == nil {
			items = []map[string]any{}
		}
		core.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "columns": cols})
		return
	}

	startT, err1 := parseTimeFlexible(q.Get("from"))
	endT, err2 := parseTimeFlexible(q.Get("to"))
	if err1 != nil || err2 != nil || !endT.After(startT) || endT.Sub(startT) > 366*24*time.Hour {
		core.WriteError(w, http.StatusBadRequest, "起止时间需包含时区，区间大于零且不超过 366 天。")
		return
	}
	startISO := startT.UTC().Format(time.RFC3339Nano)
	endISO := endT.UTC().Format(time.RFC3339Nano)

	if paginated {
		page := 1
		if pv, err := strconv.Atoi(q.Get("page")); err == nil && pv >= 1 {
			page = pv
		}
		pageSize := 7
		if psv, err := strconv.Atoi(q.Get("page_size")); err == nil && psv >= 1 && psv <= 100 {
			pageSize = psv
		}
		var snapshotID int64
		if sRaw := q.Get("snapshot_id"); sRaw != "" {
			snapshotID, _ = strconv.ParseInt(sRaw, 10, 64)
		} else {
			_ = s.db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM dual_samples WHERE recorded_at >= ? AND recorded_at <= ?`, startISO, endISO).Scan(&snapshotID)
		}
		var total int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM dual_samples WHERE recorded_at >= ? AND recorded_at <= ? AND id <= ?`, startISO, endISO, snapshotID).Scan(&total)
		pages := (total + pageSize - 1) / pageSize
		if pages < 1 {
			pages = 1
		}
		if page > pages {
			page = pages
		}
		offset := (page - 1) * pageSize
		rows, err := s.db.Query(`SELECT id, recorded_at, devices_json FROM dual_samples WHERE recorded_at >= ? AND recorded_at <= ? AND id <= ? ORDER BY recorded_at DESC, id DESC LIMIT ? OFFSET ?`,
			startISO, endISO, snapshotID, pageSize, offset)
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "查询分页历史失败。")
			return
		}
		defer rows.Close()
		var items []map[string]any
		for rows.Next() {
			var id int64
			var at, raw string
			if rows.Scan(&id, &at, &raw) == nil {
				var devs map[string]any
				_ = json.Unmarshal([]byte(raw), &devs)
				items = append(items, map[string]any{"id": id, "recorded_at": at, "devices": devs})
			}
		}
		if items == nil {
			items = []map[string]any{}
		}
		core.WriteJSON(w, http.StatusOK, map[string]any{
			"items":       items,
			"total":       total,
			"page":        page,
			"page_size":   pageSize,
			"pages":       pages,
			"snapshot_id": snapshotID,
			"downsampled": false,
			"columns":     cols,
		})
		return
	}

	rows, err := s.db.Query(`SELECT id, recorded_at, devices_json FROM dual_samples WHERE recorded_at >= ? AND recorded_at <= ? ORDER BY recorded_at ASC, id ASC`, startISO, endISO)
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "查询曲线采样失败。")
		return
	}
	defer rows.Close()
	type rawSample struct {
		id  int64
		at  string
		raw string
	}
	var all []rawSample
	for rows.Next() {
		var rs rawSample
		if rows.Scan(&rs.id, &rs.at, &rs.raw) == nil {
			all = append(all, rs)
		}
	}
	total := len(all)
	downsampled := false
	if total > limit && limit > 1 {
		downsampled = true
		sampled := make([]rawSample, limit)
		for i := 0; i < limit; i++ {
			idx := int(math.Round(float64(i*(total-1)) / float64(limit-1)))
			sampled[i] = all[idx]
		}
		all = sampled
	}
	chartIDs := []string{"front.sensor1", "front.sensor2", "front.sensor3", "rear.sensor1", "rear.sensor2", "rear.sensor3"}
	items := make([]map[string]any, 0, len(all))
	for _, rs := range all {
		var full map[string]map[string]any
		_ = json.Unmarshal([]byte(rs.raw), &full)
		if fields == "chart" {
			filtered := make(map[string]any, 6)
			for _, cid := range chartIDs {
				if dm, ok := full[cid]; ok {
					qual, _ := dm["quality"].(string)
					stale, _ := dm["stale"].(bool)
					vals := map[string]any{}
					if qual == "good" && !stale {
						if vm, ok2 := dm["values"].(map[string]any); ok2 {
							if tv, hasT := vm["temperature"]; hasT {
								vals["temperature"] = tv
							}
							if hv, hasH := vm["humidity"]; hasH {
								vals["humidity"] = hv
							}
						}
					}
					entry := map[string]any{"quality": qual, "values": vals}
					if stale {
						entry["stale"] = true
					}
					filtered[cid] = entry
				}
			}
			items = append(items, map[string]any{"id": rs.id, "recorded_at": rs.at, "devices": filtered})
		} else {
			items = append(items, map[string]any{"id": rs.id, "recorded_at": rs.at, "devices": full})
		}
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       total,
		"downsampled": downsampled,
		"columns":     cols,
	})
}

func (s *DualHTTPServer) handleBeams(w http.ResponseWriter, r *http.Request) {
	limit := parseLimitParam(r, 1000, 1000)
	rows, err := s.db.Query(`SELECT id, name, bridge, beam_type FROM dual_beams ORDER BY id ASC LIMIT ?`, limit)
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "查询梁片列表失败。")
		return
	}
	defer rows.Close()
	items := []string{}
	records := []map[string]string{}
	for rows.Next() {
		var id, name, bridge, bt string
		if rows.Scan(&id, &name, &bridge, &bt) == nil {
			items = append(items, id)
			records = append(records, map[string]string{"id": id, "name": name, "bridge": bridge, "beam_type": bt})
		}
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "records": records})
}

func (s *DualHTTPServer) handleTasks(w http.ResponseWriter, r *http.Request) {
	limit := parseLimitParam(r, 100, 1000)
	shed := r.URL.Query().Get("shed")
	var rows *sql.Rows
	var err error
	if shed != "" {
		rows, err = s.db.Query(`SELECT data_json FROM dual_tasks WHERE shed = ? ORDER BY updated_at DESC LIMIT ?`, shed, limit)
	} else {
		rows, err = s.db.Query(`SELECT data_json FROM dual_tasks ORDER BY updated_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "查询任务记录失败。")
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			var obj any
			if json.Unmarshal([]byte(raw), &obj) == nil {
				items = append(items, obj)
			}
		}
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *DualHTTPServer) handleEvents(w http.ResponseWriter, r *http.Request) {
	limit := parseLimitParam(r, 1000, 1000)
	rows, err := s.db.Query(`SELECT id, recorded_at, kind, data_json, acknowledged_at FROM dual_events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "查询事件记录失败。")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id int64
		var recAt, kind, dStr string
		var ack sql.NullString
		if rows.Scan(&id, &recAt, &kind, &dStr, &ack) == nil {
			var data any
			_ = json.Unmarshal([]byte(dStr), &data)
			var ackVal any
			if ack.Valid {
				ackVal = ack.String
			}
			items = append(items, map[string]any{
				"id":              id,
				"recorded_at":     recAt,
				"kind":            kind,
				"data":            data,
				"acknowledged_at": ackVal,
			})
		}
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *DualHTTPServer) handleAckEvent(w http.ResponseWriter, r *http.Request, idStr string) {
	if _, ok := s.requireUnlocked(w, r, true); !ok {
		return
	}
	evID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		core.WriteError(w, http.StatusNotFound, "报警不存在。")
		return
	}
	var acknowledgedAt string
	err = s.db.QueryRow(`UPDATE dual_events SET acknowledged_at = COALESCE(acknowledged_at, ?)
		WHERE id = ? AND kind IN ('device_offline','sensor_loss','output_failure','shutdown_output_failed')
		RETURNING acknowledged_at`, time.Now().UTC().Format(time.RFC3339Nano), evID).Scan(&acknowledgedAt)
	if errors.Is(err, sql.ErrNoRows) {
		core.WriteError(w, http.StatusNotFound, "报警不存在。")
		return
	}
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "报警确认未能保存，请稍后重试。")
		return
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
}

func (s *DualHTTPServer) handleGetMaintenanceScripts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, false); !ok {
		return
	}
	var beamCount int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM dual_beams`).Scan(&beamCount)

	var lastRun any
	var id, ver, stAt, finAt, st, resStr, msg string
	err := s.db.QueryRow(`SELECT id, version, started_at, finished_at, status, result_json, message FROM dual_script_runs WHERE script_id = 'rebuild-beam-catalog' ORDER BY finished_at DESC LIMIT 1`).
		Scan(&id, &ver, &stAt, &finAt, &st, &resStr, &msg)
	if err == nil {
		var resObj any
		_ = json.Unmarshal([]byte(resStr), &resObj)
		lastRun = map[string]any{
			"id":          id,
			"script_id":   "rebuild-beam-catalog",
			"version":     ver,
			"started_at":  stAt,
			"finished_at": finAt,
			"status":      st,
			"result":      resObj,
			"message":     msg,
		}
	}

	core.WriteJSON(w, http.StatusOK, map[string]any{
		"beam_count": beamCount,
		"scripts": []map[string]any{
			{
				"id":           "rebuild-beam-catalog",
				"name":         "重建梁片资料",
				"version":      "demo-200-v2",
				"description":  "更新本机梁片资料。",
				"count":        200,
				"confirmation": "将替换当前全部梁片资料，共200条。设备配置、养护任务和历史记录保留。",
				"last_run":     lastRun,
			},
		},
	})
}

func (s *DualHTTPServer) handleRunRebuildBeams(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, true); !ok {
		return
	}
	if s.ota.IsUpdating() {
		core.WriteError(w, http.StatusConflict, "软件更新中，暂不能执行维护脚本。")
		return
	}
	var body struct {
		Version   string `json:"version"`
		RequestID string `json:"request_id"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil || body.RequestID == "" {
		core.WriteError(w, http.StatusBadRequest, "缺少脚本请求标识。")
		return
	}
	if body.Version != "demo-200-v2" {
		core.WriteError(w, http.StatusConflict, "脚本版本已更新，请刷新页面后重试。")
		return
	}

	// 幂等检查
	var exID, exStAt, exFinAt, exSt, exRes, exMsg string
	if err := s.db.QueryRow(`SELECT id, started_at, finished_at, status, result_json, message FROM dual_script_runs WHERE request_id = ?`, body.RequestID).
		Scan(&exID, &exStAt, &exFinAt, &exSt, &exRes, &exMsg); err == nil {
		var rObj any
		_ = json.Unmarshal([]byte(exRes), &rObj)
		core.WriteJSON(w, http.StatusOK, map[string]any{
			"id": exID, "script_id": "rebuild-beam-catalog", "version": "demo-200-v2",
			"started_at": exStAt, "finished_at": exFinAt, "status": exSt, "result": rObj, "message": exMsg,
		})
		return
	}

	startedAt := time.Now().UTC().Format(time.RFC3339Nano)
	var prevCount int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM dual_beams`).Scan(&prevCount)

	tx, err := s.db.Begin()
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "启动梁片资料更新事务失败。")
		return
	}
	_, _ = tx.Exec(`DELETE FROM dual_beams`)
	stmt, err := tx.Prepare(`INSERT INTO dual_beams(id, name, bridge, beam_type) VALUES(?, ?, ?, '箱梁')`)
	if err != nil {
		_ = tx.Rollback()
		core.WriteError(w, http.StatusInternalServerError, "写入梁片资料失败。")
		return
	}
	for i := 1; i <= 200; i++ {
		bID := fmt.Sprintf("BEAM-%04d", i)
		bName := fmt.Sprintf("梁片 %04d", i)
		bridge := fmt.Sprintf("桥梁 %02d", ((i-1)/50)+1)
		_, _ = stmt.Exec(bID, bName, bridge)
	}
	_ = stmt.Close()

	runID := uuid.NewString()
	finAt := time.Now().UTC().Format(time.RFC3339Nano)
	resObj := map[string]any{"previous_count": prevCount, "count": 200}
	resBytes, _ := json.Marshal(resObj)
	msg := "已重建200条梁片资料。"
	_, _ = tx.Exec(`INSERT INTO dual_script_runs(id, script_id, version, request_id, started_at, finished_at, status, result_json, message) VALUES(?, 'rebuild-beam-catalog', 'demo-200-v2', ?, ?, ?, 'succeeded', ?, ?)`,
		runID, body.RequestID, startedAt, finAt, string(resBytes), msg)
	if err := tx.Commit(); err != nil {
		core.WriteError(w, http.StatusInternalServerError, "提交梁片资料失败。")
		return
	}

	core.WriteJSON(w, http.StatusOK, map[string]any{
		"id":          runID,
		"script_id":   "rebuild-beam-catalog",
		"version":     "demo-200-v2",
		"started_at":  startedAt,
		"finished_at": finAt,
		"status":      "succeeded",
		"result":      resObj,
		"message":     msg,
	})
}

func (s *DualHTTPServer) handleMqttTargets(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, ok := s.requireUnlocked(w, r, false); !ok {
			return
		}
		items, err := s.rt.Mqtt().List()
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "读取上传目标失败。")
			return
		}
		core.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	if _, ok := s.requireUnlocked(w, r, true); !ok {
		return
	}
	var in core.MqttUpsertInput
	if err := core.ReadJSONBody(r, &in); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	dto, status, err := s.rt.Mqtt().Create(in)
	if err != nil {
		core.WriteError(w, status, err.Error())
		return
	}
	core.WriteJSON(w, status, dto)
}

func (s *DualHTTPServer) handleMqttTargetItem(w http.ResponseWriter, r *http.Request, sub string) {
	if _, ok := s.requireUnlocked(w, r, true); !ok {
		return
	}
	if strings.HasSuffix(sub, "/send") && r.Method == http.MethodPost {
		id := strings.TrimSuffix(sub, "/send")
		status, err := s.rt.Mqtt().SendNow(id)
		if err != nil {
			core.WriteError(w, status, err.Error())
			return
		}
		core.WriteJSON(w, status, map[string]any{"message": "已请求上传，是否送达请查看服务器确认时间。"})
		return
	}
	id := sub
	if r.Method == http.MethodPut {
		raw, err := io.ReadAll(io.LimitReader(r.Body, core.MaxJSONBodyBytes))
		if err != nil {
			core.WriteError(w, http.StatusBadRequest, "读取请求失败。")
			return
		}
		dto, status, uErr := s.rt.Mqtt().Update(id, raw)
		if uErr != nil {
			core.WriteError(w, status, uErr.Error())
			return
		}
		core.WriteJSON(w, status, dto)
		return
	}
	if r.Method == http.MethodDelete {
		var body struct {
			Revision int `json:"revision"`
		}
		_ = core.ReadJSONBody(r, &body)
		status, dErr := s.rt.Mqtt().Delete(id, body.Revision)
		if dErr != nil {
			core.WriteError(w, status, dErr.Error())
			return
		}
		core.WriteJSON(w, status, map[string]any{"deleted": true})
		return
	}
	core.WriteError(w, http.StatusMethodNotAllowed, "不支持的请求方法。")
}

func (s *DualHTTPServer) handleLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, false); !ok {
		return
	}
	cat := r.URL.Query().Get("category")
	var extra []core.LogEntry

	if cat == "" || cat == "control" {
		rows, err := s.db.Query(`SELECT action, status, result_json, created_at FROM dual_commands WHERE status != 'accepted' ORDER BY created_at DESC LIMIT 100`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var act, st, resStr, at string
				if rows.Scan(&act, &st, &resStr, &at) == nil {
					var resMap map[string]any
					_ = json.Unmarshal([]byte(resStr), &resMap)
					msg, _ := resMap["message"].(string)
					if msg == "" {
						msg = st
					}
					e := core.NewLogEntry(time.Now(), "control", act, msg, st != "executed")
					e.At = at
					extra = append(extra, e)
				}
			}
		}
	}
	if cat == "" || cat == "alarm" {
		rows, err := s.db.Query(`SELECT recorded_at, kind, data_json FROM dual_events ORDER BY id DESC LIMIT 100`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var at, kind, dStr string
				if rows.Scan(&at, &kind, &dStr) == nil {
					var dm map[string]any
					_ = json.Unmarshal([]byte(dStr), &dm)
					subj, _ := dm["device_name"].(string)
					if subj == "" {
						subj = kind
					}
					msg, _ := dm["message"].(string)
					e := core.NewLogEntry(time.Now(), "alarm", subj, msg, kind != "device_recovered")
					e.At = at
					extra = append(extra, e)
				}
			}
		}
	}

	items, err := s.diag.Query(cat, nil, extra...)
	if err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"items":   items,
		"warning": "",
	})
}

func (s *DualHTTPServer) handleUpdates(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		core.WriteJSON(w, http.StatusOK, s.ota.Status())
		return
	}
	if _, ok := s.requireUnlocked(w, r, true); !ok {
		return
	}
	var body struct {
		Action    string `json:"action"`
		ReleaseID string `json:"release_id"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch body.Action {
	case "check":
		reqID, err := s.ota.TriggerCheck()
		if err != nil {
			core.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		core.WriteJSON(w, http.StatusAccepted, map[string]any{"request_id": reqID, "action": "check"})
	case "install":
		reqID, err := s.ota.TriggerInstall(body.ReleaseID, func() error {
			snap := s.rt.Snapshot()
			sheds, _ := snap["sheds"].(map[string]any)
			for _, sid := range []string{"front", "rear"} {
				if sm, ok := sheds[sid].(map[string]any); ok && sm["task"] != nil {
					return errors.New("安装更新前请先结束正在运行的自动养护任务。")
				}
			}
			return nil
		})
		if err != nil {
			s.diag.Append(core.NewLogEntry(time.Now(), "update", "提交更新请求", err.Error(), true))
			core.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		core.WriteJSON(w, http.StatusAccepted, map[string]any{"request_id": reqID, "action": "install"})
	default:
		core.WriteError(w, http.StatusBadRequest, "不支持的更新动作。")
	}
}

func (s *DualHTTPServer) handleWireTap(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, false); !ok {
		return
	}
	var since int64
	if raw := r.URL.Query().Get("since_seq"); raw != "" {
		since, _ = strconv.ParseInt(raw, 10, 64)
	}
	frames, latest := s.rt.WireTap().Recent(since, 100)
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"latest_seq": latest,
		"items":      frames,
	})
}
