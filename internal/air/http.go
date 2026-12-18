package air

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

type tankGrant struct {
	TankID      int
	Revision    int
	Token       string
	Fingerprint string
	Expires     time.Time
}

type AirHTTPServer struct {
	db         *sql.DB
	dataDir    string
	appVersion string
	auth       *core.AuthManager
	diag       *core.DiagnosticStore
	ota        *core.OTAManager
	rt         *AirRuntime

	grantMu    sync.Mutex
	grants     map[string]tankGrant // key: sessionID
}

func NewAirHTTPServer(db *sql.DB, dataDir, appVersion string, auth *core.AuthManager, diag *core.DiagnosticStore, ota *core.OTAManager, rt *AirRuntime) *AirHTTPServer {
	return &AirHTTPServer{
		db:         db,
		dataDir:    dataDir,
		appVersion: appVersion,
		auth:       auth,
		diag:       diag,
		ota:        ota,
		rt:         rt,
		grants:     make(map[string]tankGrant),
	}
}

func (s *AirHTTPServer) Handler(spa http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, "/api/") {
			spa.ServeHTTP(w, r)
			return
		}

		// 更新期间配置写保护
		if s.ota.IsUpdating() && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if p != "/api/access" && p != "/api/updates" && p != "/api/control" {
				core.WriteError(w, http.StatusConflict, "软件正在更新，配置暂时无法修改。")
				return
			}
		}

		switch {
		case p == "/api/health" && r.Method == http.MethodGet:
			s.handleHealth(w, r)
		case p == "/api/status" && r.Method == http.MethodGet:
			s.handleStatus(w, r)
		case p == "/api/access" && (r.Method == http.MethodPost || r.Method == http.MethodDelete):
			s.handleAccess(w, r)
		case p == "/api/access/confirmation" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
			s.handleAccessConfirmation(w, r)
		case p == "/api/access/password" && r.Method == http.MethodPost:
			s.handleChangePassword(w, r)
		case p == "/api/equipment" && r.Method == http.MethodGet:
			s.handleGetEquipment(w, r)
		case p == "/api/equipment/serial-ports" && r.Method == http.MethodGet:
			s.handleDetectedPorts(w, r)
		case p == "/api/equipment/serial-settings" && r.Method == http.MethodPut:
			s.handlePutSerialSettings(w, r)
		case p == "/api/device-settings" && (r.Method == http.MethodGet || r.Method == http.MethodPut):
			s.handleDeviceSettings(w, r)
		case p == "/api/acquisition-settings" && (r.Method == http.MethodGet || r.Method == http.MethodPut):
			s.handleAcquisitionSettings(w, r)
		case p == "/api/control" && r.Method == http.MethodPost:
			s.handlePostControl(w, r)
		case strings.HasPrefix(p, "/api/control/") && r.Method == http.MethodGet:
			s.handleGetControl(w, r, strings.TrimPrefix(p, "/api/control/"))
		case strings.HasPrefix(p, "/api/tanks/"):
			s.handleTanksRoute(w, r, strings.TrimPrefix(p, "/api/tanks/"))
		case p == "/api/samples" && r.Method == http.MethodGet:
			s.handleSamples(w, r)
		case p == "/api/energy" && r.Method == http.MethodGet:
			s.handleEnergy(w, r)
		case p == "/api/events" && r.Method == http.MethodGet:
			s.handleEvents(w, r)
		case strings.HasPrefix(p, "/api/events/") && strings.HasSuffix(p, "/ack") && r.Method == http.MethodPost:
			idStr := strings.TrimSuffix(strings.TrimPrefix(p, "/api/events/"), "/ack")
			s.handleAckEvent(w, r, idStr)
		case p == "/api/maintenance-scripts" && r.Method == http.MethodGet:
			if _, ok := s.requireUnlocked(w, r, false); !ok {
				return
			}
			core.WriteJSON(w, http.StatusOK, map[string]any{"items": []any{}})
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

func (s *AirHTTPServer) requireUnlocked(w http.ResponseWriter, r *http.Request, checkCSRF bool) (*core.SessionData, bool) {
	sess, unlocked := s.auth.IsUnlocked(r)
	if !unlocked {
		core.WriteError(w, http.StatusForbidden, "请先输入密码解锁。")
		return nil, false
	}
	if checkCSRF && !s.auth.VerifyCSRF(r, sess) {
		core.WriteError(w, http.StatusForbidden, "CSRF 令牌无效或已过期，请重试。")
		return nil, false
	}
	return sess, true
}

func writeConfirmationRequired(w http.ResponseWriter, status int, msg string) {
	core.WriteJSON(w, status, map[string]any{
		"message":               msg,
		"confirmation_required": true,
	})
}

func (s *AirHTTPServer) handleHealth(w http.ResponseWriter, _ *http.Request) {
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"healthy": s.rt.Healthy(),
		"product": ProductID,
		"version": s.appVersion,
	})
}

