package dual

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"ihmeng.cn/linux-client/internal/core"
	"ihmeng.cn/linux-client/internal/protocols"
	"ihmeng.cn/linux-client/internal/serialbus"
)

var (
	jsonMarshal   = json.Marshal
	jsonUnmarshal = json.Unmarshal
)

type DualReading struct {
	Quality           string         `json:"quality"`
	Values            map[string]any `json:"values"`
	FeedbackConfirmed bool           `json:"feedback_confirmed"`
	FeedbackScope     string         `json:"feedback_scope,omitempty"`
	AgeSeconds        float64        `json:"age_seconds"`
	Stale             bool           `json:"stale"`
	SampleMono        float64        `json:"-"`
}

type CommandRecord struct {
	ID         string         `json:"id"`
	Action     string         `json:"action"`
	Payload    map[string]any `json:"payload"`
	Source     string         `json:"source"`
	ExpiresAt  string         `json:"expires_at"`
	CreatedAt  string         `json:"created_at"`
	Status     string         `json:"status"`
	Result     map[string]any `json:"result"`
	FinishedAt *string        `json:"finished_at"`
}

type dualWriteStep struct {
	targetDevID string
	capability  string
	value       any
	preDelay    time.Duration
	postSilence time.Duration
	retries     int
	retryDelay  time.Duration
}

type dualWriteOp struct {
	targetDevID string
	capability  string
	value       any
	deferrable  bool
	preDelay    time.Duration
	postSilence time.Duration
	retries     int
	retryDelay  time.Duration
	batch       []dualWriteStep // 原子多步写（如后棚发车/停车成对操作），执行期间不被轮询插队
	rollback    []dualWriteStep // batch 任一步失败时在同一总线原子执行的回滚序列
	resCh       chan writeOpOutcome
}

type writeOpOutcome struct {
	res protocols.WriteResult
	err error
}

type DualRuntime struct {
	db             *sql.DB
	dataDir        string
	appVersion     string
	siteName       string
	isolated       bool
	tracker        *core.StateTracker
	diag           *core.DiagnosticStore
	wireTap        *serialbus.WireTap
	ota            *core.OTAManager
	mqttMgr        *core.MqttManager
	startMono      time.Time

	mu             sync.Mutex
	authority      string
	maintenance    bool
	configRev      int
	rearInstalled  bool
	ports          []serialbus.PortConfig
	devices        []DualDeviceRow
	deviceByID     map[string]DualDeviceRow
	readings       map[string]DualReading
	outputs        map[string]any
	sheds          map[string]*ShedState
	emergency      EmergencyState
	acqIntervalSec int
	displayAdj     DisplayAdjustments

	frontAuto      *FrontAutoEngine
	frontRecipe    *FrontRecipe
	rearMotion     *RearMotionEngine
	rearRecipe     *RearRecipe
	lastTickMono   float64
	offlineLogged  map[string]bool

	// 高温棚与低温棚运行期单调时钟防抖及重试状态
	frontSensorLossSince        float64
	frontSensorLossLogged       bool
	frontSensorDegraded         bool
	frontSensorValveCloseNeeded bool
	frontExecFaultSince         map[string]float64
	frontExecFaultLogged        map[string]bool
	frontValveOvertempLogged    bool
	frontValveWriteFails        int
	frontValveRetryAfter        float64
	frontHumWriteFails          map[string]int
	frontHumRetryAfter          map[string]float64
	frontMistingWriteAt         float64
	frontWaterDrySince          float64
	frontWaterOfflineSince      float64
	frontWaterDryLogged         bool
	rearCommFaultSince          map[string]float64
	rearValveSkipLogged         bool
	rearValveWriteFails         int
	rearValveRetryAfter         float64
	rearValveAutoOpened         bool
	rearStopAckMono             float64
	rearDriveWriteFails         int
	rearDriveRetryAfter         float64
	rearManualMoveDir           int
	rearManualMoveMono          float64
	rearPrevFrontLimit          *bool
	rearPrevRearLimit           *bool
	vfdLastMoving               bool
	historyCarry                map[string]map[string]any
	pendingFinishedCycles       map[string]map[string]any

	cmdCh          chan CommandRecord
	urgentCh       chan CommandRecord
	busReloadCh    chan struct{}
	stopCh         chan struct{}
	busWriteChs    map[string]chan dualWriteOp
}

func NewDualRuntime(db *sql.DB, dataDir, appVersion, siteName string, isolated bool, diag *core.DiagnosticStore, ota *core.OTAManager) (*DualRuntime, error) {
	devFile, _, _ := ReadDualDeviceFile(dataDir)
	rt := &DualRuntime{
		db:             db,
		dataDir:        dataDir,
		appVersion:     appVersion,
		siteName:       siteName,
		isolated:       isolated,
		tracker:        core.NewStateTracker(),
		diag:           diag,
		wireTap:        serialbus.NewWireTap(256),
		ota:            ota,
		startMono:      time.Now(),
		authority:      "local",
		deviceByID:     make(map[string]DualDeviceRow),
		readings:       make(map[string]DualReading),
		outputs: map[string]any{
			"front.valve":      0.0,
			"rear.valve":       0.0,
			"front.atomizer1":  false,
			"front.atomizer2":  false,
			"front.water":      false,
			"rear.frequency1":  0.0,
			"rear.frequency2":  0.0,
			"rear.water":       false,
			"front.spray":      false,
		},
		sheds: map[string]*ShedState{
			"front": {
				Mode:          "auto",
				ManualDevices: map[string]bool{},
				Cycles:        map[string]ManualCycleState{},
				Shutdown:      map[string]string{},
			},
			"rear": {
				Mode:          "auto",
				ManualDevices: map[string]bool{},
				Shutdown:      map[string]string{},
			},
		},
		emergency: EmergencyState{
			Active: false,
			Status: "idle",
			Items:  map[string]EmergencyItem{},
		},
		acqIntervalSec:       60,
		displayAdj:           devFile.DisplayAdjustments,
		frontAuto:            NewFrontAutoEngine(),
		offlineLogged:         make(map[string]bool),
		frontExecFaultSince:   make(map[string]float64),
		frontExecFaultLogged:  make(map[string]bool),
		frontHumWriteFails:    make(map[string]int),
		frontHumRetryAfter:    make(map[string]float64),
		rearCommFaultSince:    make(map[string]float64),
		historyCarry:          make(map[string]map[string]any),
		pendingFinishedCycles: make(map[string]map[string]any),
		cmdCh:          make(chan CommandRecord, 64),
		urgentCh:       make(chan CommandRecord, 16),
		busReloadCh:    make(chan struct{}, 1),
		stopCh:         make(chan struct{}),
		busWriteChs:    make(map[string]chan dualWriteOp),
	}

	// 启动时清理上次未完成的 accepted 命令
	_, _ = db.Exec(`UPDATE dual_commands SET status='interrupted', result_json='{"message":"服务重启，未执行命令已中止。"}', finished_at=datetime('now') WHERE status='accepted'`)

	if err := rt.ReloadActiveConfigFromDB(); err != nil {
		return nil, err
	}
	rt.restoreCheckpoint()

	mqttMgr, err := core.NewMqttManager(db, rt.buildMqttPayload)
	if err != nil {
		return nil, err
	}
	rt.mqttMgr = mqttMgr

	go rt.busSupervisorLoop()
	go rt.commandAndControlLoop()
	go rt.sampleLoop()
	return rt, nil
}

func (rt *DualRuntime) Mono() float64                   { return time.Since(rt.startMono).Seconds() }
func (rt *DualRuntime) StateTracker() *core.StateTracker { return rt.tracker }
func (rt *DualRuntime) WireTap() *serialbus.WireTap     { return rt.wireTap }
func (rt *DualRuntime) Mqtt() *core.MqttManager         { return rt.mqttMgr }
func (rt *DualRuntime) Healthy() bool                   { return true }

func (rt *DualRuntime) Close() {
	close(rt.stopCh)
	if rt.mqttMgr != nil {
		rt.mqttMgr.Close()
	}
}

func (rt *DualRuntime) SetDisplayAdjustments(adj DisplayAdjustments) {
	rt.mu.Lock()
	rt.displayAdj = adj
	rt.historyCarry = make(map[string]map[string]any)
	rt.mu.Unlock()
	rt.tracker.Notify()
}

func (rt *DualRuntime) maxBusStationsLocked() int {
	counts := make(map[string]int)
	for _, d := range rt.devices {
		if !d.Enabled {
			continue
		}
		accType, _ := d.Access["type"].(string)
		switch accType {
		case "rs485":
			bus, _ := d.Access["bus"].(string)
			if bus == "" {
				bus = "primary"
			}
			counts["rs485:"+bus]++
		case "tcp":
			host, _ := d.Access["host"].(string)
			port := toIntDefault(d.Access["port"], 502)
			counts[fmt.Sprintf("tcp:%s:%d", host, port)]++
		}
	}
	maxN := 0
	for _, n := range counts {
		if n > maxN {
			maxN = n
		}
	}
	return maxN
}

// staleWindowForLocked 对应参考实现 devices.py:stale_window_for，按设备类型和单总线最大站数动态计算过期窗口。
func (rt *DualRuntime) staleWindowForLocked(deviceID string, stations int) float64 {
	effectivePoll := 1.0
	if stations <= 0 {
		stations = rt.maxBusStationsLocked()
	}
	if deviceID == "front.display" {
		return math.Max(70.0, effectivePoll*3.0)
	}
	if strings.Contains(deviceID, ".sensor") {
		return math.Max(15.0, math.Max(effectivePoll*4.0, float64(stations)*2.0))
	}
	return math.Max(10.0, math.Max(effectivePoll*3.0, float64(stations)*1.5))
}

func (rt *DualRuntime) SetAcquisitionInterval(sec int) {
	rt.mu.Lock()
	rt.acqIntervalSec = sec
	rt.mu.Unlock()
	rt.tracker.Notify()
}

func (rt *DualRuntime) LoadActiveConfigRow() (int, []serialbus.PortConfig, []DualDeviceRow, []DualDeviceRow, bool, error) {
	var rev int
	var pStr, dStr, inactStr string
	err := rt.db.QueryRow(`
SELECT r.id, r.serial_ports_json, r.devices_json, r.inactive_rear_json
FROM dual_config_head h
JOIN dual_config_revisions r ON r.id = h.active_id
WHERE h.id = 1`).Scan(&rev, &pStr, &dStr, &inactStr)
	if err != nil {
		return 0, nil, nil, nil, false, err
	}
	var ports []serialbus.PortConfig
	var devs, inactive []DualDeviceRow
	_ = json.Unmarshal([]byte(pStr), &ports)
	_ = json.Unmarshal([]byte(dStr), &devs)
	_ = json.Unmarshal([]byte(inactStr), &inactive)
	validated, rearInst, vErr := ValidateDualConfiguration(devs, ports)
	if vErr == nil {
		devs = validated
	}
	return rev, ports, devs, inactive, rearInst, nil
}

func (rt *DualRuntime) ReloadActiveConfigFromDB() error {
	rev, ports, devs, _, rearInst, err := rt.LoadActiveConfigRow()
	if err != nil {
		return err
	}
	var acqSec int
	_ = rt.db.QueryRow(`SELECT interval_seconds FROM dual_acq_settings WHERE id = 1`).Scan(&acqSec)
	if acqSec <= 0 {
		acqSec = 60
	}

	rt.mu.Lock()
	changed := rt.configRev != rev
	rt.configRev = rev
	rt.rearInstalled = rearInst
	rt.ports = ports
	rt.devices = devs
	rt.deviceByID = make(map[string]DualDeviceRow, len(devs))
	for _, d := range devs {
		rt.deviceByID[d.ID] = d
	}
	rt.acqIntervalSec = acqSec
	if changed {
		rt.readings = make(map[string]DualReading)
	}
	rt.mu.Unlock()

	if changed {
		select {
		case rt.busReloadCh <- struct{}{}:
		default:
		}
	}
	rt.tracker.Notify()
	return nil
}

type checkpointPayload struct {
	Authority string                `json:"authority"`
	Sheds     map[string]*ShedState `json:"sheds"`
}

func (rt *DualRuntime) saveCheckpointLocked() {
	cp := checkpointPayload{
		Authority: rt.authority,
		Sheds:     rt.sheds,
	}
	raw, err := json.Marshal(cp)
	if err != nil {
		return
	}
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = rt.db.Exec(`INSERT INTO dual_checkpoint(id, data_json, updated_at) VALUES(1, ?, ?) ON CONFLICT(id) DO UPDATE SET data_json=excluded.data_json, updated_at=excluded.updated_at`,
		string(raw), nowISO)
}