func (s *AirHTTPServer) handleStatus(w http.ResponseWriter, r *http.Request) {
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

	readings, writable, intents, cfgRev, acqSec := s.rt.Snapshot()
	ident, identRev, _ := ReadAirDeviceIdentity(s.dataDir)
	tanks, _ := s.rt.LoadTankSettingsFromDB()
	if tanks == nil {
		tanks = []TankSettingsRow{}
	}

	core.WriteJSON(w, http.StatusOK, map[string]any{
		"seq":            seq,
		"product":        ProductID,
		"version":        s.appVersion,
		"healthy":        s.rt.Healthy(),
		"software_name":  ProductName,
		"catalog_version": CatalogVersion,
		"unlocked":       unlocked,
		"csrf_token":     sess.CSRFToken,
		"identity": map[string]any{
			"lock_screen_name": ident.LockScreenName,
			"name":             ident.DeviceName,
			"code":             ident.DeviceCode,
			"revision":         identRev,
			"code_editable":    true,
		},
		"configuration_revision":       cfgRev,
		"acquisition_interval_seconds": acqSec,
		"server_time":                  time.Now().Format(time.RFC3339Nano),
		"devices":                      s.rt.buildStatusDevicesMap(readings),
		"tanks":                        tanks,
		"writable_outputs":             writable,
		"manual_intents":               intents,
		"control_available":            len(writable) > 0,
	})
}