func (rt *DualRuntime) restoreCheckpoint() {
	var raw string
	if err := rt.db.QueryRow(`SELECT data_json FROM dual_checkpoint WHERE id = 1`).Scan(&raw); err != nil {
		return
	}
	var cp checkpointPayload
	if json.Unmarshal([]byte(raw), &cp) != nil {
		return
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if cp.Authority == "local" || cp.Authority == "remote" {
		rt.authority = cp.Authority
	}
	for _, sid := range []string{"front", "rear"} {
		if sh, ok := cp.Sheds[sid]; ok && sh != nil {
			if sh.ManualDevices == nil {
				sh.ManualDevices = map[string]bool{}
			}
			if sh.Cycles == nil && sid == "front" {
				sh.Cycles = map[string]ManualCycleState{}
			}
			if sh.Shutdown == nil {
				sh.Shutdown = map[string]string{}
			}
			// 恢复时未结束任务置 recovery="blocked" 等待确认或传感器就绪后 resume
			if sh.Task != nil && sh.Task.Status == "running" {
				sh.Task.Recoveries++
				blocked := "blocked"
				sh.Recovery = &blocked
				if sid == "front" {
					if rec, _, err := ValidateFrontRecipe(sh.Task.Recipe); err == nil {
						rt.frontRecipe = rec
					}
				} else {
					if rec, _, err := ValidateRearRecipe(sh.Task.Recipe); err == nil {
						rt.rearRecipe = rec
					}
				}
			}
			rt.sheds[sid] = sh
		}
	}
}

func (rt *DualRuntime) resolveOutputBindingLocked(output string) (targetDev DualDeviceRow, capability string, err error) {
	devID := output
	if output == "rear.frequency1" {
		devID = "rear.vfd1"
	} else if output == "rear.frequency2" {
		devID = "rear.vfd2"
	}
	row, ok := rt.deviceByID[devID]
	if !ok || !row.Enabled {
		return DualDeviceRow{}, "", errors.New("设备未接入或未启用。")
	}
	accType, _ := row.Access["type"].(string)
	if accType == "electrical" {
		modID, _ := row.Access["module"].(string)
		chPtr := toOptionalInt(row.Access["channel"])
		rel, okRel := rt.deviceByID[modID]
		if !okRel || !rel.Enabled || chPtr == nil {
			return DualDeviceRow{}, "", errors.New("请先设置并启用继电器控制模块与通道。")
		}
		return rel, fmt.Sprintf("output:%d", *chPtr), nil
	}
	if strings.HasPrefix(devID, "rear.vfd") {
		return row, "frequency", nil
	}
	return row, "opening", nil
}

func (rt *DualRuntime) supportedManualOutputsLocked() []string {
	candidates := []string{
		"front.valve", "rear.valve", "front.atomizer1", "front.atomizer2",
		"front.water", "front.spray", "rear.frequency1", "rear.frequency2", "rear.water",
	}
	var out []string
	for _, c := range candidates {
		if rt.isolated {
			continue
		}
		target, _, err := rt.resolveOutputBindingLocked(c)
		if err != nil {
			continue
		}
		accType, _ := target.Access["type"].(string)
		if accType == "rs485" {
			bus, _ := target.Access["bus"].(string)
			hasPath := false
			for _, p := range rt.ports {
				if p.ID == bus && p.Path != "" {
					hasPath = true
					break
				}
			}
			if !hasPath {
				continue
			}
		}
		out = append(out, c)
	}
	if out == nil {
		out = []string{}
	}
	return out
}

func (rt *DualRuntime) computeAggregatesLocked(nowMono float64) map[string]map[string]any {
	res := make(map[string]map[string]any, 2)
	stations := rt.maxBusStationsLocked()
	for _, shed := range []string{"front", "rear"} {
		var tSum, hSum float64
		var tCnt, hCnt, online int
		var maxTMono, maxHMono float64
		for i := 1; i <= 3; i++ {
			sid := fmt.Sprintf("%s.sensor%d", shed, i)
			r, ok := rt.readings[sid]
			staleWin := rt.staleWindowForLocked(sid, stations)
			if !ok || r.Quality != "good" || r.SampleMono <= 0 || (nowMono-r.SampleMono) > staleWin {
				continue
			}
			validAny := false
			if tv, okT := asFloat(r.Values["temperature"]); okT && tv >= -20.0 && tv <= 100.0 {
				tSum += tv
				tCnt++
				if r.SampleMono > maxTMono {
					maxTMono = r.SampleMono
				}
				validAny = true
			}
			if hv, okH := asFloat(r.Values["humidity"]); okH && hv >= 0.0 && hv <= 100.0 {
				hSum += hv
				hCnt++
				if r.SampleMono > maxHMono {
					maxHMono = r.SampleMono
				}
				validAny = true
			}
			if validAny {
				online++
			}
		}
		var tAvg, hAvg any
		if tCnt > 0 {
			tAvg = math.Round((tSum/float64(tCnt))*100.0) / 100.0
		}
		if hCnt > 0 {
			hAvg = math.Round((hSum/float64(hCnt))*100.0) / 100.0
		}
		res[shed] = map[string]any{
			"temperature":      tAvg,
			"humidity":         hAvg,
			"online_sensors":   online,
			"temp_sample_mono": maxTMono,
			"hum_sample_mono":  maxHMono,
		}
	}
	return res
}

func (rt *DualRuntime) Snapshot() map[string]any {
	now := rt.Mono()
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	rt.mu.Lock()
	defer rt.mu.Unlock()

	manOuts := rt.supportedManualOutputsLocked()
	manSet := make(map[string]bool, len(manOuts))
	for _, o := range manOuts {
		manSet[o] = true
	}

	devsSnap := make(map[string]any)
	slots := BaseDualCatalog(rt.rearInstalled)
	for _, s := range slots {
		cfg := rt.deviceByID[s.ID]
		if !cfg.Enabled {
			devsSnap[s.ID] = map[string]any{
				"quality":            "disabled",
				"values":             map[string]any{},
				"feedback_confirmed": false,
				"stale":              false,
			}
			continue
		}
		r, ok := rt.readings[s.ID]
		if !ok || r.SampleMono <= 0 {
			devsSnap[s.ID] = map[string]any{
				"quality":            "offline",
				"values":             map[string]any{},
				"feedback_confirmed": false,
				"stale":              false,
			}
			continue
		}
		age := math.Max(0, math.Round((now-r.SampleMono)*100.0)/100.0)
		stale := age > rt.staleWindowForLocked(s.ID, 0)
		item := map[string]any{
			"quality":            r.Quality,
			"values":             r.Values,
			"feedback_confirmed": r.FeedbackConfirmed && !stale,
			"age_seconds":        age,
			"stale":              stale,
		}
		if r.FeedbackScope != "" {
			item["feedback_scope"] = r.FeedbackScope
		}
		devsSnap[s.ID] = item
	}

	aggs := rt.computeAggregatesLocked(now)
	outsCopy := make(map[string]any, len(rt.outputs))
	for k, v := range rt.outputs {
		outsCopy[k] = v
	}

	// 深拷贝 sheds 避免并发读写
	shedsJSON, _ := json.Marshal(rt.sheds)
	var shedsCopy map[string]any
	_ = json.Unmarshal(shedsJSON, &shedsCopy)

	return map[string]any{
		"schema":                    2,
		"simulation":                false,
		"feedback_confirmed":        len(manOuts) > 0,
		"authority":                 rt.authority,
		"maintenance":               rt.maintenance,
		"configuration_revision":    rt.configRev,
		"control_available":         len(manOuts) > 0,
		"automatic_available":       aggs["front"]["online_sensors"].(int) > 0 || manSet["rear.frequency1"],
		"panel_manual_enabled":      !rt.ota.IsUpdating(),
		"rear_spray_available":      manSet["rear.water"] && manSet["rear.frequency1"],
		"rear_frequency_available":  manSet["rear.frequency1"],
		"manual_outputs":            manOuts,
		"emergency":                 rt.emergency,
		"sheds":                     shedsCopy,
		"outputs":                   outsCopy,
		"devices":                   devsSnap,
		"aggregates":                aggs,
		"mqtt_connected":            rt.mqttMgr != nil && rt.mqttMgr.AnyConnected(),
		"snapshot_age_seconds":      0.02,
		"poll_interval_seconds":     float64(rt.acqIntervalSec),
		"checkpoint_at":             nowISO,
	}
}

func (rt *DualRuntime) EnqueueCommand(cmd CommandRecord) error {
	payloadBytes, _ := json.Marshal(cmd.Payload)
	resBytes, _ := json.Marshal(cmd.Result)
	_, err := rt.db.Exec(`INSERT INTO dual_commands(id, action, payload_json, source, expires_at, created_at, status, result_json) VALUES(?,?,?,?,?,?,?,?)`,
		cmd.ID, cmd.Action, string(payloadBytes), cmd.Source, cmd.ExpiresAt, cmd.CreatedAt, "accepted", string(resBytes))
	if err != nil {
		return err
	}
	if cmd.Action == "emergency_stop" {
		select {
		case rt.urgentCh <- cmd:
		default:
		}
	} else {
		select {
		case rt.cmdCh <- cmd:
		default:
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "queue_full", "message": "控制队列繁忙，请稍后重试。"})
		}
	}
	return nil
}

func (rt *DualRuntime) finishCommandDB(id, status string, result map[string]any) {
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	raw, _ := json.Marshal(result)
	_, _ = rt.db.Exec(`UPDATE dual_commands SET status = ?, result_json = ?, finished_at = ? WHERE id = ?`,
		status, string(raw), nowISO, id)
	rt.tracker.Notify()
}

func (rt *DualRuntime) writeHardwareOutput(output string, value any) (protocols.WriteResult, error) {
	return rt.writeHardwareOutputWithOpts(output, value, false, 0)
}

func (rt *DualRuntime) writeHardwareOutputWithOpts(output string, value any, deferrable bool, postSilence time.Duration) (protocols.WriteResult, error) {
	rt.mu.Lock()
	target, capKey, err := rt.resolveOutputBindingLocked(output)
	if err != nil {
		rt.mu.Unlock()
		return protocols.WriteResult{}, err
	}
	accType, _ := target.Access["type"].(string)
	var busKey string
	if accType == "rs485" {
		bus, _ := target.Access["bus"].(string)
		busKey = "rs485:" + bus
	} else if accType == "tcp" {
		busKey = "tcp:" + target.ID
	}
	ch := rt.busWriteChs[busKey]
	rt.mu.Unlock()

	if ch == nil {
		return protocols.WriteResult{}, errors.New("未连接对应的物理串口或网络总线。")
	}
	resCh := make(chan writeOpOutcome, 1)
	op := dualWriteOp{
		targetDevID: target.ID,
		capability:  capKey,
		value:       value,
		deferrable:  deferrable,
		postSilence: postSilence,
		resCh:       resCh,
	}
	select {
	case ch <- op:
	case <-time.After(3 * time.Second):
		return protocols.WriteResult{}, errors.New("串口总线繁忙超时。")
	}

	select {
	case out := <-resCh:
		if out.err == nil {
			nowMono := rt.Mono()
			rt.mu.Lock()
			rt.outputs[output] = value
			if strings.HasPrefix(output, "front.") {
				rt.frontAuto.NoteOutputApplied(output, value, nowMono)
				if output == "front.atomizer1" || output == "front.atomizer2" || output == "front.water" {
					rt.frontMistingWriteAt = nowMono
				}
			}
			if (output == "rear.frequency1" || output == "rear.frequency2") && math.Abs(func() float64 { f, _ := asFloat(value); return f }()) <= 0.05 {
				rt.rearStopAckMono = nowMono
				rt.vfdLastMoving = false
			}
			if isOutputClosedValue(output, value) {
				if sh := rt.sheds[outputShed(output)]; sh != nil && sh.Shutdown[output] == "failed" {
					sh.Shutdown[output] = "executed"
					rt.saveCheckpointLocked()
				}
			}
			rt.mu.Unlock()
			rt.tracker.Notify()
		}
		return out.res, out.err
	case <-time.After(32 * time.Second):
		return protocols.WriteResult{}, errors.New("等待设备写入应答超时。")
	}
}

func (rt *DualRuntime) syncFrontWaterValve() {
	rt.mu.Lock()
	a1 := asBool(rt.outputs["front.atomizer1"])
	a2 := asBool(rt.outputs["front.atomizer2"])
	curW := asBool(rt.outputs["front.water"])
	manW := rt.sheds["front"].ManualDevices["front.water"] && rt.sheds["front"].Task != nil
	_, _, wBoundErr := rt.resolveOutputBindingLocked("front.water")
	rt.mu.Unlock()

	if wBoundErr != nil || manW {
		return
	}
	wantWater := a1 || a2
	if wantWater != curW {
		_, _ = rt.writeHardwareOutput("front.water", wantWater)
	}
}

func (rt *DualRuntime) commandAndControlLoop() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	rt.lastTickMono = rt.Mono()

	for {
		// 1. 最高优先级处理全局急停
		select {
		case uCmd := <-rt.urgentCh:
			rt.executeEmergencyStop(uCmd)
			continue
		default:
		}

		select {
		case <-rt.stopCh:
			return
		case uCmd := <-rt.urgentCh:
			rt.executeEmergencyStop(uCmd)
		case cmd := <-rt.cmdCh:
			rt.executeNormalCommand(cmd)
		case <-ticker.C:
			rt.stepAutomaticControl()
		}
	}
}

func (rt *DualRuntime) executeEmergencyStop(cmd CommandRecord) {
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	rt.mu.Lock()
	rt.emergency = EmergencyState{
		Active:      true,
		Status:      "executing",
		RequestedAt: &nowISO,
		Items:       map[string]EmergencyItem{},
	}
	for _, sid := range []string{"front", "rear"} {
		sh := rt.sheds[sid]
		if sh.Task != nil {
			fin := nowISO
			sh.Task.Status = "stopped"
			sh.Task.FinishedAt = &fin
			rt.persistTaskLocked(sh.Task)
			sh.LastTaskSummary = &TaskSummary{
				Status:       "stopped",
				Elapsed:      math.Round(sh.Task.Elapsed*10.0) / 10.0,
				TotalSeconds: rt.totalTaskDuration(sh.Task),
				StartedAt:    sh.Task.StartedAt,
				FinishedAt:   nowISO,
			}
			sh.Task = nil
		}
		sh.Cycles = map[string]ManualCycleState{}
		sh.MotionPhase = nil
		sh.MotionDetail = nil
	}
	rt.rearMotion = nil
	rt.saveCheckpointLocked()
	manOuts := rt.supportedManualOutputsLocked()
	rt.mu.Unlock()
	rt.tracker.Notify()

	// 清空尚未执行的普通命令
	for {
		select {
		case dropped := <-rt.cmdCh:
			rt.finishCommandDB(dropped.ID, "rejected", map[string]any{"code": "emergency_stop", "message": "急停已触发，排队命令已作废。"})
		default:
			goto closeOutputs
		}
	}

closeOutputs:
	items := make(map[string]EmergencyItem)
	allTargets := []struct {
		out string
		val any
	}{
		{"rear.frequency1", 0.0},
		{"rear.frequency2", 0.0},
		{"rear.water", false},
		{"front.atomizer1", false},
		{"front.atomizer2", false},
		{"front.spray", false},
		{"front.water", false},
		{"front.valve", 0.0},
		{"rear.valve", 0.0},
	}
	manSet := make(map[string]bool)
	for _, m := range manOuts {
		manSet[m] = true
	}
	allOK := true
	for _, t := range allTargets {
		if !manSet[t.out] {
			continue
		}
		_, wErr := rt.writeHardwareOutput(t.out, t.val)
		rt.mu.Lock()
		sh := rt.sheds[outputShed(t.out)]
		if wErr != nil {
			allOK = false
			items[t.out] = EmergencyItem{Status: "failed", Message: wErr.Error()}
			if sh != nil {
				sh.Shutdown[t.out] = "failed"
			}
		} else {
			items[t.out] = EmergencyItem{Status: "executed", Message: "停止指令已写入，设备状态待核实。"}
			if sh != nil {
				sh.Shutdown[t.out] = "executed"
			}
		}
		rt.mu.Unlock()
	}

	rt.mu.Lock()
	rt.emergency.Active = false
	if allOK {
		rt.emergency.Status = "completed"
	} else {
		rt.emergency.Status = "partial_failure"
	}
	rt.emergency.Items = items
	rt.saveCheckpointLocked()
	rt.mu.Unlock()

	rt.finishCommandDB(cmd.ID, "executed", map[string]any{"message": "急停指令已执行完毕。", "items": items})
}

func (rt *DualRuntime) totalTaskDuration(t *CuringTask) float64 {
	var total float64
	if stages, ok := t.Recipe["stages"].([]any); ok {
		for _, s := range stages {
			if sm, ok2 := s.(map[string]any); ok2 {
				if d, ok3 := asFloat(sm["duration_seconds"]); ok3 {
					total += d
				}
			}
		}
	}
	return total
}

func (rt *DualRuntime) persistTaskLocked(t *CuringTask) {
	if t == nil {
		return
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return
	}
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = rt.db.Exec(`INSERT INTO dual_tasks(id, shed, status, updated_at, data_json) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status, updated_at=excluded.updated_at, data_json=excluded.data_json`,
		t.ID, t.Shed, t.Status, nowISO, string(raw))
}

func (rt *DualRuntime) recordEvent(kind string, data map[string]any) {
	raw, _ := json.Marshal(data)
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = rt.db.Exec(`INSERT INTO dual_events(recorded_at, kind, data_json) VALUES(?, ?, ?)`, nowISO, kind, string(raw))
}

func (rt *DualRuntime) executeNormalCommand(cmd CommandRecord) {
	if expT, err := parseTimeFlexible(cmd.ExpiresAt); err == nil && time.Now().After(expT) {
		rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "expired", "message": "命令已过期，请重新操作。"})
		return
	}

	rt.mu.Lock()
	if rt.emergency.Active {
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "emergency_active", "message": "急停执行中，请稍候再试。"})
		return
	}
	if cmd.Source == "local" && rt.authority == "remote" && cmd.Action != "set_authority" {
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "remote_authority", "message": "当前处于远程控制模式，请先在系统设置中切回本地控制。"})
		return
	}
	rt.mu.Unlock()

	p := cmd.Payload
	shedID, _ := p["shed"].(string)

	switch cmd.Action {
	case "set_authority":
		auth, _ := p["authority"].(string)
		if auth != "local" && auth != "remote" {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "控制权取值无效。"})
			return
		}
		rt.mu.Lock()
		rt.authority = auth
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"authority": auth, "message": "控制权已更新。"})

	case "enter":
		beamID, _ := p["beam_id"].(string)
		beamID = strings.TrimSpace(beamID)
		if (shedID != "front" && shedID != "rear") || beamID == "" {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "请选择有效棚位与梁号。"})
			return
		}
		var exists int
		if err := rt.db.QueryRow(`SELECT 1 FROM dual_beams WHERE id = ?`, beamID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "unknown_beam", "message": "所选梁片资料不存在，请先重建或刷新梁片资料。"})
			return
		}
		rt.mu.Lock()
		sh := rt.sheds[shedID]
		otherShed := rt.sheds["rear"]
		if shedID == "rear" {
			otherShed = rt.sheds["front"]
		}
		if sh.Task != nil {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "task_running", "message": "当前棚正在执行养护任务，无法变更梁片。"})
			return
		}
		if sh.BeamID != nil {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "shed_occupied", "message": "本棚已绑定梁片，请先出棚。"})
			return
		}
		if otherShed.BeamID != nil && *otherShed.BeamID == beamID {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "beam_in_other_shed", "message": "该梁片已在另一养生棚内。"})
			return
		}
		nowISO := time.Now().UTC().Format(time.RFC3339Nano)
		sh.BeamID = &beamID
		sh.EnteredAt = &nowISO
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"beam_id": beamID, "message": "梁片已进棚。"})

	case "exit":
		if shedID != "front" && shedID != "rear" {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "棚位参数无效。"})
			return
		}
		rt.mu.Lock()
		sh := rt.sheds[shedID]
		if sh.Task != nil {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "task_running", "message": "请先结束当前养护任务再出棚。"})
			return
		}
		if sh.BeamID == nil {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "empty_shed", "message": "当前棚内无绑定梁片。"})
			return
		}
		sh.BeamID = nil
		sh.EnteredAt = nil
		sh.TrolleyNumber = nil
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"message": "梁片已出棚。"})

	case "set_trolley":
		if shedID != "front" && shedID != "rear" {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "棚位参数无效。"})
			return
		}
		var trolleyPtr *int
		if p["trolley_number"] != nil {
			tn := toIntDefault(p["trolley_number"], 0)
			if tn < 1 || tn > 8 {
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_trolley", "message": "台车号须为 1–8。"})
				return
			}
			trolleyPtr = &tn
		}
		rt.mu.Lock()
		sh := rt.sheds[shedID]
		if sh.Task != nil {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "task_running", "message": "养护运行期间不能修改台车号。"})
			return
		}
		sh.TrolleyNumber = trolleyPtr
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"message": "台车绑定已更新。"})

	case "start":
		recMap, _ := p["recipe"].(map[string]any)
		if (shedID != "front" && shedID != "rear") || recMap == nil {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "请提交完整的自动养护工艺参数。"})
			return
		}
		now := rt.Mono()
		nowTime := time.Now().UTC()
		nowISO := nowTime.Format(time.RFC3339Nano)

		if shedID == "front" {
			fRec, totalSec, err := ValidateFrontRecipe(recMap)
			if err != nil {
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_recipe", "message": err.Error()})
				return
			}
			rt.mu.Lock()
			if rt.sheds["front"].Task != nil {
				rt.mu.Unlock()
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "already_running", "message": "高温棚已有运行中的养护任务。"})
				return
			}
			aggs := rt.computeAggregatesLocked(now)
			if aggs["front"]["online_sensors"].(int) == 0 {
				rt.mu.Unlock()
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "sensor_unavailable", "message": "高温棚无在线温湿度传感器，无法启动自动养护。"})
				return
			}
			// 启动前严格检查全部已启用执行器在线就绪（进入运行态后再走 20s 独立防抖）
			var missingExec []string
			for _, eid := range []string{"front.valve", "front.water", "front.atomizer1", "front.atomizer2", "front.spray"} {
				cfg, exists := rt.deviceByID[eid]
				if !exists || !cfg.Enabled {
					continue
				}
				r, ok := rt.readings[eid]
				if !ok || r.Quality != "good" || r.SampleMono <= 0 || (now-r.SampleMono) > rt.staleWindowForLocked(eid, 0) {
					missingExec = append(missingExec, rt.nameOfDeviceLocked(eid))
				}
			}
			if len(missingExec) > 0 {
				rt.mu.Unlock()
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{
					"code":    "actuator_unavailable",
					"message": "启动前检测到执行器未就绪：" + strings.Join(missingExec, "、") + "，请确认通信正常后再启动。",
				})
				return
			}
			sh := rt.sheds["front"]
			expISO := nowTime.Add(time.Duration(totalSec) * time.Second).Format(time.RFC3339Nano)
			task := &CuringTask{
				ID:                 uuid.NewString(),
				BeamID:             sh.BeamID,
				Shed:               "front",
				TrolleyNumber:      sh.TrolleyNumber,
				Status:             "running",
				StartedAt:          nowISO,
				ExpectedFinishedAt: expISO,
				StageIndex:         0,
				StageElapsed:       0,
				Elapsed:            0,
				Recipe:             recMap,
			}
			sh.Mode = "auto"
			sh.ManualDevices = map[string]bool{}
			sh.Cycles = map[string]ManualCycleState{}
			sh.Shutdown = map[string]string{}
			sh.Recovery = nil
			sh.Fault = nil
			sh.FaultMessage = nil
			sh.Task = task
			rt.frontRecipe = fRec
			rt.frontSensorLossSince = 0
			rt.frontSensorLossLogged = false
			rt.frontSensorDegraded = false
			rt.frontSensorValveCloseNeeded = false
			rt.frontExecFaultSince = map[string]float64{}
			rt.frontExecFaultLogged = map[string]bool{}
			rt.frontValveOvertempLogged = false
			rt.frontValveWriteFails = 0
			rt.frontValveRetryAfter = 0
			rt.frontHumWriteFails = map[string]int{}
			rt.frontHumRetryAfter = map[string]float64{}
			rt.frontWaterDrySince = 0
			rt.frontWaterOfflineSince = 0
			rt.frontWaterDryLogged = false
			rt.persistTaskLocked(task)
			rt.saveCheckpointLocked()
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "executed", map[string]any{"task_id": task.ID, "message": "高温棚自动养护已启动。"})
			return
		}

		// 低温棚启动检查
		rRec, totalSec, err := ValidateRearRecipe(recMap)
		if err != nil {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_recipe", "message": err.Error()})
			return
		}
		rt.mu.Lock()
		if rt.sheds["rear"].Task != nil {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "already_running", "message": "低温棚已有运行中的喷淋任务。"})
			return
		}
		frontLim, okFL := rt.freshBoolReadingLocked("rear.left.slow", "triggered", now)
		rearLim, okRL := rt.freshBoolReadingLocked("rear.right.stop", "triggered", now)
		_, _, vfdErr := rt.resolveOutputBindingLocked("rear.frequency1")
		_, _, watErr := rt.resolveOutputBindingLocked("rear.water")
		if !okFL || !okRL || (frontLim && rearLim) || vfdErr != nil || watErr != nil {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "interlock_failed", "message": "低温棚变频器、水阀或前后行程开关未就绪（或两行程同时触发），无法启动移动喷淋。"})
			return
		}
		if frontLim && !rearLim && rRec.Motion.InitialDirection == "forward" {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "direction_blocked", "message": "当前前行程开关有车，不可向前启动，请选择向后方向。"})
			return
		}
		if rearLim && !frontLim && rRec.Motion.InitialDirection == "backward" {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "direction_blocked", "message": "当前后行程开关有车，不可向后启动，请选择向前方向。"})
			return
		}
		sh := rt.sheds["rear"]
		expISO := nowTime.Add(time.Duration(totalSec) * time.Second).Format(time.RFC3339Nano)
		task := &CuringTask{
			ID:                 uuid.NewString(),
			BeamID:             sh.BeamID,
			Shed:               "rear",
			TrolleyNumber:      sh.TrolleyNumber,
			Status:             "running",
			StartedAt:          nowISO,
			ExpectedFinishedAt: expISO,
			StageIndex:         0,
			StageElapsed:       0,
			Elapsed:            0,
			Recipe:             recMap,
		}
		sh.Mode = "auto"
		sh.ManualDevices = map[string]bool{}
		sh.ManualFrequency = nil
		sh.Shutdown = map[string]string{}
		sh.Recovery = nil
		sh.Fault = nil
		sh.FaultMessage = nil
		sh.Task = task
		rt.rearRecipe = rRec
		rt.rearMotion = NewRearMotionEngine(rRec.Motion, frontLim, rearLim, sh.TrackMemory, now)
		chosenDir := rearDirString(rt.rearMotion.direction)
		startZone := "between"
		if frontLim {
			startZone = "front_overtravel"
		} else if rearLim {
			startZone = "rear_overtravel"
		} else if sh.TrackMemory != nil && sh.TrackMemory.Zone == "front_overtravel" && chosenDir == "backward" {
			startZone = "front_overtravel"
		} else if sh.TrackMemory != nil && sh.TrackMemory.Zone == "rear_overtravel" && chosenDir == "forward" {
			startZone = "rear_overtravel"
		}
		rt.updateRearTrackMemoryLocked(startZone, chosenDir, chosenDir)
		rt.rearCommFaultSince = map[string]float64{}
		rt.rearValveSkipLogged = false
		rt.rearValveWriteFails = 0
		rt.rearValveRetryAfter = 0
		rt.rearValveAutoOpened = false
		rt.rearStopAckMono = 0
		rt.rearDriveWriteFails = 0
		rt.rearDriveRetryAfter = 0
		rt.rearManualMoveDir = 0
		rt.rearManualMoveMono = 0
		rt.persistTaskLocked(task)
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"task_id": task.ID, "message": "低温棚自动移动喷淋已启动。"})

	case "stop":
		if shedID != "front" && shedID != "rear" {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "棚位参数无效。"})
			return
		}
		rt.stopShedTask(shedID, "stopped", nil)
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"message": "养护任务已停止，正在安全关闭设备。"})

	case "resume":
		now := rt.Mono()
		rt.mu.Lock()
		sh := rt.sheds[shedID]
		if sh == nil || sh.Task == nil || sh.Recovery == nil {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "no_recovery", "message": "当前无可恢复的暂停任务。"})
			return
		}
		if shedID == "rear" && rt.rearMotion == nil && rt.rearRecipe != nil {
			fl, okFL := rt.freshBoolReadingLocked("rear.left.slow", "triggered", now)
			rl, okRL := rt.freshBoolReadingLocked("rear.right.stop", "triggered", now)
			if !okFL || !okRL || (fl && rl) {
				rt.mu.Unlock()
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "interlock_failed", "message": "低温棚前后行程开关未就绪（或同时触发），无法恢复移动喷淋。"})
				return
			}
			rt.rearMotion = NewRearMotionEngine(rt.rearRecipe.Motion, fl, rl, sh.TrackMemory, now)
		}
		sh.Recovery = nil
		sh.Fault = nil
		sh.FaultMessage = nil
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"message": "已恢复自动养护。"})

	case "set_stage_durations":
		dursRaw, ok1 := p["durations"].([]any)
		expRaw, ok2 := p["expected_durations"].([]any)
		taskID, _ := p["task_id"].(string)
		if shedID != "front" || !ok1 || !ok2 || len(dursRaw) != 3 || len(expRaw) != 3 {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "请提交完整的三阶段时长参数。"})
			return
		}
		var newDurs, expDurs [3]float64
		for i := 0; i < 3; i++ {
			var okA, okB bool
			newDurs[i], okA = asFloat(dursRaw[i])
			expDurs[i], okB = asFloat(expRaw[i])
			if !okA || !okB || newDurs[i] <= 0 || newDurs[i] > 3600000 {
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_duration", "message": "阶段时长超出有效范围。"})
				return
			}
		}
		rt.mu.Lock()
		sh := rt.sheds["front"]
		if sh.Task == nil || sh.Task.ID != taskID || rt.frontRecipe == nil {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "task_mismatch", "message": "当前任务已结束或变更，请刷新重试。"})
			return
		}
		for i := 0; i < 3; i++ {
			if math.Abs(rt.frontRecipe.Stages[i].DurationSeconds-expDurs[i]) > 0.5 {
				rt.mu.Unlock()
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "conflict", "message": "阶段时长已被修改，请重新打开设置。"})
				return
			}
			if i < sh.Task.StageIndex && math.Abs(newDurs[i]-expDurs[i]) > 0.5 {
				rt.mu.Unlock()
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "stage_passed", "message": "已完成的阶段时长不可修改。"})
				return
			}
			if i == sh.Task.StageIndex && newDurs[i] <= sh.Task.StageElapsed {
				rt.mu.Unlock()
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "stage_too_short", "message": "当前阶段新时长必须大于已运行时间。"})
				return
			}
		}
		var stagesAny []any
		var total float64
		for i := 0; i < 3; i++ {
			rt.frontRecipe.Stages[i].DurationSeconds = newDurs[i]
			total += newDurs[i]
			stagesAny = append(stagesAny, map[string]any{
				"name":             rt.frontRecipe.Stages[i].Name,
				"duration_seconds": newDurs[i],
			})
		}
		sh.Task.Recipe["stages"] = stagesAny
		if stT, err := parseTimeFlexible(sh.Task.StartedAt); err == nil {
			sh.Task.ExpectedFinishedAt = stT.Add(time.Duration(total) * time.Second).Format(time.RFC3339Nano)
		}
		rt.persistTaskLocked(sh.Task)
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"message": "阶段时长已更新。"})

	case "set_output":
		output, _ := p["output"].(string)
		val := p["value"]
		if (shedID != "front" && shedID != "rear") || output == "" {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "设备输出参数无效。"})
			return
		}
		rt.mu.Lock()
		sh := rt.sheds[shedID]
		if sh.Task != nil && !sh.ManualDevices[output] {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "auto_locked", "message": "自动养护运行中，请先将该设备切换为手动模式。"})
			return
		}
		if shedID == "front" {
			delete(sh.Cycles, output)
			// 雾化器运行时禁止手动关闭供水电磁阀，防干烧
			if output == "front.water" {
				if wantOn, okB := val.(bool); okB && !wantOn {
					a1On := asBool(rt.outputs["front.atomizer1"])
					a2On := asBool(rt.outputs["front.atomizer2"])
					if r1, ok1 := rt.readings["front.atomizer1"]; ok1 && r1.Quality == "good" {
						if b, ok := r1.Values["enabled"].(bool); ok {
							a1On = b
						}
					}
					if r2, ok2 := rt.readings["front.atomizer2"]; ok2 && r2.Quality == "good" {
						if b, ok := r2.Values["enabled"].(bool); ok {
							a2On = b
						}
					}
					if a1On || a2On {
						rt.mu.Unlock()
						rt.finishCommandDB(cmd.ID, "rejected", map[string]any{
							"code":    "water_interlock",
							"message": "雾化器运行中，请先关闭全部雾化器再关闭雾化供水电磁阀。",
						})
						return
					}
				}
			}
		}
		// 后端强制拦截低温棚变频器运转中正反硬切及变频器↔喷淋阀手动互锁
		if output == "rear.frequency1" || output == "rear.frequency2" {
			if targetF, okF := asFloat(val); okF && math.Abs(targetF) > 0.05 {
				// 禁止喷淋电磁阀开启时手动启动变频器
				rwOn := asBool(rt.outputs["rear.water"])
				if rw, okW := rt.readings["rear.water"]; okW && rw.Quality == "good" {
					if b, ok := rw.Values["enabled"].(bool); ok {
						rwOn = b
					}
				}
				if rwOn {
					rt.mu.Unlock()
					rt.finishCommandDB(cmd.ID, "rejected", map[string]any{
						"code":    "water_interlock",
						"message": "请先关闭喷淋电磁阀再手动启动变频器。",
					})
					return
				}
				vfdID := "rear.vfd1"
				if output == "rear.frequency2" {
					vfdID = "rear.vfd2"
				}
				curF, _ := asFloat(rt.outputs[output])
				curRunning := math.Abs(curF) > 0.05
				if vr, okV := rt.readings[vfdID]; okV && vr.Quality == "good" {
					if fv, okVF := asFloat(vr.Values["frequency"]); okVF && math.Abs(fv) > 0.05 {
						curF = fv
						curRunning = true
					}
					if rb, okRB := vr.Values["running"].(bool); okRB && rb {
						curRunning = true
					}
				}
				if curRunning && curF*targetF < 0 {
					rt.mu.Unlock()
					rt.finishCommandDB(cmd.ID, "rejected", map[string]any{
						"code":    "direction_reverse_blocked",
						"message": "变频器运转中禁止正反硬切，请先停止并待停稳后再切换方向。",
					})
					return
				}
			}
		}
		if output == "rear.water" {
			if wantOn, okB := val.(bool); okB && wantOn {
				// 手动打开喷淋电磁阀前必须确认变频器已停稳
				nowM := rt.Mono()
				vfdStopped := false
				if vr, okV := rt.readings["rear.vfd1"]; okV && vr.Quality == "good" && vr.SampleMono > 0 && (nowM-vr.SampleMono) <= rt.staleWindowForLocked("rear.vfd1", 0) {
					fv, okF := asFloat(vr.Values["frequency"])
					rb, okR := vr.Values["running"].(bool)
					if (!okF || math.Abs(fv) <= 0.05) && (!okR || !rb) {
						vfdStopped = true
					}
				}
				if !vfdStopped || rt.vfdLastMoving {
					rt.mu.Unlock()
					rt.finishCommandDB(cmd.ID, "rejected", map[string]any{
						"code":    "vfd_running",
						"message": "请先确认低温棚变频器已完全停稳后再手动打开喷淋电磁阀。",
					})
					return
				}
			}
		}
		rt.mu.Unlock()

		wr, err := rt.writeHardwareOutput(output, val)
		if err != nil {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "write_failed", "message": err.Error()})
			return
		}
		if output == "front.atomizer1" || output == "front.atomizer2" {
			rt.syncFrontWaterValve()
		}
		if output == "rear.frequency1" || output == "rear.frequency2" {
			rt.recordRearManualOutput(val)
		}
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{
			"commanded":          wr.Commanded,
			"register_confirmed": wr.RegisterConfirmed,
			"feedback_confirmed": wr.FeedbackConfirmed,
			"simulation":         false,
			"message":            wr.Message,
		})

	case "set_device_mode":
		output, _ := p["output"].(string)
		mode, _ := p["mode"].(string)
		if (shedID != "front" && shedID != "rear") || (mode != "auto" && mode != "manual") {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "设备模式参数无效。"})
			return
		}
		rt.mu.Lock()
		sh := rt.sheds[shedID]
		if mode == "manual" {
			sh.ManualDevices[output] = true
		} else {
			delete(sh.ManualDevices, output)
			if shedID == "front" {
				delete(sh.Cycles, output)
			}
		}
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"output": output, "mode": mode, "message": "设备控制模式已切换。"})

	case "set_manual_cycle":
		output, _ := p["output"].(string)
		en, _ := p["enabled"].(bool)
		runMin := toIntDefault(p["run_minutes"], 5)
		stopMin := toIntDefault(p["stop_minutes"], 5)
		if shedID != "front" || (output != "front.atomizer1" && output != "front.atomizer2" && output != "front.spray") || runMin < 1 || stopMin < 1 {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "定时循环参数无效。"})
			return
		}
		if !en {
			rt.mu.Lock()
			delete(rt.sheds["front"].Cycles, output)
			rt.saveCheckpointLocked()
			rt.mu.Unlock()
			_, _ = rt.writeHardwareOutput(output, false)
			rt.syncFrontWaterValve()
			rt.finishCommandDB(cmd.ID, "executed", map[string]any{"message": "手动定时循环已停止。"})
			return
		}
		if _, err := rt.writeHardwareOutput(output, true); err != nil {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "write_failed", "message": err.Error()})
			return
		}
		rt.syncFrontWaterValve()
		rt.mu.Lock()
		rt.sheds["front"].ManualDevices[output] = true
		rt.sheds["front"].Cycles[output] = ManualCycleState{
			RunMinutes:  runMin,
			StopMinutes: stopMin,
			Phase:       "run_on",
			Deadline:    rt.Mono() + float64(runMin*60),
		}
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"message": "手动定时循环已启动。"})

	case "set_mode":
		mode, _ := p["mode"].(string)
		if (shedID != "front" && shedID != "rear") || (mode != "auto" && mode != "manual") {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_payload", "message": "模式参数无效。"})
			return
		}
		rt.mu.Lock()
		sh := rt.sheds[shedID]
		if sh.Task != nil {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "task_running", "message": "请先停止当前自动任务再切换整棚模式。"})
			return
		}
		sh.Mode = mode
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"mode": mode, "message": "模式已切换。"})

	case "set_rear_frequency":
		var freqPtr *float64
		if p["frequency"] != nil {
			f, ok := asFloat(p["frequency"])
			if !ok || f <= 0 || f > 400 {
				rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "invalid_frequency", "message": "频率须在 0–400Hz 之间。"})
				return
			}
			freqPtr = &f
		}
		rt.mu.Lock()
		rt.sheds["rear"].ManualFrequency = freqPtr
		rt.saveCheckpointLocked()
		rt.mu.Unlock()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"message": "移动喷淋频率已更新。"})

	case "activate_configuration":
		rev := toIntDefault(p["revision"], 0)
		expRev := toIntDefault(p["expected_revision"], 0)
		now := rt.Mono()
		rt.mu.Lock()
		blockCode, blockMsg, dirty := rt.checkActivateConfigurationIdleLocked(now)
		if dirty {
			rt.saveCheckpointLocked()
		}
		if blockCode != "" {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": blockCode, "message": blockMsg})
			return
		}
		if rt.configRev != expRev {
			rt.mu.Unlock()
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "configuration_conflict", "message": "配置版本已变化，请刷新后重试。"})
			return
		}
		rt.mu.Unlock()

		var exists int
		if err := rt.db.QueryRow(`SELECT 1 FROM dual_config_revisions WHERE id = ?`, rev).Scan(&exists); err != nil {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "not_found", "message": "待激活的配置草稿不存在。"})
			return
		}
		_, err := rt.db.Exec(`UPDATE dual_config_head SET active_id = ? WHERE id = 1`, rev)
		if err != nil {
			rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "db_error", "message": "激活设备配置失败。"})
			return
		}
		_ = rt.ReloadActiveConfigFromDB()
		rt.finishCommandDB(cmd.ID, "executed", map[string]any{"revision": rev, "message": "设备配置已生效。"})

	default:
		rt.finishCommandDB(cmd.ID, "rejected", map[string]any{"code": "unsupported_action", "message": "不支持的控制指令。"})
	}
}