func (s *AirHTTPServer) handleAccess(w http.ResponseWriter, r *http.Request) {
	sess := s.auth.GetOrCreateSession(w, r)
	if !s.auth.VerifyCSRF(r, sess) {
		core.WriteError(w, http.StatusForbidden, "CSRF 令牌无效或已过期，请重试。")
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

func (s *AirHTTPServer) handleAccessConfirmation(w http.ResponseWriter, r *http.Request) {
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

func (s *AirHTTPServer) handleChangePassword(w http.ResponseWriter, r *http.Request) {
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
	if body.NewPassword == "" {
		core.WriteError(w, http.StatusBadRequest, "请输入新密码。")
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

func (s *AirHTTPServer) loadCurrentConfig() (int, []serialbus.PortConfig, []ConfiguredDevice, error) {
	var rev int
	var pStr, dStr string
	if err := s.db.QueryRow(`SELECT revision, serial_ports_json, devices_json FROM air_device_config WHERE id = 1`).Scan(&rev, &pStr, &dStr); err != nil {
		return 0, nil, nil, err
	}
	var ports []serialbus.PortConfig
	var devs []ConfiguredDevice
	_ = json.Unmarshal([]byte(pStr), &ports)
	_ = json.Unmarshal([]byte(dStr), &devs)
	validated, err := ValidateConfiguration(devs, ports)
	if err == nil {
		devs = validated
	}
	return rev, ports, devs, nil
}

func (s *AirHTTPServer) handleGetEquipment(w http.ResponseWriter, _ *http.Request) {
	rev, ports, devs, err := s.loadCurrentConfig()
	if err != nil {
		core.WriteError(w, http.StatusServiceUnavailable, "读取设备配置失败。")
		return
	}
	cfgMap := make(map[string]ConfiguredDevice, len(devs))
	for _, d := range devs {
		cfgMap[d.ID] = d
	}

	outDevs := make([]map[string]any, 0, len(devs))
	for _, slot := range catalogSlots {
		cd := cfgMap[slot.ID]
		protoLabel := slot.ProtocolLabel
		if slot.ProtocolOptions != nil {
			protoLabel = slot.ProtocolOptions[cd.Protocol]
		}
		item := map[string]any{
			"id":             slot.ID,
			"name":           slot.Name,
			"kind":           slot.Kind,
			"protocol_id":    slot.ProtocolID,
			"protocol_label": protoLabel,
			"access_methods": slot.AccessMethods,
			"metrics":        slot.Metrics,
			"enabled":        cd.Enabled,
			"protocol":       cd.Protocol,
			"address":        cd.Address,
			"access":         cd.Access,
			"quality":        "disabled",
		}
		if slot.ProtocolOptions != nil {
			item["protocol_options"] = slot.ProtocolOptions
		}
		outDevs = append(outDevs, item)
	}
	for _, cd := range devs {
		if !IsRelayID(cd.ID) {
			continue
		}
		metrics, ioCh, label := RelayMetricsAndChannels(cd.Protocol)
		outDevs = append(outDevs, map[string]any{
			"id":             cd.ID,
			"name":           cd.Name,
			"kind":           "relay",
			"protocol":       cd.Protocol,
			"protocol_id":    cd.Protocol,
			"protocol_label": label,
			"access_methods": []string{"rs485"},
			"enabled":        true,
			"address":        cd.Address,
			"access":         cd.Access,
			"io_channels":    ioCh,
			"metrics":        metrics,
			"quality":        "offline",
		})
	}

	core.WriteJSON(w, http.StatusOK, map[string]any{
		"product":              ProductID,
		"revision":             rev,
		"serial_ports":         ports,
		"relay_read_available": true,
		"relay_drivers":        AllowedRelayDrivers(),
		"devices":              outDevs,
	})
}

func (s *AirHTTPServer) handleDetectedPorts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, false); !ok {
		return
	}
	ports := serialbus.DetectedSystemPorts()
	adapters := make([]map[string]string, 0, len(ports))
	for _, p := range ports {
		adapters = append(adapters, map[string]string{"path": p, "label": p})
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"ports":    ports,
		"adapters": adapters,
	})
}

func (s *AirHTTPServer) handlePutSerialSettings(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireUnlocked(w, r, true)
	if !ok {
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, core.MaxJSONBodyBytes))
	if err != nil {
		core.WriteError(w, http.StatusBadRequest, "读取请求失败。")
		return
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		core.WriteError(w, http.StatusBadRequest, "配置数据格式不正确。")
		return
	}
	var baseRev int
	if bRaw, ok := payload["base_revision"]; !ok || json.Unmarshal(bRaw, &baseRev) != nil || baseRev < 1 {
		core.WriteError(w, http.StatusBadRequest, "缺少有效的配置版本号。")
		return
	}

	curRev, curPorts, curDevs, err := s.loadCurrentConfig()
	if err != nil {
		core.WriteError(w, http.StatusServiceUnavailable, "读取当前配置失败。")
		return
	}
	if curRev != baseRev {
		core.WriteError(w, http.StatusConflict, "配置已被修改，请重新载入。")
		return
	}

	nextPorts := curPorts
	nextDevs := make([]ConfiguredDevice, len(curDevs))
	copy(nextDevs, curDevs)

	// 兼容全部 8 种前端配置提交形态
	if spRaw, hasSP := payload["serial_ports"]; hasSP {
		var spIn []serialbus.PortConfig
		if err := json.Unmarshal(spRaw, &spIn); err != nil {
			core.WriteError(w, http.StatusBadRequest, "串口清单格式不正确。")
			return
		}
		legacy := make(map[string]string)
		for _, p := range curPorts {
			legacy[p.ID] = p.Path
		}
		validatedPorts, err := serialbus.ValidatePorts(spIn, legacy)
		if err != nil {
			core.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		nextPorts = validatedPorts
	} else if urRaw, hasUR := payload["upsert_relay"]; hasUR {
		var ur struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Protocol string `json:"protocol"`
			Address  int    `json:"address"`
			Bus      string `json:"bus"`
		}
		if err := json.Unmarshal(urRaw, &ur); err != nil || !IsRelayID(ur.ID) {
			core.WriteError(w, http.StatusBadRequest, "继电器参数不正确。")
			return
		}
		addr := ur.Address
		newRel := ConfiguredDevice{
			ID:       ur.ID,
			Name:     strings.TrimSpace(ur.Name),
			Kind:     "relay",
			Enabled:  true,
			Protocol: ur.Protocol,
			Address:  &addr,
			Access:   DeviceAccess{Type: "rs485", Bus: ur.Bus},
		}
		replaced := false
		for i := range nextDevs {
			if nextDevs[i].ID == ur.ID {
				nextDevs[i] = newRel
				replaced = true
				break
			}
		}
		if !replaced {
			nextDevs = append(nextDevs, newRel)
		}
	} else if drRaw, hasDR := payload["delete_relay"]; hasDR {
		var delID string
		if err := json.Unmarshal(drRaw, &delID); err != nil || !IsRelayID(delID) {
			core.WriteError(w, http.StatusBadRequest, "继电器标识无效。")
			return
		}
		var usedBy []string
		for _, d := range nextDevs {
			if d.Enabled && !IsRelayID(d.ID) && d.Access.Type == "electrical" && d.Access.Module == delID {
				usedBy = append(usedBy, d.Name)
			}
		}
		if len(usedBy) > 0 {
			core.WriteError(w, http.StatusBadRequest, fmt.Sprintf("该继电器正在被 %s 使用，请先停用对应设备或更换继电器。", strings.Join(usedBy, "、")))
			return
		}
		var filtered []ConfiguredDevice
		for _, d := range nextDevs {
			if d.ID == delID {
				continue
			}
			if !IsRelayID(d.ID) && d.Access.Type == "electrical" && d.Access.Module == delID {
				d.Access.Module = ""
				d.Access.Channel = nil
			}
			filtered = append(filtered, d)
		}
		nextDevs = filtered
	} else if devsRaw, hasDevs := payload["devices"]; hasDevs {
		var inDevs []ConfiguredDevice
		if err := json.Unmarshal(devsRaw, &inDevs); err != nil {
			core.WriteError(w, http.StatusBadRequest, "设备清单格式不正确。")
			return
		}
		nextDevs = inDevs
	} else if didRaw, hasDID := payload["device_id"]; hasDID {
		var devID string
		if err := json.Unmarshal(didRaw, &devID); err != nil {
			core.WriteError(w, http.StatusBadRequest, "设备标识无效。")
			return
		}
		idx := -1
		for i := range nextDevs {
			if nextDevs[i].ID == devID {
				idx = i
				break
			}
		}
		if idx < 0 {
			core.WriteError(w, http.StatusBadRequest, "未找到指定设备。")
			return
		}
		target := nextDevs[idx]
		if enRaw, ok := payload["enabled"]; ok {
			_ = json.Unmarshal(enRaw, &target.Enabled)
		}
		if modRaw, ok := payload["module"]; ok {
			target.Access.Type = "electrical"
			_ = json.Unmarshal(modRaw, &target.Access.Module)
			if chRaw, hasCh := payload["channel"]; hasCh {
				var ch *int
				_ = json.Unmarshal(chRaw, &ch)
				target.Access.Channel = ch
			}
		}
		if busRaw, ok := payload["bus"]; ok {
			target.Access.Type = "rs485"
			_ = json.Unmarshal(busRaw, &target.Access.Bus)
		}
		if protoRaw, ok := payload["protocol"]; ok {
			_ = json.Unmarshal(protoRaw, &target.Protocol)
		}
		if addrRaw, ok := payload["address"]; ok {
			var addr *int
			_ = json.Unmarshal(addrRaw, &addr)
			target.Address = addr
		}
		nextDevs[idx] = target
	} else {
		core.WriteError(w, http.StatusBadRequest, "未识别的配置修改内容。")
		return
	}

	validatedDevs, err := ValidateConfiguration(nextDevs, nextPorts)
	if err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	// 校验 5 分钟免密确认窗口或本次提交的密码
	if pwRaw, hasPw := payload["password"]; hasPw {
		var pw string
		_ = json.Unmarshal(pwRaw, &pw)
		if _, pErr := s.auth.VerifyOrUpdatePIN(pw, nil); pErr != nil {
			core.WriteError(w, pErr.Status, pErr.Message)
			return
		}
		s.auth.ConfirmFiveMinutes(sess)
	} else {
		if confirmed, _ := s.auth.IsConfirmed(sess); !confirmed {
			writeConfirmationRequired(w, http.StatusForbidden, "请重新输入密码。")
			return
		}
	}

	pJSON, _ := json.Marshal(nextPorts)
	dJSON, _ := json.Marshal(validatedDevs)
	res, err := s.db.Exec(`UPDATE air_device_config SET revision = revision + 1, serial_ports_json = ?, devices_json = ? WHERE id = 1 AND revision = ?`,
		string(pJSON), string(dJSON), baseRev)
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "保存配置失败。")
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		core.WriteError(w, http.StatusConflict, "配置已被修改，请重新载入。")
		return
	}
	_ = s.rt.ReloadFromDB()
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"revision":     baseRev + 1,
		"serial_ports": nextPorts,
	})
}