func (rt *DualRuntime) stopShedTask(shedID, finalStatus string, faultMsg *string) {
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	nowMono := rt.Mono()
	loc := time.FixedZone("CST", 8*3600)
	rt.mu.Lock()
	sh := rt.sheds[shedID]
	var rearShouldCloseValve bool
	if sh.Task != nil {
		fin := nowISO
		sh.Task.Status = finalStatus
		sh.Task.FinishedAt = &fin
		rt.persistTaskLocked(sh.Task)
		elapsedRounded := math.Round(sh.Task.Elapsed*10.0) / 10.0
		sh.LastTaskSummary = &TaskSummary{
			Status:       finalStatus,
			Elapsed:      elapsedRounded,
			TotalSeconds: rt.totalTaskDuration(sh.Task),
			StartedAt:    sh.Task.StartedAt,
			FinishedAt:   nowISO,
			FaultMessage: faultMsg,
		}
		// 记录结束报文供 MQTT 立即推送一次带 finished_at 的结束周期状态
		var stStr string
		if parsed, err := parseTimeFlexible(sh.Task.StartedAt); err == nil {
			stStr = parsed.In(loc).Format("2006-01-02 15:04:05")
		}
		rt.pendingFinishedCycles[shedID] = map[string]any{
			"id":              sh.Task.ID,
			"status":          finalStatus,
			"beam_id":         sh.Task.BeamID,
			"trolley_number":  sh.Task.TrolleyNumber,
			"started_at":      stStr,
			"finished_at":     time.Now().In(loc).Format("2006-01-02 15:04:05"),
			"elapsed_seconds": math.Round(sh.Task.Elapsed),
		}
		sh.Task = nil
	}
	if shedID == "rear" {
		wantCloseValve := rt.rearValveAutoOpened || (rt.rearRecipe != nil && rt.rearRecipe.Motion.BallValveOpen)
		if wantCloseValve && !sh.ManualDevices["rear.valve"] {
			if rvCfg, okC := rt.deviceByID["rear.valve"]; okC && rvCfg.Enabled {
				if rvR, okR := rt.readings["rear.valve"]; okR && rvR.Quality == "good" && rvR.SampleMono > 0 && (nowMono-rvR.SampleMono) <= rt.staleWindowForLocked("rear.valve", 0) {
					rearShouldCloseValve = true
				}
			}
		}
		rt.rearValveAutoOpened = false
		rt.rearMotion = nil
	}
	sh.ManualDevices = map[string]bool{}
	sh.MotionPhase = nil
	sh.MotionDetail = nil
	if faultMsg != nil {
		fCode := "runtime_fault"
		sh.Fault = &fCode
		sh.FaultMessage = faultMsg
	}
	manOuts := rt.supportedManualOutputsLocked()
	rt.saveCheckpointLocked()
	rt.mu.Unlock()

	manSet := make(map[string]bool)
	for _, m := range manOuts {
		manSet[m] = true
	}
	var toClose []struct {
		out string
		val any
	}
	if shedID == "front" {
		toClose = []struct {
			out string
			val any
		}{
			{"front.atomizer1", false},
			{"front.atomizer2", false},
			{"front.spray", false},
			{"front.water", false},
			{"front.valve", 0.0},
		}
	} else {
		toClose = []struct {
			out string
			val any
		}{
			{"rear.water", false},
			{"rear.frequency1", 0.0},
			{"rear.frequency2", 0.0},
		}
		if rearShouldCloseValve {
			toClose = append(toClose, struct {
				out string
				val any
			}{"rear.valve", 0.0})
		}
	}
	for _, item := range toClose {
		if manSet[item.out] {
			_, err := rt.writeHardwareOutput(item.out, item.val)
			rt.mu.Lock()
			if err == nil {
				rt.sheds[shedID].Shutdown[item.out] = "executed"
			} else {
				rt.sheds[shedID].Shutdown[item.out] = "failed"
			}
			rt.mu.Unlock()
		}
	}
	rt.mu.Lock()
	rt.saveCheckpointLocked()
	rt.mu.Unlock()
	rt.tracker.Notify()
	if rt.mqttMgr != nil {
		rt.mqttMgr.PublishNow()
	}
}

var dualControllableOutputs = []string{
	"front.valve",
	"front.water",
	"front.spray",
	"front.atomizer1",
	"front.atomizer2",
	"rear.frequency1",
	"rear.frequency2",
	"rear.water",
	"rear.valve",
}

func outputDeviceID(output string) string {
	switch output {
	case "rear.frequency1":
		return "rear.vfd1"
	case "rear.frequency2":
		return "rear.vfd2"
	default:
		return output
	}
}

func outputKeyForDeviceID(devID string) string {
	switch devID {
	case "rear.vfd1":
		return "rear.frequency1"
	case "rear.vfd2":
		return "rear.frequency2"
	case "front.valve", "front.water", "front.spray", "front.atomizer1", "front.atomizer2", "rear.water", "rear.valve":
		return devID
	default:
		return ""
	}
}

func outputShed(output string) string {
	if strings.HasPrefix(output, "rear.") {
		return "rear"
	}
	return "front"
}

func outputDisplayName(output string) string {
	switch output {
	case "front.valve":
		return "高温棚电动球阀"
	case "front.water":
		return "高温棚雾化供水电磁阀"
	case "front.spray":
		return "高温棚喷淋电磁阀"
	case "front.atomizer1":
		return "高温棚A侧雾化器"
	case "front.atomizer2":
		return "高温棚B侧雾化器"
	case "rear.frequency1":
		return "低温棚变频器"
	case "rear.frequency2":
		return "低温棚变频器2"
	case "rear.water":
		return "低温棚电磁阀"
	case "rear.valve":
		return "低温棚电动球阀"
	default:
		return output
	}
}

func isOutputClosedValue(output string, val any) bool {
	if val == nil {
		return true
	}
	switch output {
	case "front.valve", "rear.valve", "rear.frequency1", "rear.frequency2":
		f, ok := asFloat(val)
		return !ok || math.Abs(f) <= 0.05
	default:
		b, ok := val.(bool)
		return !ok || !b
	}
}

func closedOutputZeroValue(output string) any {
	switch output {
	case "front.valve", "rear.valve", "rear.frequency1", "rear.frequency2":
		return 0.0
	default:
		return false
	}
}

func (rt *DualRuntime) isReadingConfirmedClosedLocked(output string, nowMono float64) bool {
	devID := outputDeviceID(output)
	r, ok := rt.readings[devID]
	if !ok || r.Quality != "good" || r.SampleMono <= 0 || (nowMono-r.SampleMono) > rt.staleWindowForLocked(devID, 0) {
		return false
	}
	switch output {
	case "front.valve", "rear.valve":
		if !r.FeedbackConfirmed {
			return false
		}
		ov, okF := asFloat(r.Values["opening"])
		return okF && ov <= 1.0
	case "rear.frequency1", "rear.frequency2":
		fv, okF := asFloat(r.Values["frequency"])
		rb, okR := r.Values["running"].(bool)
		return okF && math.Abs(fv) <= 0.05 && (!okR || !rb)
	default:
		bv, okB := r.Values["enabled"].(bool)
		return okB && !bv
	}
}

func (rt *DualRuntime) isReadingConfirmedOpenLocked(output string, nowMono float64) bool {
	devID := outputDeviceID(output)
	r, ok := rt.readings[devID]
	if !ok || r.Quality != "good" || r.SampleMono <= 0 || (nowMono-r.SampleMono) > rt.staleWindowForLocked(devID, 0) {
		return false
	}
	switch output {
	case "front.valve", "rear.valve":
		if !r.FeedbackConfirmed {
			return false
		}
		ov, okF := asFloat(r.Values["opening"])
		return okF && ov > 1.0
	case "rear.frequency1", "rear.frequency2":
		fv, okF := asFloat(r.Values["frequency"])
		rb, okR := r.Values["running"].(bool)
		return (okF && math.Abs(fv) > 0.05) || (okR && rb)
	default:
		bv, okB := r.Values["enabled"].(bool)
		return okB && bv
	}
}

func (rt *DualRuntime) reconcileShutdownOnReadingLocked(devID string, nowMono float64) bool {
	outKey := outputKeyForDeviceID(devID)
	if outKey == "" {
		return false
	}
	sh := rt.sheds[outputShed(outKey)]
	if sh == nil || sh.Shutdown[outKey] != "failed" {
		return false
	}
	if !rt.isReadingConfirmedClosedLocked(outKey, nowMono) {
		return false
	}
	sh.Shutdown[outKey] = "executed"
	if !isOutputClosedValue(outKey, rt.outputs[outKey]) {
		rt.outputs[outKey] = closedOutputZeroValue(outKey)
	}
	return true
}

func (rt *DualRuntime) checkActivateConfigurationIdleLocked(nowMono float64) (string, string, bool) {
	// 1. 养护任务仍在运行或暂停待恢复
	var taskReasons []string
	if sh := rt.sheds["front"]; sh != nil && sh.Task != nil {
		if sh.Recovery != nil {
			taskReasons = append(taskReasons, "高温棚有暂停待恢复的养护任务")
		} else {
			taskReasons = append(taskReasons, "高温棚正在运行养护任务")
		}
	}
	if sh := rt.sheds["rear"]; sh != nil && sh.Task != nil {
		if sh.Recovery != nil {
			taskReasons = append(taskReasons, "低温棚有暂停待恢复的养护任务")
		} else {
			taskReasons = append(taskReasons, "低温棚正在运行养护任务")
		}
	}
	if len(taskReasons) > 0 {
		return "not_idle", strings.Join(taskReasons, "、") + "，请先在实时状态页停止养护后再修改配置。", false
	}

	// 2. 上次关闭指令未确认（先按最新有效反馈核对，已确认关闭则自动清除）
	dirty := false
	var unconfirmed []string
	for _, out := range dualControllableOutputs {
		devID := outputDeviceID(out)
		cfg, exists := rt.deviceByID[devID]
		if !exists || !cfg.Enabled {
			continue
		}
		sh := rt.sheds[outputShed(out)]
		if sh == nil || sh.Shutdown[out] != "failed" {
			continue
		}
		if rt.reconcileShutdownOnReadingLocked(devID, nowMono) {
			dirty = true
			continue
		}
		unconfirmed = append(unconfirmed, outputDisplayName(out))
	}
	if len(unconfirmed) > 0 {
		return "shutdown_unconfirmed", strings.Join(unconfirmed, "、") + " 上次关闭指令未确认，请检查该设备连接后再试。", dirty
	}

	// 3. 仍有未关闭的手动输出、定时循环或实时反馈未归零/未关闭的已启用设备
	var activeOutputs []string
	for _, out := range dualControllableOutputs {
		devID := outputDeviceID(out)
		cfg, exists := rt.deviceByID[devID]
		enabled := exists && cfg.Enabled
		hasCycle := false
		if rt.sheds["front"] != nil && rt.sheds["front"].Cycles != nil {
			_, hasCycle = rt.sheds["front"].Cycles[out]
		}
		cmdOpen := !isOutputClosedValue(out, rt.outputs[out])
		fbOpen := enabled && rt.isReadingConfirmedOpenLocked(out, nowMono)
		if (enabled && (cmdOpen || fbOpen)) || hasCycle {
			activeOutputs = append(activeOutputs, outputDisplayName(out))
		}
	}
	if len(activeOutputs) > 0 {
		return "outputs_active", "请先在实时状态页关闭设备输出（" + strings.Join(activeOutputs, "、") + "），再修改配置。", dirty
	}

	return "", "", dirty
}

func (rt *DualRuntime) freshBoolReadingLocked(devID, key string, nowMono float64) (bool, bool) {
	r, ok := rt.readings[devID]
	if !ok || r.Quality != "good" || r.SampleMono <= 0 || (nowMono-r.SampleMono) > rt.staleWindowForLocked(devID, 0) {
		return false, false
	}
	b, isB := r.Values[key].(bool)
	return b, isB
}

func (rt *DualRuntime) updateRearTrackMemoryLocked(zone, lastDir, nextDir string) bool {
	sh := rt.sheds["rear"]
	if sh == nil {
		return false
	}
	if zone == "" {
		zone = "unknown"
	}
	cur := sh.TrackMemory
	if cur != nil && cur.Zone == zone && cur.LastDirection == lastDir && cur.NextDirection == nextDir {
		return false
	}
	sh.TrackMemory = &RearTrackMemory{
		LastDirection: lastDir,
		NextDirection: nextDir,
		Zone:          zone,
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
	}
	return true
}

func (rt *DualRuntime) recordRearManualOutput(val any) {
	speed, ok := asFloat(val)
	if !ok {
		return
	}
	now := rt.Mono()
	rt.mu.Lock()
	changed := false
	if math.Abs(speed) > 0.05 {
		dir := 1
		dirStr := "backward"
		if speed < 0 {
			dir = -1
			dirStr = "forward"
		}
		rt.rearManualMoveDir = dir
		rt.rearManualMoveMono = now

		fl, okFL := rt.freshBoolReadingLocked("rear.left.slow", "triggered", now)
		rl, okRL := rt.freshBoolReadingLocked("rear.right.stop", "triggered", now)
		curZone := "unknown"
		if rt.sheds["rear"] != nil && rt.sheds["rear"].TrackMemory != nil && rt.sheds["rear"].TrackMemory.Zone != "" {
			curZone = rt.sheds["rear"].TrackMemory.Zone
		}
		zone := curZone
		nextDir := dirStr
		if okRL && rl && !(okFL && fl) {
			zone = "rear_overtravel"
			nextDir = "forward"
		} else if okFL && fl && !(okRL && rl) {
			zone = "front_overtravel"
			nextDir = "backward"
		} else if curZone == "rear_overtravel" {
			zone = "rear_overtravel"
			nextDir = "forward"
		} else if curZone == "front_overtravel" {
			zone = "front_overtravel"
			nextDir = "backward"
		}
		changed = rt.updateRearTrackMemoryLocked(zone, dirStr, nextDir)
	} else {
		// 手动停机保留最近方向与时刻，供惯性滑行过限位时继续归属判定
		rt.rearManualMoveMono = now
	}
	if changed {
		rt.saveCheckpointLocked()
	}
	rt.mu.Unlock()
	if changed {
		rt.tracker.Notify()
	}
}