func (s *AirHTTPServer) handleTanksRoute(w http.ResponseWriter, r *http.Request, sub string) {
	parts := strings.Split(sub, "/")
	if len(parts) != 2 {
		core.WriteError(w, http.StatusNotFound, "接口不存在。")
		return
	}
	tankID, err := strconv.Atoi(parts[0])
	if err != nil || tankID < 1 || tankID > 3 {
		core.WriteError(w, http.StatusNotFound, "水箱编号无效。")
		return
	}
	action := parts[1]

	sess, ok := s.requireUnlocked(w, r, true)
	if !ok {
		return
	}

	loadTank := func() (TankSettingsRow, error) {
		tanks, err := s.rt.LoadTankSettingsFromDB()
		if err != nil {
			return TankSettingsRow{}, err
		}
		for _, t := range tanks {
			if t.TankID == tankID {
				return t, nil
			}
		}
		return TankSettingsRow{}, errors.New("水箱配置不存在")
	}

	switch {
	case action == "settings-access" && r.Method == http.MethodPost:
		var body struct {
			Password *string `json:"password"`
		}
		if err := core.ReadJSONBody(r, &body); err != nil {
			core.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.grantMu.Lock()
		delete(s.grants, sess.ID)
		s.grantMu.Unlock()

		if body.Password != nil {
			if _, pErr := s.auth.VerifyOrUpdatePIN(*body.Password, nil); pErr != nil {
				core.WriteError(w, pErr.Status, pErr.Message)
				return
			}
			s.auth.ConfirmFiveMinutes(sess)
		} else {
			if confirmed, _ := s.auth.IsConfirmed(sess); !confirmed {
				writeConfirmationRequired(w, http.StatusForbidden, "请重新输入密码。")
				return
			}
		}
		row, err := loadTank()
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "读取水箱配置失败。")
			return
		}
		token := uuid.NewString()
		s.grantMu.Lock()
		s.grants[sess.ID] = tankGrant{
			TankID:      tankID,
			Revision:    row.Revision,
			Token:       token,
			Fingerprint: s.auth.CurrentFingerprint(),
			Expires:     time.Now().Add(5 * time.Minute),
		}
		s.grantMu.Unlock()
		core.WriteJSON(w, http.StatusOK, map[string]any{
			"settings":     row,
			"confirmation": token,
		})

	case action == "settings" && r.Method == http.MethodPut:
		var body struct {
			Low          *float64 `json:"low"`
			Mid          *float64 `json:"mid"`
			High         *float64 `json:"high"`
			Start        *float64 `json:"start"`
			Stop         *float64 `json:"stop"`
			DelayMinutes int      `json:"delay_minutes"`
			Revision     int      `json:"revision"`
			Confirmation string   `json:"confirmation"`
		}
		if err := core.ReadJSONBody(r, &body); err != nil {
			core.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		row, err := loadTank()
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "读取水箱配置失败。")
			return
		}
		mid := row.Mid
		if body.Mid != nil {
			mid = *body.Mid
		} else if body.Start != nil {
			mid = *body.Start
		}
		high := row.High
		if body.High != nil {
			high = *body.High
		} else if body.Stop != nil {
			high = *body.Stop
		}
		low := row.Low
		if body.Low != nil {
			low = *body.Low
		} else if low >= mid && mid > 0 {
			low = math.Round((mid/2.0)*1000.0) / 1000.0
		}
		if math.IsNaN(low) || math.IsNaN(mid) || math.IsNaN(high) || !(0 <= low && low < mid && mid < high && high <= 2.0) {
			core.WriteError(w, http.StatusBadRequest, "水位须在0–2米之间，且满足 低水位 < 中水位 < 高水位。")
			return
		}
		if body.DelayMinutes < 1 || body.DelayMinutes > 1440 {
			core.WriteError(w, http.StatusBadRequest, "延迟时间须为1–1440之间的整数分钟。")
			return
		}

		s.grantMu.Lock()
		grant, hasGrant := s.grants[sess.ID]
		s.grantMu.Unlock()
		if !hasGrant || grant.TankID != tankID || grant.Revision != body.Revision || grant.Token != body.Confirmation ||
			time.Now().After(grant.Expires) || grant.Fingerprint != s.auth.CurrentFingerprint() {
			writeConfirmationRequired(w, http.StatusConflict, "设置确认已失效，请重新输入密码。")
			return
		}

		res, err := s.db.Exec(`UPDATE air_tank_settings SET low_level=?, start_level=?, stop_level=?, delay_minutes=?, revision=revision+1 WHERE tank_id=? AND revision=?`,
			low, mid, high, body.DelayMinutes, tankID, body.Revision)
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "保存水箱设置失败。")
			return
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			core.WriteError(w, http.StatusConflict, "设置已变更，请重新打开设置。")
			return
		}
		s.grantMu.Lock()
		delete(s.grants, sess.ID)
		s.grantMu.Unlock()

		_ = s.rt.ReloadFromDB()
		updated, _ := loadTank()
		core.WriteJSON(w, http.StatusOK, updated)

	case action == "mode" && r.Method == http.MethodPost:
		var body struct {
			Role     string `json:"role"`
			Mode     string `json:"mode"`
			Revision int    `json:"revision"`
		}
		if err := core.ReadJSONBody(r, &body); err != nil {
			core.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Role == "device" {
			if tankID == 2 {
				core.WriteError(w, http.StatusBadRequest, "净水器跟随3号补水阀同步运行，不支持切换控制方式。")
			} else {
				core.WriteError(w, http.StatusBadRequest, "循环泵仅支持手动开关，不支持切换自动模式。")
			}
			return
		}
		if body.Role != "valve" || (body.Mode != "auto" && body.Mode != "manual") || body.Revision < 1 {
			core.WriteError(w, http.StatusBadRequest, "模式切换参数不正确。")
			return
		}
		row, err := loadTank()
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "读取水箱配置失败。")
			return
		}
		if row.Mode == body.Mode {
			core.WriteJSON(w, http.StatusOK, row)
			return
		}
		if body.Mode == "auto" {
			if _, _, devs, cfgErr := s.loadCurrentConfig(); cfgErr == nil {
				tank := Tanks[tankID]
				valveEnabled := false
				levelEnabled := false
				for _, d := range devs {
					if d.ID == tank.ValveID && d.Enabled {
						valveEnabled = true
					}
					if d.ID == tank.LevelID && d.Enabled {
						levelEnabled = true
					}
				}
				if valveEnabled && !levelEnabled {
					core.WriteError(w, http.StatusBadRequest, "请先在设备管理中接入并启用该水箱液位传感器，再切换自动模式。")
					return
				}
			}
		}
		res, err := s.db.Exec(`UPDATE air_tank_settings SET valve_mode=?, revision=revision+1 WHERE tank_id=? AND revision=?`,
			body.Mode, tankID, body.Revision)
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "更新控制方式失败。")
			return
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			core.WriteError(w, http.StatusConflict, "设置已变更，请重新载入。")
			return
		}
		_ = s.rt.ReloadFromDB()
		updated, _ := loadTank()
		core.WriteJSON(w, http.StatusOK, updated)

	default:
		core.WriteError(w, http.StatusNotFound, "接口不存在。")
	}
}