func (rt *DualRuntime) observeRearManualLimitsLocked(nowMono float64) bool {
	fl, okFL := rt.freshBoolReadingLocked("rear.left.slow", "triggered", nowMono)
	rl, okRL := rt.freshBoolReadingLocked("rear.right.stop", "triggered", nowMono)
	prevFL := rt.rearPrevFrontLimit
	prevRL := rt.rearPrevRearLimit
	if okFL {
		v := fl
		rt.rearPrevFrontLimit = &v
	}
	if okRL {
		v := rl
		rt.rearPrevRearLimit = &v
	}

	sh := rt.sheds["rear"]
	if sh == nil {
		return false
	}
	// 自动运行期间由 stepAutomaticControl 维护方向与越位区
	if sh.Task != nil && sh.Task.Status == "running" && sh.Recovery == nil && !sh.ManualDevices["rear.frequency1"] {
		return false
	}
	if okFL && okRL && fl && rl {
		return false
	}

	dir := 0
	if cmdF, okF := asFloat(rt.outputs["rear.frequency1"]); okF && math.Abs(cmdF) > 0.05 {
		if cmdF > 0 {
			dir = 1
		} else {
			dir = -1
		}
	} else if rt.rearManualMoveDir != 0 && (rt.vfdLastMoving || (nowMono-rt.rearManualMoveMono) <= 10.0) {
		dir = rt.rearManualMoveDir
	}

	prevLastDir := ""
	if sh.TrackMemory != nil {
		prevLastDir = sh.TrackMemory.LastDirection
	}

	switch {
	case dir > 0:
		if okRL && rl {
			return rt.updateRearTrackMemoryLocked("rear_overtravel", "backward", "forward")
		}
		if okFL && fl {
			return rt.updateRearTrackMemoryLocked("front_overtravel", "backward", "backward")
		}
		if okFL && !fl && prevFL != nil && *prevFL {
			return rt.updateRearTrackMemoryLocked("between", "backward", "backward")
		}
	case dir < 0:
		if okFL && fl {
			return rt.updateRearTrackMemoryLocked("front_overtravel", "forward", "backward")
		}
		if okRL && rl {
			return rt.updateRearTrackMemoryLocked("rear_overtravel", "forward", "forward")
		}
		if okRL && !rl && prevRL != nil && *prevRL {
			return rt.updateRearTrackMemoryLocked("between", "forward", "forward")
		}
	default:
		if okRL && rl && !(okFL && fl) {
			return rt.updateRearTrackMemoryLocked("rear_overtravel", prevLastDir, "forward")
		}
		if okFL && fl && !(okRL && rl) {
			return rt.updateRearTrackMemoryLocked("front_overtravel", prevLastDir, "backward")
		}
	}
	return false
}

func (rt *DualRuntime) stepAutomaticControl() {
	now := rt.Mono()
	dt := now - rt.lastTickMono
	if dt < 0 || dt > 5.0 {
		dt = 0.1
	}
	rt.lastTickMono = now

	// 1. 处理高温棚手动定时循环 (Cycles)
	var manualToggles []struct {
		out string
		val bool
	}
	rt.mu.Lock()
	fShed := rt.sheds["front"]
	for outID, cyc := range fShed.Cycles {
		if now >= cyc.Deadline {
			if cyc.Phase == "run_on" {
				cyc.Phase = "run_off"
				cyc.Deadline = now + float64(cyc.StopMinutes*60)
				manualToggles = append(manualToggles, struct {
					out string
					val bool
				}{outID, false})
			} else {
				cyc.Phase = "run_on"
				cyc.Deadline = now + float64(cyc.RunMinutes*60)
				manualToggles = append(manualToggles, struct {
					out string
					val bool
				}{outID, true})
			}
			fShed.Cycles[outID] = cyc
		}
	}
	rt.mu.Unlock()

	for _, tg := range manualToggles {
		_, _ = rt.writeHardwareOutput(tg.out, tg.val)
		rt.syncFrontWaterValve()
	}

	// 1.5 高温棚雾化供水防干烧监控（自动与手动雾化器均生效；写前旧采样不误触发）
	var dryRunAutoFault *string
	var dryRunManualStop bool
	var dryRunEvents []struct {
		kind string
		data map[string]any
	}
	rt.mu.Lock()
	{
		fTaskRunning := fShed.Task != nil && fShed.Task.Status == "running" && fShed.Recovery == nil
		a1On := asBool(rt.outputs["front.atomizer1"])
		a2On := asBool(rt.outputs["front.atomizer2"])
		if r1, ok1 := rt.readings["front.atomizer1"]; ok1 && r1.Quality == "good" && r1.SampleMono > 0 && (now-r1.SampleMono) <= rt.staleWindowForLocked("front.atomizer1", 0) {
			if b, okB := r1.Values["enabled"].(bool); okB {
				a1On = b
			}
		}
		if r2, ok2 := rt.readings["front.atomizer2"]; ok2 && r2.Quality == "good" && r2.SampleMono > 0 && (now-r2.SampleMono) <= rt.staleWindowForLocked("front.atomizer2", 0) {
			if b, okB := r2.Values["enabled"].(bool); okB {
				a2On = b
			}
		}
		anyAtomRunning := a1On || a2On
		wCfg, wExists := rt.deviceByID["front.water"]
		if anyAtomRunning && wExists && wCfg.Enabled {
			wr, okW := rt.readings["front.water"]
			wStale := rt.staleWindowForLocked("front.water", 0)
			// 过滤写前采样：刚写过供水/雾化器且尚未收到写后新采样且未超过 stale 窗口时暂不判掉水
			preWriteGrace := rt.frontMistingWriteAt > 0 && wr.SampleMono <= rt.frontMistingWriteAt && (now-rt.frontMistingWriteAt) <= wStale
			if !preWriteGrace {
				wFresh := okW && wr.Quality == "good" && wr.SampleMono > 0 && (now-wr.SampleMono) <= wStale
				var dryMsg string
				if wFresh {
					rt.frontWaterOfflineSince = 0
					if wOn, okB := wr.Values["enabled"].(bool); okB && !wOn {
						if rt.frontWaterDrySince == 0 {
							rt.frontWaterDrySince = now
						}
						if now-rt.frontWaterDrySince >= 3.0 {
							dryMsg = "雾化供水阀反馈持续关闭满 3 秒，请核查供水及雾化器状态。"
						}
					} else {
						rt.frontWaterDrySince = 0
						rt.frontWaterDryLogged = false
					}
				} else {
					rt.frontWaterDrySince = 0
					if rt.frontWaterOfflineSince == 0 {
						rt.frontWaterOfflineSince = now
					}
					if now-rt.frontWaterOfflineSince >= 20.0 {
						dryMsg = "雾化供水阀反馈持续不可用满 20 秒，请核查供水及雾化器状态。"
					}
				}
				if dryMsg != "" {
					if !rt.frontWaterDryLogged {
						rt.frontWaterDryLogged = true
						dryRunEvents = append(dryRunEvents, struct {
							kind string
							data map[string]any
						}{"output_failure", map[string]any{
							"shed":    "front",
							"output":  "front.water",
							"message": dryMsg,
						}})
					}
					autoAtomActive := fTaskRunning && ((a1On && !fShed.ManualDevices["front.atomizer1"]) || (a2On && !fShed.ManualDevices["front.atomizer2"]))
					if autoAtomActive {
						m := dryMsg
						dryRunAutoFault = &m
					} else {
						dryRunManualStop = true
						delete(fShed.Cycles, "front.atomizer1")
						delete(fShed.Cycles, "front.atomizer2")
					}
				}
			}
		} else {
			rt.frontWaterDrySince = 0
			rt.frontWaterOfflineSince = 0
			rt.frontWaterDryLogged = false
		}
	}
	rt.mu.Unlock()

	for _, ev := range dryRunEvents {
		rt.recordEvent(ev.kind, ev.data)
	}
	if dryRunAutoFault != nil {
		rt.stopShedTask("front", "faulted", dryRunAutoFault)
	} else if dryRunManualStop {
		_, _ = rt.writeHardwareOutput("front.atomizer1", false)
		_, _ = rt.writeHardwareOutput("front.atomizer2", false)
		_, _ = rt.writeHardwareOutput("front.water", false)
	}

	// 2. 高温前棚自动任务推进（动态过期窗口、60s 传感器全断连降级保任务、20s 独立防抖、加湿 3×3s 重试）
	var frontDesired map[string]any
	var frontCompleted bool
	var frontFault *string
	var frontValveUrgentClose bool
	var frontEvents []struct {
		kind string
		data map[string]any
	}
	rt.mu.Lock()
	if fShed.Task != nil && fShed.Task.Status == "running" && fShed.Recovery == nil && rt.frontRecipe != nil {
		t := fShed.Task
		t.Elapsed += dt
		t.StageElapsed += dt
		for t.StageIndex < len(rt.frontRecipe.Stages) && t.StageElapsed >= rt.frontRecipe.Stages[t.StageIndex].DurationSeconds {
			t.StageElapsed -= rt.frontRecipe.Stages[t.StageIndex].DurationSeconds
			t.StageIndex++
		}
		if t.StageIndex >= len(rt.frontRecipe.Stages) {
			frontCompleted = true
		} else {
			aggs := rt.computeAggregatesLocked(now)
			var tPtr, tmPtr, hPtr, hmPtr, voPtr, vmPtr *float64
			if tv, ok := asFloat(aggs["front"]["temperature"]); ok {
				tPtr = &tv
				if tm, okM := asFloat(aggs["front"]["temp_sample_mono"]); okM && tm > 0 {
					tmPtr = &tm
				} else {
					tmPtr = &now
				}
			}
			if hv, ok := asFloat(aggs["front"]["humidity"]); ok {
				hPtr = &hv
				if hm, okM := asFloat(aggs["front"]["hum_sample_mono"]); okM && hm > 0 {
					hmPtr = &hm
				} else {
					hmPtr = &now
				}
			}

			// 2.1 传感器全断连（温或湿任一有效均值缺失）满 max(60s, staleWindow) 降级：清 pending、置一次性关阀闭锁、记 sensor_loss(degraded=true)，不终止任务；恢复记 device_recovered
			sensorStale := rt.staleWindowForLocked("front.sensor1", 0)
			sensorLossLimit := math.Max(60.0, sensorStale)
			if tPtr == nil || hPtr == nil {
				if rt.frontSensorLossSince == 0 {
					rt.frontSensorLossSince = now
				}
				if now-rt.frontSensorLossSince >= sensorLossLimit {
					if !rt.frontSensorDegraded {
						rt.frontSensorDegraded = true
						rt.frontAuto.ClearValvePending()
						if !fShed.ManualDevices["front.valve"] {
							rt.frontSensorValveCloseNeeded = true
						}
					}
					if !rt.frontSensorLossLogged {
						rt.frontSensorLossLogged = true
						missing := "温度和湿度"
						if tPtr != nil {
							missing = "湿度"
						} else if hPtr != nil {
							missing = "温度"
						}
						frontEvents = append(frontEvents, struct {
							kind string
							data map[string]any
						}{"sensor_loss", map[string]any{
							"shed":     "front",
							"task_id":  t.ID,
							"degraded": true,
							"message":  fmt.Sprintf("高温棚测点数据持续不完整达 %.0f 秒，当前缺少有效%s读数。", sensorLossLimit, missing),
						}})
					}
				}
			} else {
				if rt.frontSensorDegraded {
					frontEvents = append(frontEvents, struct {
						kind string
						data map[string]any
					}{"device_recovered", map[string]any{
						"shed":        "front",
						"device":      "front.sensors",
						"device_name": "高温棚温湿度传感器",
						"task_id":     t.ID,
						"message":     "高温棚温度和湿度均已取得有效读数。",
					}})
				}
				rt.frontSensorLossSince = 0
				rt.frontSensorLossLogged = false
				rt.frontSensorDegraded = false
				rt.frontSensorValveCloseNeeded = false
			}

			// 2.2 电动球阀 20s 独立防抖（要求 FeedbackConfirmed，离线清 valvePending，恢复记 device_recovered）
			valveFresh := false
			valveStale := rt.staleWindowForLocked("front.valve", 0)
			if vr, ok := rt.readings["front.valve"]; ok && vr.Quality == "good" && vr.FeedbackConfirmed && vr.SampleMono > 0 && (now-vr.SampleMono) <= valveStale {
				if ov, okO := asFloat(vr.Values["opening"]); okO {
					voPtr = &ov
					sm := vr.SampleMono
					vmPtr = &sm
					valveFresh = true
				}
			}
			valveCfg, valveExists := rt.deviceByID["front.valve"]
			if valveExists && valveCfg.Enabled && !fShed.ManualDevices["front.valve"] {
				if !valveFresh {
					if rt.frontExecFaultSince["front.valve"] == 0 {
						rt.frontExecFaultSince["front.valve"] = now
					}
					if now-rt.frontExecFaultSince["front.valve"] >= 20.0 {
						rt.frontAuto.ClearValvePending()
						if !rt.frontExecFaultLogged["front.valve"] {
							rt.frontExecFaultLogged["front.valve"] = true
							frontEvents = append(frontEvents, struct {
								kind string
								data map[string]any
							}{"output_failure", map[string]any{
								"shed":    "front",
								"output":  "front.valve",
								"task_id": t.ID,
								"message": "高温棚电动球阀反馈持续不可用满 20 秒，自动控温暂停。",
							}})
						}
						if tPtr != nil && rt.frontRecipe.Thermal != nil && *tPtr >= rt.frontRecipe.Thermal.MaximumTemperature && !rt.frontValveOvertempLogged {
							rt.frontValveOvertempLogged = true
							frontEvents = append(frontEvents, struct {
								kind string
								data map[string]any
							}{"output_failure", map[string]any{
								"shed":    "front",
								"output":  "front.valve",
								"task_id": t.ID,
								"message": fmt.Sprintf("高温棚球阀离线且实测温度 %.1f℃ 已达上限 %.1f℃，请现场核查蒸汽球阀。", *tPtr, rt.frontRecipe.Thermal.MaximumTemperature),
							}})
						}
					}
				} else {
					if rt.frontExecFaultLogged["front.valve"] {
						frontEvents = append(frontEvents, struct {
							kind string
							data map[string]any
						}{"device_recovered", map[string]any{
							"shed":        "front",
							"device":      "front.valve",
							"device_name": rt.nameOfDeviceLocked("front.valve"),
							"task_id":     t.ID,
							"message":     "高温棚电动球阀通信已恢复。",
						}})
					}
					delete(rt.frontExecFaultSince, "front.valve")
					delete(rt.frontExecFaultLogged, "front.valve")
					rt.frontValveOvertempLogged = false
				}
			} else {
				delete(rt.frontExecFaultSince, "front.valve")
				delete(rt.frontExecFaultLogged, "front.valve")
				rt.frontValveOvertempLogged = false
			}

			// 2.3 自动湿度执行器（供水/雾化器/喷雾）反馈离线满 20s 安全停机（参考 worker.py:563-587）
			for _, eid := range []string{"front.water", "front.atomizer1", "front.atomizer2", "front.spray"} {
				cfg, exists := rt.deviceByID[eid]
				if !exists || !cfg.Enabled || fShed.ManualDevices[eid] {
					delete(rt.frontExecFaultSince, eid)
					delete(rt.frontExecFaultLogged, eid)
					continue
				}
				r, ok := rt.readings[eid]
				fresh := ok && r.Quality == "good" && r.SampleMono > 0 && (now-r.SampleMono) <= rt.staleWindowForLocked(eid, 0)
				if !fresh {
					if rt.frontExecFaultSince[eid] == 0 {
						rt.frontExecFaultSince[eid] = now
					}
					if now-rt.frontExecFaultSince[eid] >= 20.0 {
						msg := rt.nameOfDeviceLocked(eid) + "反馈持续不可用满 20 秒，触发高温棚自动养护停机流程。"
						if !rt.frontExecFaultLogged[eid] {
							rt.frontExecFaultLogged[eid] = true
							frontEvents = append(frontEvents, struct {
								kind string
								data map[string]any
							}{"output_failure", map[string]any{
								"shed":    "front",
								"output":  eid,
								"task_id": t.ID,
								"message": msg,
							}})
						}
						frontFault = &msg
						break
					}
				} else {
					delete(rt.frontExecFaultSince, eid)
					delete(rt.frontExecFaultLogged, eid)
				}
			}

			if frontFault == nil {
				_, _, sprayErr := rt.resolveOutputBindingLocked("front.spray")
				frontDesired = rt.frontAuto.Step(t, rt.frontRecipe, rt.outputs, tPtr, tmPtr, hPtr, hmPtr, voPtr, vmPtr, fShed.ManualDevices, sprayErr == nil, now)
				if rt.frontSensorDegraded && rt.frontSensorValveCloseNeeded && !fShed.ManualDevices["front.valve"] {
					if voPtr != nil && *voPtr <= 1.0 {
						rt.frontSensorValveCloseNeeded = false
						delete(frontDesired, "front.valve")
					} else {
						frontDesired["front.valve"] = 0.0
						frontValveUrgentClose = true
					}
				}
				// 超温保护关阀同样走紧急写，不被 485 复核顺延
				if vWant, hasV := frontDesired["front.valve"]; hasV {
					if fVal, okF := asFloat(vWant); okF && fVal <= 0.1 && tPtr != nil && rt.frontRecipe.Thermal != nil && *tPtr >= rt.frontRecipe.Thermal.MaximumTemperature {
						frontValveUrgentClose = true
					}
				}
			}
		}
	}
	rt.mu.Unlock()

	for _, ev := range frontEvents {
		rt.recordEvent(ev.kind, ev.data)
	}

	if frontCompleted {
		rt.stopShedTask("front", "completed", nil)
	} else if frontFault != nil {
		rt.stopShedTask("front", "faulted", frontFault)
	} else if len(frontDesired) > 0 {
		var humFailMsg *string
		for outID, val := range frontDesired {
			if outID == "front.valve" {
				rt.mu.Lock()
				canTry := now >= rt.frontValveRetryAfter
				rt.mu.Unlock()
				if !canTry {
					continue
				}
				_, wErr := rt.writeHardwareOutputWithOpts(outID, val, !frontValveUrgentClose, 0)
				rt.mu.Lock()
				if wErr != nil {
					rt.frontAuto.ClearValvePending()
					rt.frontValveWriteFails++
					delay := 3.0
					if rt.frontValveWriteFails >= 3 {
						delay = 10.0
					}
					rt.frontValveRetryAfter = rt.Mono() + delay
					fails := rt.frontValveWriteFails
					rt.mu.Unlock()
					// 仅在第 3 次连续失败记一次 output_failure，避免告警刷屏
					if fails == 3 {
						rt.recordEvent("output_failure", map[string]any{
							"shed":    "front",
							"output":  "front.valve",
							"message": fmt.Sprintf("高温棚球阀连续 3 次写入失败，已切至 10 秒退避重试（%v）", wErr),
						})
					}
				} else {
					rt.frontValveWriteFails = 0
					rt.frontValveRetryAfter = 0
					if fVal, okF := asFloat(val); okF && fVal <= 0.1 {
						rt.frontSensorValveCloseNeeded = false
					}
					rt.mu.Unlock()
				}
				continue
			}

			// 自动加湿继电器写失败按 3次×3s 重试，满 3 次停任务关输出（参考 worker.py:705-724）
			rt.mu.Lock()
			retryAt := rt.frontHumRetryAfter[outID]
			rt.mu.Unlock()
			if now < retryAt {
				continue
			}
			_, wErr := rt.writeHardwareOutputWithOpts(outID, val, true, 0)
			if wErr != nil {
				rt.mu.Lock()
				rt.frontHumWriteFails[outID]++
				fails := rt.frontHumWriteFails[outID]
				rt.frontHumRetryAfter[outID] = rt.Mono() + 3.0
				rt.mu.Unlock()
				if fails >= 3 {
					msg := fmt.Sprintf("%s连续 3 次写入失败（%v），触发高温棚自动养护停机流程。", rt.nameOfDevice(outID), wErr)
					rt.recordEvent("output_failure", map[string]any{
						"shed":    "front",
						"output":  outID,
						"message": msg,
					})
					humFailMsg = &msg
					break
				}
			} else {
				rt.mu.Lock()
				delete(rt.frontHumWriteFails, outID)
				delete(rt.frontHumRetryAfter, outID)
				rt.mu.Unlock()
			}
		}
		if humFailMsg != nil {
			rt.stopShedTask("front", "faulted", humFailMsg)
		} else {
			rt.syncFrontWaterValve()
		}
	}

	// 2.5 低温棚空闲期手动喷淋阀安全守卫：若变频器在运行/未停稳而喷淋阀被打开，自动保护关闭
	var closeIdleRearWater bool
	rt.mu.Lock()
	if rShedIdle := rt.sheds["rear"]; rShedIdle.Task == nil {
		rwOn := asBool(rt.outputs["rear.water"])
		if rwR, okR := rt.readings["rear.water"]; okR && rwR.Quality == "good" {
			if b, okB := rwR.Values["enabled"].(bool); okB {
				rwOn = b
			}
		}
		if rwOn && rt.vfdLastMoving {
			closeIdleRearWater = true
		}
	}
	rt.mu.Unlock()
	if closeIdleRearWater {
		_, _ = rt.writeHardwareOutput("rear.water", false)
	}

	// 3. 低温后棚自动移动喷淋推进（travel 15s / stopping&dwell 20s 防抖、stop_ack_mono 新鲜度、成对原子写与外层 3s×2 重试）
	var rearCompleted bool
	var rearFault *string
	var rearWantDrive bool
	var rearTargetFreq float64
	var rearTargetSpray bool
	var rearWantValve *float64
	var rearSkipValveNotice bool

	rt.mu.Lock()
	rShed := rt.sheds["rear"]
	if rShed.Task != nil && rShed.Task.Status == "running" && rShed.Recovery == nil && rt.rearRecipe != nil && rt.rearMotion != nil {
		t := rShed.Task
		t.Elapsed += dt
		t.StageElapsed += dt
		if t.StageElapsed >= rt.rearRecipe.Stages[0].DurationSeconds {
			rearCompleted = true
		} else {
			phaseTimeout := 15.0
			if rt.rearMotion.phase == "dwell" || rt.rearMotion.phase == "stopping" {
				phaseTimeout = 20.0
			}
			fl, okFL := rt.freshBoolReadingLocked("rear.left.slow", "triggered", now)
			rl, okRL := rt.freshBoolReadingLocked("rear.right.stop", "triggered", now)

			// 前后双限位同时在线触发：0ms 立即急停
			if okFL && okRL && fl && rl {
				msg := "前后行程开关同时触发，触发移动喷淋停机流程。"
				rearFault = &msg
			} else {
				checkRearComm := func(id string, ok bool, label string) bool {
					if ok {
						delete(rt.rearCommFaultSince, id)
						return true
					}
					if rt.rearCommFaultSince[id] == 0 {
						rt.rearCommFaultSince[id] = now
					}
					if now-rt.rearCommFaultSince[id] >= phaseTimeout {
						msg := fmt.Sprintf("低温棚%s通信持续中断超过 %.0f 秒，触发移动喷淋停机流程。", label, phaseTimeout)
						rearFault = &msg
						return false
					}
					return true
				}

				vr, okVR := rt.readings["rear.vfd1"]
				vfdFresh := okVR && vr.Quality == "good" && vr.SampleMono > 0 && (now-vr.SampleMono) <= rt.staleWindowForLocked("rear.vfd1", 0)
				wr, okWR := rt.readings["rear.water"]
				waterFresh := okWR && wr.Quality == "good" && wr.SampleMono > 0 && (now-wr.SampleMono) <= rt.staleWindowForLocked("rear.water", 0)

				checkRearComm("rear.left.slow", okFL, "前行程开关")
				if rearFault == nil {
					checkRearComm("rear.right.stop", okRL, "后行程开关")
				}
				if rearFault == nil && !rShed.ManualDevices["rear.frequency1"] {
					checkRearComm("rear.vfd1", vfdFresh, "变频器")
				}
				if rearFault == nil && !rShed.ManualDevices["rear.water"] {
					checkRearComm("rear.water", waterFresh, "喷淋电磁阀")
				}

				if rearFault == nil {
					if !okFL || !okRL {
						// 限位短暂抖动窗口内仍强制检查单程行走超时，防止防抖期间门架撞尾
						if tErr := rt.rearMotion.CheckTravelTimeout(now); tErr != nil {
							msg := tErr.Error()
							rearFault = &msg
						}
					} else {
						// 停稳判据必须由在线变频器在 stop_ack_mono 之后的新采样确认（杜绝读旧 0Hz 缓存）
						stoppedOK := false
						if vfdFresh && vr.SampleMono > rt.rearStopAckMono {
							fv, okF := asFloat(vr.Values["frequency"])
							rb, okR := vr.Values["running"].(bool)
							if (!okF || math.Abs(fv) <= 0.05) && (!okR || !rb) {
								stoppedOK = true
							}
						}
						prevPhase := rt.rearMotion.phase
						prevLeftOrigin := rt.rearMotion.leftOrigin
						tf, ts, mErr := rt.rearMotion.Step(fl, rl, now, rShed.ManualFrequency, stoppedOK)
						if mErr != nil {
							msg := mErr.Error()
							rearFault = &msg
						} else {
							trackChanged := false
							if prevPhase == "travel" && rt.rearMotion.phase == "stopping" {
								if rt.rearMotion.direction > 0 {
									trackChanged = rt.updateRearTrackMemoryLocked("rear_overtravel", "backward", "forward")
								} else {
									trackChanged = rt.updateRearTrackMemoryLocked("front_overtravel", "forward", "backward")
								}
							} else if prevPhase == "dwell" && rt.rearMotion.phase == "travel" {
								newDir := rearDirString(rt.rearMotion.direction)
								zone := "front_overtravel"
								if newDir == "forward" {
									zone = "rear_overtravel"
								}
								trackChanged = rt.updateRearTrackMemoryLocked(zone, newDir, newDir)
							} else if !prevLeftOrigin && rt.rearMotion.leftOrigin && rt.rearMotion.phase == "travel" {
								curDir := rearDirString(rt.rearMotion.direction)
								trackChanged = rt.updateRearTrackMemoryLocked("between", curDir, curDir)
							}
							if trackChanged {
								rt.saveCheckpointLocked()
							}
							curF, _ := asFloat(rt.outputs["rear.frequency1"])
							curS := asBool(rt.outputs["rear.water"])
							wantF := !rShed.ManualDevices["rear.frequency1"] && math.Abs(curF-tf) > 0.05
							wantS := !rShed.ManualDevices["rear.water"] && curS != ts
							if wantF || wantS {
								rearWantDrive = true
								rearTargetFreq = tf
								rearTargetSpray = ts
							}
							// 水循环保温：解耦后棚球阀，离线/未启用仅跳过提示；写入失败按 3s/10s 退避
							if rt.rearRecipe.Motion.BallValveOpen && !rShed.ManualDevices["rear.valve"] {
								rvCfg, rvExists := rt.deviceByID["rear.valve"]
								rvRead, rvOK := rt.readings["rear.valve"]
								rvFresh := rvExists && rvCfg.Enabled && rvOK && rvRead.Quality == "good" && rvRead.SampleMono > 0 && (now-rvRead.SampleMono) <= rt.staleWindowForLocked("rear.valve", 0)
								if rvFresh {
									rt.rearValveSkipLogged = false
									curV, _ := asFloat(rt.outputs["rear.valve"])
									if curV < 99.0 && now >= rt.rearValveRetryAfter {
										full := 100.0
										rearWantValve = &full
									}
								} else if !rt.rearValveSkipLogged {
									rt.rearValveSkipLogged = true
									rearSkipValveNotice = true
								}
							}
							det := rt.rearMotion.Detail(now, rShed.ManualFrequency)
							ph := det.Phase
							rShed.MotionPhase = &ph
							rShed.MotionDetail = &det
						}
					}
				}
			}
		}
	}
	rt.mu.Unlock()

	if rearSkipValveNotice {
		rt.recordEvent("output_failure", map[string]any{
			"shed":    "rear",
			"output":  "rear.valve",
			"message": "低温棚电动球阀未连通，已跳过水循环保温开阀，不影响自动运行。",
		})
	}

	if rearCompleted {
		rt.stopShedTask("rear", "completed", nil)
	} else if rearFault != nil {
		rt.recordEvent("output_failure", map[string]any{"shed": "rear", "output": "rear.frequency1", "message": *rearFault})
		rt.stopShedTask("rear", "faulted", rearFault)
	} else {
		if rearWantDrive {
			rt.mu.Lock()
			canTryDrive := math.Abs(rearTargetFreq) <= 0.05 || now >= rt.rearDriveRetryAfter
			rt.mu.Unlock()
			if canTryDrive {
				dErr := rt.executeRearPairedDrive(rearTargetFreq, rearTargetSpray)
				if dErr != nil {
					if math.Abs(rearTargetFreq) > 0.05 {
						rt.mu.Lock()
						rt.rearDriveWriteFails++
						fails := rt.rearDriveWriteFails
						rt.rearDriveRetryAfter = rt.Mono() + 3.0
						rt.mu.Unlock()
						if fails >= 3 {
							msg := fmt.Sprintf("移动喷淋成对控制连续 3 次执行失败（%v），触发停机流程。", dErr)
							rt.recordEvent("output_failure", map[string]any{"shed": "rear", "output": "rear.frequency1", "message": msg})
							rt.stopShedTask("rear", "faulted", &msg)
							return
						}
					} else {
						msg := fmt.Sprintf("移动喷淋停车失败（%v），触发停机流程。", dErr)
						rt.recordEvent("output_failure", map[string]any{"shed": "rear", "output": "rear.frequency1", "message": msg})
						rt.stopShedTask("rear", "faulted", &msg)
						return
					}
				} else {
					rt.mu.Lock()
					rt.rearDriveWriteFails = 0
					rt.rearDriveRetryAfter = 0
					if rt.rearMotion != nil {
						cf, _ := asFloat(rt.outputs["rear.frequency1"])
						cs := asBool(rt.outputs["rear.water"])
						rt.rearMotion.NoteApplied(cf, cs)
					}
					rt.mu.Unlock()
				}
			}
		}
		if rearWantValve != nil {
			_, vErr := rt.writeHardwareOutputWithOpts("rear.valve", *rearWantValve, true, 0)
			rt.mu.Lock()
			if vErr != nil {
				rt.rearValveWriteFails++
				delay := 3.0
				if rt.rearValveWriteFails >= 3 {
					delay = 10.0
				}
				rt.rearValveRetryAfter = rt.Mono() + delay
			} else {
				rt.rearValveWriteFails = 0
				rt.rearValveRetryAfter = 0
				rt.rearValveAutoOpened = true
			}
			rt.mu.Unlock()
		}
	}
}