func (s *AirHTTPServer) handlePostControl(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, true); !ok {
		return
	}
	var body struct {
		ID      string `json:"id"`
		TankID  int    `json:"tank_id"`
		Role    string `json:"role"`
		Enabled *bool  `json:"enabled"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := uuid.Parse(body.ID); err != nil || body.TankID < 1 || body.TankID > 3 || (body.Role != "valve" && body.Role != "device") || body.Enabled == nil {
		core.WriteError(w, http.StatusBadRequest, "控制指令参数不正确。")
		return
	}

	// 幂等检查
	var exTank, exEn, exFC int
	var exRole, exStatus, exMsg string
	err := s.db.QueryRow(`SELECT tank_id, role, enabled, status, message, feedback_confirmed FROM air_control_commands WHERE id = ?`, body.ID).
		Scan(&exTank, &exRole, &exEn, &exStatus, &exMsg, &exFC)
	if err == nil {
		if exTank == body.TankID && exRole == body.Role && (exEn != 0) == *body.Enabled {
			core.WriteJSON(w, http.StatusOK, map[string]any{
				"id":                 body.ID,
				"tank_id":            exTank,
				"role":               exRole,
				"enabled":            exEn != 0,
				"status":             exStatus,
				"message":            exMsg,
				"feedback_confirmed": exFC != 0,
			})
			return
		}
		core.WriteError(w, http.StatusConflict, "指令编号已用于其他操作。")
		return
	}

	if *body.Enabled && s.ota.IsUpdating() {
		core.WriteError(w, http.StatusConflict, "软件正在更新，请稍后重试。")
		return
	}

	status, errMsg := s.rt.SubmitManualCommand(body.ID, body.TankID, body.Role, *body.Enabled)
	if status != http.StatusAccepted {
		s.diag.Append(core.NewLogEntry(time.Now(), "control", "提交设备操作", errMsg, true))
		core.WriteError(w, status, errMsg)
		return
	}
	core.WriteJSON(w, http.StatusAccepted, map[string]any{
		"id":                 body.ID,
		"tank_id":            body.TankID,
		"role":               body.Role,
		"enabled":            *body.Enabled,
		"status":             "accepted",
		"message":            "",
		"feedback_confirmed": false,
	})
}

func (s *AirHTTPServer) handleGetControl(w http.ResponseWriter, r *http.Request, cmdID string) {
	if _, ok := s.requireUnlocked(w, r, false); !ok {
		return
	}
	var tankID, en, fc int
	var role, status, msg string
	err := s.db.QueryRow(`SELECT tank_id, role, enabled, status, message, feedback_confirmed FROM air_control_commands WHERE id = ?`, cmdID).
		Scan(&tankID, &role, &en, &status, &msg, &fc)
	if errors.Is(err, sql.ErrNoRows) {
		core.WriteError(w, http.StatusNotFound, "指令不存在。")
		return
	}
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "查询指令失败。")
		return
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"id":                 cmdID,
		"tank_id":            tankID,
		"role":               role,
		"enabled":            en != 0,
		"status":             status,
		"message":            msg,
		"feedback_confirmed": fc != 0,
	})
}

func (s *AirHTTPServer) handleDeviceSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, ok := s.requireUnlocked(w, r, false); !ok {
			return
		}
		rec, rev, err := ReadAirDeviceIdentity(s.dataDir)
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
	var body struct {
		Name           string `json:"name"`
		Code           string `json:"code"`
		LockScreenName string `json:"lock_screen_name"`
		Revision       string `json:"revision"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, rev, status, err := SaveAirDeviceIdentity(s.dataDir, body.Name, body.Code, body.LockScreenName, body.Revision)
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

func (s *AirHTTPServer) handleAcquisitionSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, ok := s.requireUnlocked(w, r, false); !ok {
			return
		}
		var sec, rev int
		_ = s.db.QueryRow(`SELECT interval_seconds, revision FROM air_acquisition_settings WHERE id = 1`).Scan(&sec, &rev)
		core.WriteJSON(w, http.StatusOK, map[string]any{"interval_seconds": sec, "revision": rev})
		return
	}
	if _, ok := s.requireUnlocked(w, r, true); !ok {
		return
	}
	var body struct {
		IntervalSeconds int `json:"interval_seconds"`
		Revision        int `json:"revision"`
	}
	if err := core.ReadJSONBody(r, &body); err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.IntervalSeconds < 1 || body.IntervalSeconds > 3600 || body.Revision < 1 {
		core.WriteError(w, http.StatusBadRequest, "历史记录保存间隔须为 1–3600 秒的整数，并提交当前版本。")
		return
	}
	res, err := s.db.Exec(`UPDATE air_acquisition_settings SET interval_seconds = ?, revision = revision + 1 WHERE id = 1 AND revision = ?`,
		body.IntervalSeconds, body.Revision)
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "保存设置失败。")
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		core.WriteError(w, http.StatusConflict, "设置已被修改，请重新载入。")
		return
	}
	s.rt.SetAcquisitionInterval(body.IntervalSeconds)
	core.WriteJSON(w, http.StatusOK, map[string]any{"interval_seconds": body.IntervalSeconds, "revision": body.Revision + 1})
}

func parseTimeRangeQuery(r *http.Request) (string, string, error) {
	now := time.Now().UTC()
	endT := now
	startT := now.Add(-24 * time.Hour)
	if toRaw := r.URL.Query().Get("to"); toRaw != "" {
		t, err := time.Parse(time.RFC3339Nano, toRaw)
		if err != nil {
			t, err = time.Parse(time.RFC3339, toRaw)
		}
		if err != nil {
			return "", "", errors.New("请选择有效时间范围，最长366天。")
		}
		endT = t.UTC()
	}
	if fromRaw := r.URL.Query().Get("from"); fromRaw != "" {
		t, err := time.Parse(time.RFC3339Nano, fromRaw)
		if err != nil {
			t, err = time.Parse(time.RFC3339, fromRaw)
		}
		if err != nil {
			return "", "", errors.New("请选择有效时间范围，最长366天。")
		}
		startT = t.UTC()
	} else {
		startT = endT.Add(-24 * time.Hour)
	}
	diff := endT.Sub(startT)
	if diff <= 0 || diff > 366*24*time.Hour {
		return "", "", errors.New("请选择有效时间范围，最长366天。")
	}
	return startT.Format(time.RFC3339Nano), endT.Format(time.RFC3339Nano), nil
}

func (s *AirHTTPServer) handleSamples(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, false); !ok {
		return
	}
	startISO, endISO, err := parseTimeRangeQuery(r)
	if err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	if r.URL.Query().Get("view") == "curve" {
		rows, err := s.db.Query(`SELECT id, recorded_at, devices_json FROM air_samples WHERE recorded_at >= ? AND recorded_at <= ? ORDER BY recorded_at ASC, id ASC`, startISO, endISO)
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "查询温度曲线失败。")
			return
		}
		defer rows.Close()
		type sampleRec struct {
			id  int64
			at  string
			raw string
		}
		var all []sampleRec
		for rows.Next() {
			var sr sampleRec
			if rows.Scan(&sr.id, &sr.at, &sr.raw) == nil {
				all = append(all, sr)
			}
		}
		if len(all) > 1000 {
			sampled := make([]sampleRec, 1000)
			total := len(all)
			for i := 0; i < 1000; i++ {
				idx := int(math.Round(float64(i*(total-1)) / 999.0))
				sampled[i] = all[idx]
			}
			all = sampled
		}
		chartSensors := []string{"cabinet.temperature1", "cabinet.temperature2", "cabinet.temperature3"}
		items := make([]map[string]any, 0, len(all))
		for _, sr := range all {
			var full map[string]map[string]any
			_ = json.Unmarshal([]byte(sr.raw), &full)
			filtered := make(map[string]any, 3)
			for _, sid := range chartSensors {
				if d, ok := full[sid]; ok {
					qual, _ := d["quality"].(string)
					stale, _ := d["stale"].(bool)
					valsOut := map[string]any{}
					if qual == "good" && !stale {
						if vm, ok := d["values"].(map[string]any); ok {
							if tv, hasT := vm["temperature"]; hasT && tv != nil {
								valsOut["temperature"] = tv
							}
						}
					}
					entry := map[string]any{"quality": qual, "values": valsOut}
					if stale {
						entry["stale"] = true
					}
					filtered[sid] = entry
				}
			}
			items = append(items, map[string]any{"id": sr.id, "recorded_at": sr.at, "devices": filtered})
		}
		core.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}

	page := 1
	if pRaw := r.URL.Query().Get("page"); pRaw != "" {
		if pv, pErr := strconv.Atoi(pRaw); pErr == nil && pv >= 1 {
			page = pv
		} else {
			core.WriteError(w, http.StatusBadRequest, "页码无效。")
			return
		}
	}
	var snapshotID int64
	if sRaw := r.URL.Query().Get("snapshot_id"); sRaw != "" {
		sv, sErr := strconv.ParseInt(sRaw, 10, 64)
		if sErr != nil || sv < 0 {
			core.WriteError(w, http.StatusBadRequest, "页码无效。")
			return
		}
		snapshotID = sv
	} else {
		_ = s.db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM air_samples WHERE recorded_at >= ? AND recorded_at <= ?`, startISO, endISO).Scan(&snapshotID)
	}

	var total int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM air_samples WHERE recorded_at >= ? AND recorded_at <= ? AND id <= ?`, startISO, endISO, snapshotID).Scan(&total)
	pages := (total + 6) / 7
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	offset := (page - 1) * 7

	rows, err := s.db.Query(`SELECT id, recorded_at, devices_json FROM air_samples WHERE recorded_at >= ? AND recorded_at <= ? AND id <= ? ORDER BY recorded_at DESC, id DESC LIMIT 7 OFFSET ?`,
		startISO, endISO, snapshotID, offset)
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "查询历史记录失败。")
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0, 7)
	for rows.Next() {
		var id int64
		var at, raw string
		if rows.Scan(&id, &at, &raw) == nil {
			var devs map[string]any
			_ = json.Unmarshal([]byte(raw), &devs)
			items = append(items, map[string]any{"id": id, "recorded_at": at, "devices": devs})
		}
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"total":       total,
		"pages":       pages,
		"page":        page,
		"page_size":   7,
		"snapshot_id": snapshotID,
		"items":       items,
	})
}