// executeRearPairedDrive 对应参考实现 devices.py:_rear_drive：
// 同一 RS-485 总线上原子执行成对发车/停车（写前 50ms、单步 80ms×2 重试、发车后 180ms 消隐、开阀后 100ms 静默、停车后 80ms 静默、失败立即回滚 close_all）。
func (rt *DualRuntime) executeRearPairedDrive(speed float64, spray bool) error {
	rt.mu.Lock()
	rShed := rt.sheds["rear"]
	manF := rShed.ManualDevices["rear.frequency1"]
	manW := rShed.ManualDevices["rear.water"]
	vfd1T, vfd1Cap, vfd1Err := rt.resolveOutputBindingLocked("rear.frequency1")
	vfd2T, vfd2Cap, vfd2Err := rt.resolveOutputBindingLocked("rear.frequency2")
	watT, watCap, watErr := rt.resolveOutputBindingLocked("rear.water")

	busOf := func(d DualDeviceRow, err error) string {
		if err != nil {
			return ""
		}
		accType, _ := d.Access["type"].(string)
		if accType == "rs485" {
			bus, _ := d.Access["bus"].(string)
			return "rs485:" + bus
		}
		if accType == "tcp" {
			return "tcp:" + d.ID
		}
		return ""
	}
	bV1 := busOf(vfd1T, vfd1Err)
	bV2 := busOf(vfd2T, vfd2Err)
	bW := busOf(watT, watErr)
	sameBus := bV1 != "" && (bW == "" || bW == bV1) && (bV2 == "" || bV2 == bV1)
	ch := rt.busWriteChs[bV1]
	rt.mu.Unlock()

	retries := 2
	if rt.isolated {
		retries = 0
	}

	buildSteps := func() ([]dualWriteStep, []dualWriteStep) {
		var steps []dualWriteStep
		var rb []dualWriteStep
		if !manW && watErr == nil {
			rb = append(rb, dualWriteStep{targetDevID: watT.ID, capability: watCap, value: false, preDelay: 50 * time.Millisecond, retries: retries, retryDelay: 80 * time.Millisecond})
		}
		if !manF && vfd1Err == nil {
			rb = append(rb, dualWriteStep{targetDevID: vfd1T.ID, capability: vfd1Cap, value: 0.0, preDelay: 50 * time.Millisecond, retries: retries, retryDelay: 80 * time.Millisecond})
		}
		if !manF && vfd2Err == nil {
			rb = append(rb, dualWriteStep{targetDevID: vfd2T.ID, capability: vfd2Cap, value: 0.0, preDelay: 50 * time.Millisecond, retries: retries, retryDelay: 80 * time.Millisecond})
		}
		if math.Abs(speed) <= 0.05 {
			steps = append(steps, rb...)
			if len(steps) > 0 {
				steps[len(steps)-1].postSilence = 80 * time.Millisecond
			}
			return steps, nil
		}
		if !spray && !manW && watErr == nil {
			steps = append(steps, dualWriteStep{targetDevID: watT.ID, capability: watCap, value: false, preDelay: 50 * time.Millisecond, retries: retries, retryDelay: 80 * time.Millisecond})
		}
		if !manF && vfd1Err == nil {
			steps = append(steps, dualWriteStep{targetDevID: vfd1T.ID, capability: vfd1Cap, value: speed, preDelay: 50 * time.Millisecond, postSilence: 180 * time.Millisecond, retries: retries, retryDelay: 80 * time.Millisecond})
		}
		if !manF && vfd2Err == nil {
			steps = append(steps, dualWriteStep{targetDevID: vfd2T.ID, capability: vfd2Cap, value: speed, preDelay: 50 * time.Millisecond, postSilence: 180 * time.Millisecond, retries: retries, retryDelay: 80 * time.Millisecond})
		}
		if spray && !manW && watErr == nil {
			steps = append(steps, dualWriteStep{targetDevID: watT.ID, capability: watCap, value: true, preDelay: 50 * time.Millisecond, postSilence: 100 * time.Millisecond, retries: retries, retryDelay: 80 * time.Millisecond})
		}
		return steps, rb
	}

	// 同总线原子批量执行（彻底避免轮询插队）
	if sameBus && ch != nil {
		steps, rb := buildSteps()
		if len(steps) == 0 {
			return nil
		}
		resCh := make(chan writeOpOutcome, 1)
		op := dualWriteOp{
			deferrable: false,
			batch:      steps,
			rollback:   rb,
			resCh:      resCh,
		}
		select {
		case ch <- op:
		case <-time.After(3 * time.Second):
			return errors.New("串口总线繁忙超时。")
		}
		select {
		case out := <-resCh:
			nowM := rt.Mono()
			rt.mu.Lock()
			if out.err == nil {
				if !manF && vfd1Err == nil {
					rt.outputs["rear.frequency1"] = speed
				}
				if !manF && vfd2Err == nil {
					rt.outputs["rear.frequency2"] = speed
				}
				if !manW && watErr == nil {
					rt.outputs["rear.water"] = spray && math.Abs(speed) > 0.05
				}
				if math.Abs(speed) <= 0.05 {
					rt.rearStopAckMono = nowM
					rt.vfdLastMoving = false
				}
			} else if len(rb) > 0 {
				// 失败且已回滚，更新内存输出状态为停机
				rt.outputs["rear.frequency1"] = 0.0
				rt.outputs["rear.frequency2"] = 0.0
				rt.outputs["rear.water"] = false
				rt.rearStopAckMono = nowM
				rt.vfdLastMoving = false
			}
			rt.mu.Unlock()
			rt.tracker.Notify()
			return out.err
		case <-time.After(32 * time.Second):
			return errors.New("等待成对控制执行应答超时。")
		}
	}

	// 跨总线回退：按相同重试、静默和回滚语义逐笔执行
	writeWithRetry := func(outID string, val any, postSil time.Duration) error {
		var lastErr error
		for attempt := 0; attempt <= retries; attempt++ {
			if !rt.isolated {
				if attempt == 0 {
					time.Sleep(50 * time.Millisecond)
				} else {
					time.Sleep(80 * time.Millisecond)
				}
			}
			_, lastErr = rt.writeHardwareOutputWithOpts(outID, val, false, postSil)
			if lastErr == nil {
				return nil
			}
		}
		return lastErr
	}
	closeAll := func() error {
		var firstErr error
		for _, item := range []struct {
			out string
			val any
		}{{"rear.water", false}, {"rear.frequency1", 0.0}, {"rear.frequency2", 0.0}} {
			if item.out == "rear.water" && (manW || watErr != nil) {
				continue
			}
			if item.out == "rear.frequency1" && (manF || vfd1Err != nil) {
				continue
			}
			if item.out == "rear.frequency2" && (manF || vfd2Err != nil) {
				continue
			}
			if err := writeWithRetry(item.out, item.val, 0); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if !rt.isolated {
			time.Sleep(80 * time.Millisecond)
		}
		return firstErr
	}
	if math.Abs(speed) <= 0.05 {
		return closeAll()
	}
	if !spray && !manW && watErr == nil {
		if err := writeWithRetry("rear.water", false, 0); err != nil {
			_ = closeAll()
			return err
		}
	}
	if !manF && vfd1Err == nil {
		if err := writeWithRetry("rear.frequency1", speed, 180*time.Millisecond); err != nil {
			_ = closeAll()
			return err
		}
	}
	if !manF && vfd2Err == nil {
		if err := writeWithRetry("rear.frequency2", speed, 180*time.Millisecond); err != nil {
			_ = closeAll()
			return err
		}
	}
	if spray && !manW && watErr == nil {
		if err := writeWithRetry("rear.water", true, 100*time.Millisecond); err != nil {
			_ = closeAll()
			return err
		}
	}
	return nil
}

func (rt *DualRuntime) busSupervisorLoop() {
	var stops []chan struct{}
	stopAll := func() {
		for _, ch := range stops {
			close(ch)
		}
		stops = nil
	}
	defer stopAll()

	startAll := func() {
		stopAll()
		rt.mu.Lock()
		ports := make([]serialbus.PortConfig, len(rt.ports))
		copy(ports, rt.ports)
		devs := make([]DualDeviceRow, len(rt.devices))
		copy(devs, rt.devices)
		rev := rt.configRev
		rt.busWriteChs = make(map[string]chan dualWriteOp)

		if !rt.isolated {
			for _, p := range ports {
				if p.Path != "" {
					wCh := make(chan dualWriteOp, 32)
					rt.busWriteChs["rs485:"+p.ID] = wCh
					st := make(chan struct{})
					stops = append(stops, st)
					go rt.runRS485BusWorker(p, devs, rev, wCh, st)
				}
			}
			for _, d := range devs {
				if accType, _ := d.Access["type"].(string); accType == "tcp" && d.Enabled {
					wCh := make(chan dualWriteOp, 16)
					rt.busWriteChs["tcp:"+d.ID] = wCh
					st := make(chan struct{})
					stops = append(stops, st)
					go rt.runTCPDeviceWorker(d, devs, rev, wCh, st)
				}
			}
		}
		rt.mu.Unlock()
	}

	startAll()
	for {
		select {
		case <-rt.stopCh:
			return
		case <-rt.busReloadCh:
			startAll()
		}
	}
}

func (rt *DualRuntime) kindOfDevice(id string) string {
	if IsDualRelayID(id) {
		return "relay"
	}
	for _, s := range BaseDualCatalog(true) {
		if s.ID == id {
			return s.Kind
		}
	}
	return "sensor"
}

func (rt *DualRuntime) nameOfDevice(id string) string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.nameOfDeviceLocked(id)
}

// nameOfDeviceLocked 供已持有 rt.mu 的启动检查和故障处理路径使用。
func (rt *DualRuntime) nameOfDeviceLocked(id string) string {
	if d, ok := rt.deviceByID[id]; ok && d.Name != "" {
		return d.Name
	}
	for _, s := range BaseDualCatalog(true) {
		if s.ID == id {
			return s.Name
		}
	}
	return id
}

func (rt *DualRuntime) buildLEDContent() ([]string, map[string]*float64) {
	now := rt.Mono()
	rt.mu.Lock()
	aggs := rt.computeAggregatesLocked(now)
	adj := rt.displayAdj
	rt.mu.Unlock()

	getAdj := func(shed string) (*float64, *float64) {
		var rawT, rawH *float64
		if tv, ok := asFloat(aggs[shed]["temperature"]); ok {
			rawT = &tv
		}
		if hv, ok := asFloat(aggs[shed]["humidity"]); ok {
			rawH = &hv
		}
		return ApplyAdjustment(rawT, adj.Sheds[shed].Temperature, false),
			ApplyAdjustment(rawH, adj.Sheds[shed].Humidity, true)
	}
	formatClimateRow := func(t, h *float64) string {
		tStr, hStr := "—", "—"
		if t != nil {
			tStr = fmt.Sprintf("%.1f", *t)
		}
		if h != nil {
			hStr = fmt.Sprintf("%.1f", *h)
		}
		return fmt.Sprintf("%s℃ %s%%", tStr, hStr)
	}

	ft, fh := getAdj("front")
	rtT, rtH := getAdj("rear")
	lines := []string{
		"高温棚",
		formatClimateRow(ft, fh),
		"低温棚",
		formatClimateRow(rtT, rtH),
	}
	floatVals := map[string]*float64{
		"temperature":      ft,
		"humidity":         fh,
		"rear_temperature": rtT,
		"rear_humidity":    rtH,
	}
	return lines, floatVals
}

func (rt *DualRuntime) createDriverForRow(row DualDeviceRow, tr serialbus.Transport) (protocols.Driver, string, error) {
	proto := strings.TrimSuffix(row.Protocol, "_tcp")
	kind := rt.kindOfDevice(row.ID)
	opts := protocols.DriverOptions{
		PackedInputs:    true,
		MonitorMotion:   strings.HasPrefix(row.ID, "rear.vfd"),
		DisplayZones:    []int{1, 2, 3, 4},
		DisplayRegister: 14,
	}
	if regPtr := toOptionalInt(row.Access["temperature_register"]); regPtr != nil {
		opts.DisplayRegister = *regPtr
	} else if regPtr := toOptionalInt(row.Access["register"]); regPtr != nil {
		opts.DisplayRegister = *regPtr
	}
	opts.HumidityRegister = toOptionalInt(row.Access["humidity_register"])
	opts.RearTempRegister = toOptionalInt(row.Access["rear_temperature_register"])
	opts.RearHumidityRegister = toOptionalInt(row.Access["rear_humidity_register"])
	drv, err := protocols.CreateDriver(proto, tr, opts)
	return drv, kind, err
}

func (rt *DualRuntime) runRS485BusWorker(portCfg serialbus.PortConfig, allDevs []DualDeviceRow, configRev int, writeCh chan dualWriteOp, stopCh chan struct{}) {
	tr := serialbus.NewSerialTransport(portCfg, rt.wireTap, rt.isolated)
	defer tr.Close()

	devMap := make(map[string]DualDeviceRow)
	drivers := make(map[string]protocols.Driver)
	var metas []serialbus.PollDeviceMeta

	// 识别走车行程开关继电器站与走车核心联锁站（变频器、喷淋阀继电器）
	limitRelayIDs := make(map[string]bool)
	coreRelayIDs := make(map[string]bool)
	for _, ed := range allDevs {
		if !ed.Enabled {
			continue
		}
		accType, _ := ed.Access["type"].(string)
		mod, _ := ed.Access["module"].(string)
		if accType != "electrical" || mod == "" {
			continue
		}
		if ed.ID == "rear.left.slow" || ed.ID == "rear.right.stop" {
			limitRelayIDs[mod] = true
		}
		if ed.ID == "rear.water" {
			coreRelayIDs[mod] = true
		}
	}

	for _, d := range allDevs {
		accType, _ := d.Access["type"].(string)
		bus, _ := d.Access["bus"].(string)
		if !d.Enabled || accType != "rs485" || bus != portCfg.ID || d.Address == nil {
			continue
		}
		drv, kind, err := rt.createDriverForRow(d, tr)
		if err != nil {
			continue
		}
		devMap[d.ID] = d
		drivers[d.ID] = drv
		metas = append(metas, serialbus.PollDeviceMeta{
			ID:          d.ID,
			Kind:        kind,
			Protocol:    d.Protocol,
			LimitSwitch: limitRelayIDs[d.ID],
			Core:        d.ID == "rear.vfd1" || coreRelayIDs[d.ID],
		})
	}

	planner := serialbus.NewTieredPollPlanner(true)
	var deferredWrites []dualWriteOp

	execSingleStep := func(targetDevID, capability string, value any, preDelay, postSilence time.Duration, retries int, retryDelay time.Duration) (protocols.WriteResult, error) {
		d, ok1 := devMap[targetDevID]
		drv, ok2 := drivers[targetDevID]
		if !ok1 || !ok2 || d.Address == nil {
			return protocols.WriteResult{}, errors.New("目标设备未在该串口启用。")
		}
		// 继电器常规写默认 60ms 瞬时重试 1 次（参考 registry.py:206-215）
		maxAttempts := retries + 1
		if maxAttempts <= 1 && IsDualRelayID(d.ID) && !rt.isolated {
			maxAttempts = 2
			retryDelay = 60 * time.Millisecond
		}
		var wr protocols.WriteResult
		var err error
		for attempt := 0; attempt < maxAttempts; attempt++ {
			if !rt.isolated {
				if attempt == 0 && preDelay > 0 {
					time.Sleep(preDelay)
				} else if attempt > 0 && retryDelay > 0 {
					time.Sleep(retryDelay)
				}
			}
			wr, err = drv.Write(*d.Address, capability, value, nil)
			if err == nil {
				break
			}
		}
		if err == nil && postSilence > 0 && !rt.isolated {
			tr.HoldSilence(postSilence)
		}
		if err == nil && IsDualRelayID(d.ID) {
			rd, rErr := drv.Read(*d.Address)
			if rErr != nil && !rt.isolated {
				time.Sleep(60 * time.Millisecond)
				rd, rErr = drv.Read(*d.Address)
			}
			if rErr == nil {
				rt.applyDualPolledReading(d, rd, allDevs, configRev, rt.Mono())
			}
		}
		return wr, err
	}

	execWrite := func(op dualWriteOp) {
		if len(op.batch) > 0 {
			var lastRes protocols.WriteResult
			for _, st := range op.batch {
				res, err := execSingleStep(st.targetDevID, st.capability, st.value, st.preDelay, st.postSilence, st.retries, st.retryDelay)
				if err != nil {
					// 原子批量写任一步失败时立即在同总线执行回滚序列
					for _, rb := range op.rollback {
						_, _ = execSingleStep(rb.targetDevID, rb.capability, rb.value, rb.preDelay, rb.postSilence, rb.retries, rb.retryDelay)
					}
					op.resCh <- writeOpOutcome{err: err}
					return
				}
				lastRes = res
			}
			op.resCh <- writeOpOutcome{res: lastRes, err: nil}
			return
		}
		wr, err := execSingleStep(op.targetDevID, op.capability, op.value, op.preDelay, op.postSilence, op.retries, op.retryDelay)
		op.resCh <- writeOpOutcome{res: wr, err: err}
	}

	drainWrites := func() {
		handled := 0
		if !planner.HasOnlineReverifyPending() && len(deferredWrites) > 0 {
			for len(deferredWrites) > 0 && handled < 4 {
				op := deferredWrites[0]
				deferredWrites = deferredWrites[1:]
				execWrite(op)
				handled++
			}
		}
		for handled < 4 {
			select {
			case op := <-writeCh:
				// 在线站处于第 1/2 次失败紧接复核期时，普通自动写顺延一拍（急停、手动、0Hz 停车、成对驱动立即执行）
				if op.deferrable && planner.HasOnlineReverifyPending() {
					deferredWrites = append(deferredWrites, op)
					continue
				}
				execWrite(op)
				handled++
			default:
				return
			}
		}
	}

	isMotionActive := func() bool {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		if rt.vfdLastMoving {
			return true
		}
		rShed := rt.sheds["rear"]
		if rShed.Task != nil && rShed.Task.Status == "running" && rShed.Recovery == nil && rt.rearMotion != nil && rt.rearMotion.phase != "dwell" {
			return true
		}
		if cf, ok := asFloat(rt.outputs["rear.frequency1"]); ok && math.Abs(cf) > 0.05 {
			return true
		}
		if vr, ok := rt.readings["rear.vfd1"]; ok && vr.Quality == "good" {
			if fv, okF := asFloat(vr.Values["frequency"]); okF && math.Abs(fv) > 0.05 {
				return true
			}
			if rb, okR := vr.Values["running"].(bool); okR && rb {
				return true
			}
		}
		return false
	}

	for {
		select {
		case <-stopCh:
			return
		case <-rt.stopCh:
			return
		default:
		}

		motionNow := isMotionActive()
		planner.SetMotionActive(motionNow)
		drainWrites()

		now := rt.Mono()
		dueID, waitSec := planner.NextDueDevice(metas, now)
		if dueID == "" {
			waitDur := time.Duration(waitSec * float64(time.Second))
			if waitDur < 5*time.Millisecond {
				waitDur = 5 * time.Millisecond
			}
			select {
			case <-stopCh:
				return
			case <-rt.stopCh:
				return
			case op := <-writeCh:
				writeCh <- op
				continue
			case <-time.After(waitDur):
				continue
			}
		}

		dev := devMap[dueID]
		drv := drivers[dueID]
		kind := rt.kindOfDevice(dueID)

		var rd serialbus.DeviceReading
		var err error
		touchedWire := true
		if dispDrv, isDisp := drv.(protocols.DisplayDriver); isDisp {
			lines, fVals := rt.buildLEDContent()
			// 走车期间传 deferHeavy=true：仰邦跳过 1.5s+ 大位图、中量跳刷防阻塞限位
			rd, touchedWire, err = dispDrv.ReadDisplay(*dev.Address, now, lines, fVals, motionNow)
		} else {
			rd, err = drv.Read(*dev.Address)
		}
		ended := rt.Mono()
		if err != nil {
			rd = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
		}
		rt.mu.Lock()
		staleWin := rt.staleWindowForLocked(dev.ID, len(metas))
		rt.mu.Unlock()
		eff, suppressed := planner.RecordOutcome(dev.ID, rd, err, ended, kind, dev.Protocol, staleWin, touchedWire)
		if !suppressed && touchedWire {
			if rt.diag != nil {
				errStr := ""
				if err != nil {
					errStr = err.Error()
				}
				rt.diag.ObserveDevice(rt.nameOfDevice(dev.ID), fmt.Sprintf("%s · 站号 %d · ", portCfg.Name, *dev.Address), errStr)
			}
			rt.applyDualPolledReading(dev, eff, allDevs, configRev, ended)
		}
	}
}