func (s *AirHTTPServer) handleEvents(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, false); !ok {
		return
	}
	startISO, endISO, err := parseTimeRangeQuery(r)
	if err != nil {
		core.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	onlyUnack := r.URL.Query().Get("status") == "unacknowledged"
	page := 1
	if pRaw := r.URL.Query().Get("page"); pRaw != "" {
		if pv, pErr := strconv.Atoi(pRaw); pErr == nil && pv >= 1 {
			page = pv
		}
	}

	cond := `recorded_at >= ? AND recorded_at <= ?`
	if onlyUnack {
		cond += ` AND acknowledged_at IS NULL`
	}
	var total int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM air_alarms WHERE `+cond, startISO, endISO).Scan(&total)
	pages := (total + 6) / 7
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	offset := (page - 1) * 7

	rows, err := s.db.Query(`SELECT id, recorded_at, device, message, level, acknowledged_at, recovered_at FROM air_alarms WHERE `+cond+` ORDER BY recorded_at DESC, id DESC LIMIT 7 OFFSET ?`,
		startISO, endISO, offset)
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "查询报警记录失败。")
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0, 7)
	for rows.Next() {
		var id int64
		var recAt, dev, msg, lvl string
		var ackAt, recovAt sql.NullString
		if rows.Scan(&id, &recAt, &dev, &msg, &lvl, &ackAt, &recovAt) == nil {
			var ackVal, recovVal any
			if ackAt.Valid {
				ackVal = ackAt.String
			}
			if recovAt.Valid {
				recovVal = recovAt.String
			}
			items = append(items, map[string]any{
				"id":              id,
				"recorded_at":     recAt,
				"device":          dev,
				"message":         msg,
				"level":           lvl,
				"acknowledged_at": ackVal,
				"recovered_at":    recovVal,
			})
		}
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{
		"total":     total,
		"pages":     pages,
		"page":      page,
		"page_size": 7,
		"items":     items,
	})
}

func (s *AirHTTPServer) handleAckEvent(w http.ResponseWriter, r *http.Request, idStr string) {
	if _, ok := s.requireUnlocked(w, r, true); !ok {
		return
	}
	alarmID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		core.WriteError(w, http.StatusNotFound, "记录不存在。")
		return
	}
	var acknowledgedAt string
	err = s.db.QueryRow(`UPDATE air_alarms SET acknowledged_at = COALESCE(acknowledged_at, ?)
		WHERE id = ? RETURNING acknowledged_at`, time.Now().UTC().Format(time.RFC3339Nano), alarmID).Scan(&acknowledgedAt)
	if errors.Is(err, sql.ErrNoRows) {
		core.WriteError(w, http.StatusNotFound, "记录不存在。")
		return
	}
	if err != nil {
		core.WriteError(w, http.StatusInternalServerError, "报警确认未能保存，请稍后重试。")
		return
	}
	core.WriteJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
}

func (s *AirHTTPServer) handleMqttTargets(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, ok := s.requireUnlocked(w, r, false); !ok {
			return
		}
		items, err := s.rt.Mqtt().List()
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "查询上传目标失败。")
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

func (s *AirHTTPServer) handleMqttTargetItem(w http.ResponseWriter, r *http.Request, sub string) {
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

func (s *AirHTTPServer) handleLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, false); !ok {
		return
	}
	cat := r.URL.Query().Get("category")
	var extra []core.LogEntry
	if cat == "" || cat == "control" {
		rows, err := s.db.Query(`SELECT tank_id, role, enabled, status, message, created_at FROM air_control_commands WHERE status != 'accepted' ORDER BY created_at DESC LIMIT 100`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var tid, en int
				var role, st, msg, at string
				if rows.Scan(&tid, &role, &en, &st, &msg, &at) == nil {
					subj := fmt.Sprintf("%d号水箱补水阀", tid)
					if role == "device" {
						if tid == 1 {
							subj = "热源循环泵"
						} else if tid == 3 {
							subj = "热水循环泵"
						} else {
							subj = "净水器"
						}
					}
					act := "关闭"
					if en != 0 {
						act = "开启"
					}
					fullMsg := act + " · " + msg
					extra = append(extra, core.NewLogEntry(time.Now(), "control", subj, fullMsg, st != "feedback_confirmed" && st != "executed"))
					extra[len(extra)-1].At = at
				}
			}
		}
	}
	if cat == "" || cat == "alarm" {
		rows, err := s.db.Query(`SELECT recorded_at, device, message FROM air_alarms ORDER BY recorded_at DESC LIMIT 100`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var at, dev, msg string
				if rows.Scan(&at, &dev, &msg) == nil {
					e := core.NewLogEntry(time.Now(), "alarm", dev, msg, true)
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

func (s *AirHTTPServer) handleEnergy(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUnlocked(w, r, false); !ok {
		return
	}
	q := r.URL.Query()
	gran := strings.TrimSpace(q.Get("granularity"))
	month := strings.TrimSpace(q.Get("month"))
	year := strings.TrimSpace(q.Get("year"))
	res, status, err := QueryEnergyStats(s.db, gran, month, year, time.Now())
	if err != nil {
		core.WriteError(w, status, err.Error())
		return
	}
	core.WriteJSON(w, http.StatusOK, res)
}

func (s *AirHTTPServer) installBlockedReason() string {
	if !s.rt.Healthy() {
		return "设备服务尚未就绪。"
	}
	var inFlight int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM air_control_commands WHERE status IN ('accepted','executing','executed')`).Scan(&inFlight); err == nil && inFlight > 0 {
		return "请等待当前控制指令完成。"
	}
	readings, writableList, _, _, _ := s.rt.Snapshot()
	activeWritable := make(map[string]bool, len(writableList))
	for _, id := range writableList {
		activeWritable[id] = true
	}
	s.rt.mu.Lock()
	ports := make([]serialbus.PortConfig, len(s.rt.ports))
	copy(ports, s.rt.ports)
	devs := make([]ConfiguredDevice, len(s.rt.devices))
	copy(devs, s.rt.devices)
	devByID := make(map[string]ConfiguredDevice, len(s.rt.deviceByID))
	for k, v := range s.rt.deviceByID {
		devByID[k] = v
	}
	s.rt.mu.Unlock()

	if _, err := ValidateConfiguration(devs, ports); err != nil {
		return "无法核对设备配置，请联系维护人员。"
	}
	tanks, _ := s.rt.LoadTankSettingsFromDB()
	tankByID := make(map[int]TankSettingsRow, len(tanks))
	for _, t := range tanks {
		tankByID[t.TankID] = t
	}

	for _, tid := range []int{1, 2, 3} {
		tank := Tanks[tid]
		modeRow, hasMode := tankByID[tid]
		checks := []struct {
			role   string
			output string
			key    string
		}{
			{"valve", tank.ValveID, "enabled"},
			{"device", tank.DeviceID, "running"},
		}
		for _, c := range checks {
			cfg := devByID[c.output]
			isWritable := activeWritable[c.output]
			if !cfg.Enabled && !isWritable {
				continue
			}
			if c.role == "valve" && isWritable && (!hasMode || modeRow.Mode != "manual") {
				return "请先将已启用控制的补水阀切换为手动并关闭后再更新。"
			}
			r, okR := readings[c.output]
			bVal, okB := r.Values[c.key].(bool)
			if !okR || !r.FeedbackConfirmed || !okB || bVal {
				return "请确认已启用的泵、净水器和补水阀均已关闭，并检查停机反馈。"
			}
		}
	}
	return ""
}

func (s *AirHTTPServer) handleUpdates(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		st := s.ota.Status()
		if st.Available {
			st.InstallBlockedReason = s.installBlockedReason()
		}
		core.WriteJSON(w, http.StatusOK, st)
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
			if reason := s.installBlockedReason(); reason != "" {
				return errors.New(reason)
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

func (s *AirHTTPServer) handleWireTap(w http.ResponseWriter, r *http.Request) {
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