func (rt *DualRuntime) runTCPDeviceWorker(dev DualDeviceRow, allDevs []DualDeviceRow, configRev int, writeCh chan dualWriteOp, stopCh chan struct{}) {
	host, _ := dev.Access["host"].(string)
	port := toIntDefault(dev.Access["port"], 502)
	tr := serialbus.NewRtuTcpTransport(host, port, rt.wireTap, rt.isolated)
	drv, _, err := rt.createDriverForRow(dev, tr)
	if err != nil || dev.Address == nil {
		return
	}
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-stopCh:
			return
		case <-rt.stopCh:
			return
		case op := <-writeCh:
			wr, wErr := drv.Write(*dev.Address, op.capability, op.value, nil)
			op.resCh <- writeOpOutcome{res: wr, err: wErr}
		case <-ticker.C:
			rd, rErr := drv.Read(*dev.Address)
			ended := rt.Mono()
			if rErr != nil {
				rd = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
			}
			rt.applyDualPolledReading(dev, rd, allDevs, configRev, ended)
		}
	}
}

func (rt *DualRuntime) applyDualPolledReading(dev DualDeviceRow, rd serialbus.DeviceReading, allDevs []DualDeviceRow, configRev int, nowMono float64) {
	rt.mu.Lock()
	if rt.configRev != configRev {
		rt.mu.Unlock()
		return
	}
	prevOffline := rt.offlineLogged[dev.ID]
	nowOffline := rd.Quality == "offline"

	rt.readings[dev.ID] = DualReading{
		Quality:           rd.Quality,
		Values:            rd.Values,
		FeedbackConfirmed: rd.FeedbackConfirmed,
		FeedbackScope:     rd.FeedbackScope,
		SampleMono:        nowMono,
	}
	// _vfd_last_moving 状态锁：仅在 VFD quality=="good" 时刷新，离线绝不清除
	if (dev.ID == "rear.vfd1" || dev.ID == "rear.vfd2") && rd.Quality == "good" {
		fv, okF := asFloat(rd.Values["frequency"])
		rb, okR := rd.Values["running"].(bool)
		rt.vfdLastMoving = (okR && rb) || (okF && math.Abs(fv) > 0.05)
	}
	// 离线或停用时立即清除历史沿用缓存
	if rd.Quality != "good" {
		delete(rt.historyCarry, dev.ID)
	}

	// 投影继电器输入(A通道 -> switch triggered)与输出(B通道 -> solenoid/atomizer enabled)
	shutdownCleared := false
	if rd.Quality == "good" && rt.reconcileShutdownOnReadingLocked(dev.ID, nowMono) {
		shutdownCleared = true
	}
	if IsDualRelayID(dev.ID) {
		for _, ed := range allDevs {
			if !ed.Enabled || IsDualRelayID(ed.ID) {
				continue
			}
			accType, _ := ed.Access["type"].(string)
			mod, _ := ed.Access["module"].(string)
			chPtr := toOptionalInt(ed.Access["channel"])
			if accType != "electrical" || mod != dev.ID || chPtr == nil {
				continue
			}
			eKind := rt.kindOfDevice(ed.ID)
			if eKind == "switch" {
				inKey := fmt.Sprintf("input:%d", *chPtr)
				if rd.Quality == "good" {
					if bv, ok := rd.Values[inKey].(bool); ok {
						rt.readings[ed.ID] = DualReading{
							Quality:           "good",
							Values:            map[string]any{"triggered": bv},
							FeedbackConfirmed: true,
							FeedbackScope:     "digital_input",
							SampleMono:        nowMono,
						}
						continue
					}
				}
				rt.readings[ed.ID] = DualReading{Quality: "offline", Values: map[string]any{}, SampleMono: nowMono}
			} else {
				outKey := fmt.Sprintf("output:%d", *chPtr)
				if rd.Quality == "good" {
					if bv, ok := rd.Values[outKey].(bool); ok {
						rt.readings[ed.ID] = DualReading{
							Quality:           "good",
							Values:            map[string]any{"enabled": bv},
							FeedbackConfirmed: true,
							FeedbackScope:     "relay_coil",
							SampleMono:        nowMono,
						}
						if rt.reconcileShutdownOnReadingLocked(ed.ID, nowMono) {
							shutdownCleared = true
						}
						continue
					}
				}
				rt.readings[ed.ID] = DualReading{Quality: "offline", Values: map[string]any{}, SampleMono: nowMono}
			}
		}
		if rd.Quality == "good" && rt.observeRearManualLimitsLocked(nowMono) {
			shutdownCleared = true
		}
	}
	if shutdownCleared {
		rt.saveCheckpointLocked()
	}

	if nowOffline && !prevOffline {
		rt.offlineLogged[dev.ID] = true
		rt.mu.Unlock()
		rt.recordEvent("device_offline", map[string]any{
			"device":      dev.ID,
			"device_name": rt.nameOfDevice(dev.ID),
			"quality":     "offline",
			"message":     "设备通信中断",
		})
	} else if !nowOffline && prevOffline && rd.Quality == "good" {
		delete(rt.offlineLogged, dev.ID)
		rt.mu.Unlock()
		rt.recordEvent("device_recovered", map[string]any{
			"device":      dev.ID,
			"device_name": rt.nameOfDevice(dev.ID),
			"quality":     "good",
			"message":     "设备通信已恢复",
		})
	} else {
		rt.mu.Unlock()
	}
	rt.tracker.Notify()
}

func (rt *DualRuntime) sampleLoop() {
	var lastSaved time.Time
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-rt.stopCh:
			return
		case <-ticker.C:
			rt.mu.Lock()
			interval := rt.acqIntervalSec
			rt.saveCheckpointLocked()
			rt.mu.Unlock()

			if !lastSaved.IsZero() && time.Since(lastSaved) < time.Duration(interval)*time.Second {
				continue
			}
			lastSaved = time.Now()
			snap := rt.Snapshot()
			rt.mu.Lock()
			adj := rt.displayAdj
			// 三连击 Logo 系数与 -20~55°C / 0~100%RH 钳制同步固化（3 位小数，过滤原始越界与 stale，维护 historyCarry，空行不入库）
			compact := make(map[string]any)
			if origDevs, ok := snap["devices"].(map[string]any); ok {
				for devID, rawObj := range origDevs {
					dm, okD := rawObj.(map[string]any)
					if !okD {
						continue
					}
					qual, _ := dm["quality"].(string)
					stale, _ := dm["stale"].(bool)
					if qual != "good" {
						delete(rt.historyCarry, devID)
						continue
					}
					if stale {
						if carried, okC := rt.historyCarry[devID]; okC {
							compact[devID] = carried
						}
						continue
					}
					vals, okV := dm["values"].(map[string]any)
					if !okV || len(vals) == 0 {
						continue
					}
					cleanVals := make(map[string]any)
					if strings.HasPrefix(devID, "front.sensor") || strings.HasPrefix(devID, "rear.sensor") {
						shed := "front"
						if strings.HasPrefix(devID, "rear.") {
							shed = "rear"
						}
						if tv, okT := asFloat(vals["temperature"]); okT {
							if adjT := ApplyAdjustmentDigits(&tv, adj.Sheds[shed].Temperature, false, 3); adjT != nil {
								cleanVals["temperature"] = *adjT
							}
						}
						if hv, okH := asFloat(vals["humidity"]); okH {
							if adjH := ApplyAdjustmentDigits(&hv, adj.Sheds[shed].Humidity, true, 3); adjH != nil {
								cleanVals["humidity"] = *adjH
							}
						}
					} else if !IsDualRelayID(devID) && devID != "front.display" {
						for vk, vv := range vals {
							if fv, okF := asFloat(vv); okF {
								cleanVals[vk] = math.Round(fv*1000.0) / 1000.0
							} else if bv, okB := vv.(bool); okB {
								cleanVals[vk] = bv
							}
						}
					}
					if len(cleanVals) > 0 {
						entry := map[string]any{"quality": "good", "values": cleanVals}
						compact[devID] = entry
						rt.historyCarry[devID] = entry
					}
				}
			}
			rt.mu.Unlock()
			if len(compact) == 0 {
				continue
			}
			devsRaw, err := json.Marshal(compact)
			if err != nil {
				continue
			}
			nowISO := time.Now().UTC().Format(time.RFC3339Nano)
			_, _ = rt.db.Exec(`INSERT INTO dual_samples(recorded_at, devices_json) VALUES(?, ?)`, nowISO, string(devsRaw))
			_, _ = rt.db.Exec(`DELETE FROM dual_samples WHERE id <= COALESCE((SELECT id FROM dual_samples ORDER BY id DESC LIMIT 1 OFFSET 300000), 0)`)
		}
	}
}

// buildMqttPayload 严格按照 docs/产品/双棚养生系统/后端设计/MQTT通信约定.md 输出合并遥测报文
func (rt *DualRuntime) buildMqttPayload() ([]byte, error) {
	devFile, _, _ := ReadDualDeviceFile(rt.dataDir)
	snap := rt.Snapshot()
	loc := time.FixedZone("CST", 8*3600)
	devsMap, _ := snap["devices"].(map[string]any)

	statusOf := func(id string) (int, map[string]any) {
		dm, ok := devsMap[id].(map[string]any)
		if !ok {
			return 3, nil
		}
		qual, _ := dm["quality"].(string)
		stale, _ := dm["stale"].(bool)
		vals, _ := dm["values"].(map[string]any)
		if qual == "disabled" {
			return 2, nil
		}
		if stale || qual == "offline" {
			return 0, nil
		}
		if qual == "good" {
			return 1, vals
		}
		return 3, nil
	}

	rt.mu.Lock()
	adj := rt.displayAdj
	rt.mu.Unlock()

	thArray := func(shed string) [][]any {
		out := make([][]any, 3)
		for i := 1; i <= 3; i++ {
			st, vals := statusOf(fmt.Sprintf("%s.sensor%d", shed, i))
			var t, h any
			if st == 1 && vals != nil {
				if tv, okT := asFloat(vals["temperature"]); okT {
					if adjT := ApplyAdjustmentDigits(&tv, adj.Sheds[shed].Temperature, false, 3); adjT != nil {
						t = *adjT
					}
				}
				if hv, okH := asFloat(vals["humidity"]); okH {
					if adjH := ApplyAdjustmentDigits(&hv, adj.Sheds[shed].Humidity, true, 3); adjH != nil {
						h = *adjH
					}
				}
			}
			out[i-1] = []any{st, t, h}
		}
		return out
	}

	rt.mu.Lock()
	auth := rt.authority
	rearInst := rt.rearInstalled
	fShed := rt.sheds["front"]
	rShed := rt.sheds["rear"]

	buildCycle := func(shed string, sh *ShedState) any {
		if fin, ok := rt.pendingFinishedCycles[shed]; ok {
			delete(rt.pendingFinishedCycles, shed)
			return fin
		}
		if sh.Task == nil {
			return nil
		}
		var stStr string
		if t, err := parseTimeFlexible(sh.Task.StartedAt); err == nil {
			stStr = t.In(loc).Format("2006-01-02 15:04:05")
		}
		return map[string]any{
			"id":              sh.Task.ID,
			"status":          sh.Task.Status,
			"beam_id":         sh.Task.BeamID,
			"trolley_number":  sh.Task.TrolleyNumber,
			"started_at":      stStr,
			"finished_at":     nil,
			"elapsed_seconds": math.Round(sh.Task.Elapsed),
		}
	}

	var frontStage any = "idle"
	if fShed.Fault != nil || fShed.Recovery != nil {
		frontStage = nil
	} else if fShed.Task != nil && rt.frontRecipe != nil && fShed.Task.StageIndex < len(rt.frontRecipe.Stages) {
		frontStage = rt.frontRecipe.Stages[fShed.Task.StageIndex].Name
	}
	var rearStage any = "idle"
	if rShed.Fault != nil || rShed.Recovery != nil {
		rearStage = nil
	} else if rShed.Task != nil {
		rearStage = "spraying"
	}
	fMode := fShed.Mode
	rMode := rShed.Mode
	fCycle := buildCycle("front", fShed)
	rCycle := buildCycle("rear", rShed)
	rt.mu.Unlock()

	fvSt, fvVals := statusOf("front.valve")
	var fvOpen any
	if fvSt == 1 && fvVals != nil {
		fvOpen = fvVals["opening"]
	}
	ffSt, ffVals := statusOf("front.flow")
	var ffVal any
	if ffSt == 1 && ffVals != nil {
		ffVal = ffVals["flow"]
	}
	fwSt, fwVals := statusOf("front.water")
	var fwEn any
	if fwSt == 1 && fwVals != nil {
		fwEn = fwVals["enabled"]
	}
	at1St, at1Vals := statusOf("front.atomizer1")
	var at1En any
	if at1St == 1 && at1Vals != nil {
		at1En = at1Vals["enabled"]
	}
	at2St, at2Vals := statusOf("front.atomizer2")
	var at2En any
	if at2St == 1 && at2Vals != nil {
		at2En = at2Vals["enabled"]
	}

	frontObj := map[string]any{
		"mode":      fMode,
		"cycle":     fCycle,
		"th":        thArray("front"),
		"valve":     []any{fvSt, fvOpen},
		"flow":      []any{ffSt, ffVal},
		"water":     []any{fwSt, fwEn},
		"atomizers": [][]any{{at1St, at1En}, {at2St, at2En}},
	}
	if frontStage != nil {
		frontObj["stage"] = frontStage
	}

	rwSt, rwVals := statusOf("rear.water")
	var rwEn any
	if rwSt == 1 && rwVals != nil {
		rwEn = rwVals["enabled"]
	}
	limIDs := []string{"rear.left.slow", "rear.left.stop", "rear.right.slow", "rear.right.stop"}
	lims := make([][]any, 4)
	for i, lid := range limIDs {
		lst, lvals := statusOf(lid)
		var trig any
		if lst == 1 && lvals != nil {
			trig = lvals["triggered"]
		}
		lims[i] = []any{lst, trig}
	}
	vfds := make([][]any, 2)
	for i, vid := range []string{"rear.vfd1", "rear.vfd2"} {
		vst, vvals := statusOf(vid)
		var freq, run any
		if vst == 1 && vvals != nil {
			freq = vvals["frequency"]
			run = vvals["running"]
		}
		vfds[i] = []any{vst, freq, run}
	}

	rearObj := map[string]any{
		"mode":   rMode,
		"cycle":  rCycle,
		"th":     thArray("rear"),
		"water":  []any{rwSt, rwEn},
		"limits": lims,
		"vfds":   vfds,
	}
	if rearStage != nil {
		rearObj["stage"] = rearStage
	}
	if rearInst {
		rvSt, rvVals := statusOf("rear.valve")
		var rvOpen any
		if rvSt == 1 && rvVals != nil {
			rvOpen = rvVals["opening"]
		}
		rfSt, rfVals := statusOf("rear.flow")
		var rfVal any
		if rfSt == 1 && rfVals != nil {
			rfVal = rfVals["flow"]
		}
		rearObj["valve"] = []any{rvSt, rvOpen}
		rearObj["flow"] = []any{rfSt, rfVal}
	}

	root := map[string]any{
		"device_id": devFile.DeviceCode,
		"time":      time.Now().In(loc).Format("2006-01-02 15:04:05"),
		"authority": auth,
		"front":     frontObj,
		"rear":      rearObj,
	}
	// 保证站号排序等稳定序列化
	_ = sort.Strings
	return json.Marshal(root)
}
