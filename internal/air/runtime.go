package air

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"ihmeng.cn/linux-client/internal/core"
	"ihmeng.cn/linux-client/internal/protocols"
	"ihmeng.cn/linux-client/internal/serialbus"
)

var energyMeterKeys = []string{
	"total_energy", "active_power",
	"voltage_a", "voltage_b", "voltage_c",
	"current_a", "current_b", "current_c",
	"power_a", "power_b", "power_c",
	"power_factor", "frequency",
}

type busWriteTask struct {
	req         WriteRequest
	relayID     string
	channel     int
	configRev   int
	expiresMono float64
	done        chan error
}

type AirRuntime struct {
	db             *sql.DB
	dataDir        string
	appVersion     string
	isolated       bool
	tracker        *core.StateTracker
	diag           *core.DiagnosticStore
	wireTap        *serialbus.WireTap
	ota            *core.OTAManager
	mqttMgr        *core.MqttManager
	startMono      time.Time

	mu                    sync.Mutex
	ctrl                  *TankController
	configRev             int
	ports                 []serialbus.PortConfig
	devices               []ConfiguredDevice
	deviceByID            map[string]ConfiguredDevice
	readings              map[string]RuntimeReading
	acqIntervalSec        int
	activeAlarms          map[string]int64
	lastControlHeartbeat  float64
	lastSampleHeartbeat   float64
	lastEnergyLedgerDay   string
	lastEnergyLedgerVal   float64
	lastEnergyLedgerMono  float64
	hasEnergyLedgerSaved  bool
	historyCarry          map[string]map[string]any
	lastAlarmAt           map[string]time.Time

	busReloadCh    chan struct{}
	stopCh         chan struct{}
	writeQueues    map[string]chan busWriteTask
}

func NewAirRuntime(db *sql.DB, dataDir, appVersion, installRoot string, isolated bool, diag *core.DiagnosticStore, ota *core.OTAManager) (*AirRuntime, error) {
	// 服务启动时清理上次异常退出残留的未终结控制指令（参考 service.py:463-464）
	_, _ = db.Exec(`UPDATE air_control_commands SET status='interrupted', message='服务已重启，请重新操作。' WHERE status IN ('accepted','executing','executed')`)

	rt := &AirRuntime{
		db:             db,
		dataDir:        dataDir,
		appVersion:     appVersion,
		isolated:       isolated,
		tracker:        core.NewStateTracker(),
		diag:           diag,
		wireTap:        serialbus.NewWireTap(256),
		ota:            ota,
		startMono:      time.Now(),
		ctrl:           NewTankController(),
		deviceByID:     make(map[string]ConfiguredDevice),
		readings:       make(map[string]RuntimeReading),
		acqIntervalSec: 60,
		activeAlarms:   make(map[string]int64),
		historyCarry:   make(map[string]map[string]any),
		lastAlarmAt:    make(map[string]time.Time),
		busReloadCh:    make(chan struct{}, 1),
		stopCh:         make(chan struct{}),
		writeQueues:    make(map[string]chan busWriteTask),
	}
	if err := rt.ReloadFromDB(); err != nil {
		return nil, err
	}
	mqttMgr, err := core.NewMqttManager(db, rt.buildMqttPayload)
	if err != nil {
		return nil, err
	}
	rt.mqttMgr = mqttMgr

	nowMono := rt.Mono()
	rt.mu.Lock()
	rt.lastControlHeartbeat = nowMono
	rt.lastSampleHeartbeat = nowMono
	rt.mu.Unlock()

	go rt.busSupervisorLoop()
	go rt.controlLoop()
	go rt.sampleLoop()
	return rt, nil
}

func (rt *AirRuntime) Mono() float64 {
	return time.Since(rt.startMono).Seconds()
}

func (rt *AirRuntime) StateTracker() *core.StateTracker { return rt.tracker }
func (rt *AirRuntime) WireTap() *serialbus.WireTap      { return rt.wireTap }
func (rt *AirRuntime) Mqtt() *core.MqttManager          { return rt.mqttMgr }
func (rt *AirRuntime) Healthy() bool {
	now := rt.Mono()
	rt.mu.Lock()
	ctrlBeat := rt.lastControlHeartbeat
	sampleBeat := rt.lastSampleHeartbeat
	rt.mu.Unlock()
	if now < 5.0 {
		return true
	}
	return (now-ctrlBeat) < 3.0 && (now-sampleBeat) < 3.0
}

func (rt *AirRuntime) Close() {
	close(rt.stopCh)
	if rt.mqttMgr != nil {
		rt.mqttMgr.Close()
	}
}

func (rt *AirRuntime) LoadTankSettingsFromDB() ([]TankSettingsRow, error) {
	rows, err := rt.db.Query(`SELECT tank_id, low_level, start_level, stop_level, delay_minutes, valve_mode, revision FROM air_tank_settings ORDER BY tank_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []TankSettingsRow
	for rows.Next() {
		var r TankSettingsRow
		if err := rows.Scan(&r.TankID, &r.Low, &r.Mid, &r.High, &r.DelayMinutes, &r.Mode, &r.Revision); err == nil {
			r.Start = r.Mid
			r.Stop = r.High
			if r.TankID == 2 {
				r.DeviceMode = "auto"
			} else {
				r.DeviceMode = "manual"
			}
			list = append(list, r)
		}
	}
	return list, nil
}

func (rt *AirRuntime) ReloadFromDB() error {
	var rev int
	var portsStr, devsStr string
	if err := rt.db.QueryRow(`SELECT revision, serial_ports_json, devices_json FROM air_device_config WHERE id = 1`).Scan(&rev, &portsStr, &devsStr); err != nil {
		return err
	}
	var ports []serialbus.PortConfig
	var devs []ConfiguredDevice
	_ = json.Unmarshal([]byte(portsStr), &ports)
	_ = json.Unmarshal([]byte(devsStr), &devs)
	validatedDevs, err := ValidateConfiguration(devs, ports)
	if err == nil {
		devs = validatedDevs
	}

	tanks, err := rt.LoadTankSettingsFromDB()
	if err != nil {
		return err
	}
	var acqSec int
	_ = rt.db.QueryRow(`SELECT interval_seconds FROM air_acquisition_settings WHERE id = 1`).Scan(&acqSec)
	if acqSec <= 0 {
		acqSec = 60
	}

	rt.mu.Lock()
	cfgChanged := rt.configRev != rev
	rt.configRev = rev
	rt.ports = ports
	rt.devices = devs
	rt.deviceByID = make(map[string]ConfiguredDevice, len(devs))
	for _, d := range devs {
		rt.deviceByID[d.ID] = d
	}
	rt.acqIntervalSec = acqSec
	rt.ctrl.Configure(tanks)
	if cfgChanged || rt.ctrl.monitored == nil {
		rt.ctrl.resetMonitoring(devs, rt.isolated, rt.Mono())
	}
	if cfgChanged {
		rt.readings = make(map[string]RuntimeReading)
	}
	rt.mu.Unlock()

	if cfgChanged {
		select {
		case rt.busReloadCh <- struct{}{}:
		default:
		}
	}
	rt.tracker.Notify()
	return nil
}

func (rt *AirRuntime) SetAcquisitionInterval(sec int) {
	rt.mu.Lock()
	rt.acqIntervalSec = sec
	rt.mu.Unlock()
	rt.tracker.Notify()
}

func (rt *AirRuntime) writableLocked() map[string]bool {
	portHasPath := make(map[string]bool)
	for _, p := range rt.ports {
		if p.Path != "" && !rt.isolated {
			portHasPath[p.ID] = true
		}
	}
	relayReady := make(map[string]ConfiguredDevice)
	for _, d := range rt.devices {
		if IsRelayID(d.ID) && d.Enabled && d.Access.Type == "rs485" && portHasPath[d.Access.Bus] {
			relayReady[d.ID] = d
		}
	}
	w := make(map[string]bool)
	for _, d := range rt.devices {
		if !d.Enabled || IsRelayID(d.ID) || d.Access.Type != "electrical" {
			continue
		}
		if d.Kind != "pump" && d.Kind != "solenoid" && d.Kind != "purifier" {
			continue
		}
		if _, ok := relayReady[d.Access.Module]; ok && d.Access.Channel != nil {
			w[d.ID] = true
		}
	}
	return w
}

func (rt *AirRuntime) Snapshot() (readings map[string]RuntimeReading, writable []string, intents map[string]any, configRev int, acqSec int) {
	now := rt.Mono()
	rt.mu.Lock()
	defer rt.mu.Unlock()

	readings = make(map[string]RuntimeReading, len(rt.readings))
	for k, r := range rt.readings {
		cp := r
		stale := r.ReceivedMono <= 0 || now < r.ReceivedMono || (now-r.ReceivedMono) > readingFreshSeconds || r.Stale
		cp.Stale = stale
		cp.FeedbackConfirmed = cp.Quality == "good" && !stale
		if r.Values != nil {
			cp.Values = make(map[string]any, len(r.Values))
			for vk, vv := range r.Values {
				cp.Values[vk] = vv
			}
		}
		readings[k] = cp
	}
	wMap := rt.writableLocked()
	for id := range wMap {
		writable = append(writable, id)
	}
	sort.Strings(writable)
	if writable == nil {
		writable = []string{}
	}
	intents = rt.ctrl.Intents()
	return readings, writable, intents, rt.configRev, rt.acqIntervalSec
}

func (rt *AirRuntime) SubmitManualCommand(cmdID string, tankID int, role string, enabled bool) (int, string) {
	now := rt.Mono()
	rt.mu.Lock()
	wMap := rt.writableLocked()
	req, errMsg := rt.ctrl.ManualRequest(tankID, role, enabled, cmdID, rt.readings, wMap, now)
	if errMsg != "" {
		rt.mu.Unlock()
		return 409, errMsg
	}
	enInt := 0
	if enabled {
		enInt = 1
	}
	nowUTC := time.Now().UTC()
	expUTC := nowUTC.Add(10 * time.Second)
	_, _ = rt.db.Exec(`INSERT INTO air_control_commands(id, tank_id, role, enabled, status, message, feedback_confirmed, expires_at, created_at) VALUES(?,?,?,?, 'accepted', '', 0, ?, ?)`,
		cmdID, tankID, role, enInt, expUTC.Format(time.RFC3339Nano), nowUTC.Format(time.RFC3339Nano))
	rt.dispatchWriteLocked(*req)
	rt.mu.Unlock()
	rt.tracker.Notify()
	return 202, ""
}

func (rt *AirRuntime) dispatchWriteLocked(req WriteRequest) {
	dev, ok := rt.deviceByID[req.Output]
	if !ok || !dev.Enabled || dev.Access.Type != "electrical" || dev.Access.Channel == nil {
		rt.ctrl.FinishWrite(req, false, rt.Mono())
		return
	}
	rel, ok := rt.deviceByID[dev.Access.Module]
	if !ok {
		rt.ctrl.FinishWrite(req, false, rt.Mono())
		return
	}
	q, ok := rt.writeQueues[rel.Access.Bus]
	if !ok {
		rt.ctrl.FinishWrite(req, false, rt.Mono())
		return
	}
	task := busWriteTask{
		req:         req,
		relayID:     rel.ID,
		channel:     *dev.Access.Channel,
		configRev:   rt.configRev,
		expiresMono: rt.Mono() + 10.0,
	}
	select {
	case q <- task:
	default:
		rt.ctrl.FinishWrite(req, false, rt.Mono())
	}
}

// authorizeWriteLocked 写继电器前执行二次安全鉴权（参考 service.py:148-203）：
// 校验命令未过期、配置代次未变更、更新未占用、服务健康、输出仍可写以及接通时的液位/联动联锁条件。
func (rt *AirRuntime) authorizeWriteLocked(task busWriteTask, now float64) (bool, string) {
	if task.expiresMono > 0 && now > task.expiresMono {
		return false, "控制指令已超时过期，取消写入。"
	}
	if task.configRev != rt.configRev {
		return false, "设备配置已变更，取消写入。"
	}
	wMap := rt.writableLocked()
	if !wMap[task.req.Output] {
		return false, "输出设备当前不可写，取消写入。"
	}
	if !task.req.Enabled {
		return true, ""
	}
	if rt.ota != nil && rt.ota.IsUpdating() {
		return false, "软件正在更新，禁止开启输出设备。"
	}
	if now >= 5.0 && ((now-rt.lastControlHeartbeat) >= 3.0 || (now-rt.lastSampleHeartbeat) >= 3.0) {
		return false, "设备服务暂不可用，取消开启输出。"
	}
	// 接通时复核关键联锁：循环泵须满足 1 号水箱液位 >= 低液位；净水器须满足 3 号补水阀开启
	if task.req.Output == Tanks[1].DeviceID || task.req.Output == Tanks[3].DeviceID {
		t1 := rt.ctrl.settings[1]
		lvlVal, okL := freshValueOf(rt.readings, Tanks[1].LevelID, "level", now)
		lvl, okF := lvlVal.(float64)
		if !okL || !okF || lvl < t1.Low {
			return false, "1号水箱处于低液位或液位反馈无效，禁止启动循环泵。"
		}
	}
	if task.req.Output == Tanks[2].DeviceID {
		v3Val, okV3 := freshValueOf(rt.readings, Tanks[3].ValveID, "enabled", now)
		if !okV3 || v3Val != true {
			return false, "3号补水阀未确认开启，净水器禁止单独启动。"
		}
	}
	return true, ""
}

func (rt *AirRuntime) busSupervisorLoop() {
	var workerStops []chan struct{}
	stopWorkers := func() {
		for _, ch := range workerStops {
			close(ch)
		}
		workerStops = nil
	}
	defer stopWorkers()

	startWorkers := func() {
		stopWorkers()
		rt.mu.Lock()
		ports := make([]serialbus.PortConfig, len(rt.ports))
		copy(ports, rt.ports)
		devs := make([]ConfiguredDevice, len(rt.devices))
		copy(devs, rt.devices)
		rev := rt.configRev
		rt.writeQueues = make(map[string]chan busWriteTask)
		for _, p := range ports {
			if p.Path != "" && !rt.isolated {
				q := make(chan busWriteTask, 32)
				rt.writeQueues[p.ID] = q
				wStop := make(chan struct{})
				workerStops = append(workerStops, wStop)
				go rt.runSingleBusLoop(p, devs, rev, q, wStop)
			}
		}
		rt.mu.Unlock()
	}

	startWorkers()
	for {
		select {
		case <-rt.stopCh:
			return
		case <-rt.busReloadCh:
			startWorkers()
		}
	}
}

func (rt *AirRuntime) runSingleBusLoop(portCfg serialbus.PortConfig, allDevs []ConfiguredDevice, configRev int, writeQ chan busWriteTask, stopCh chan struct{}) {
	tr := serialbus.NewSerialTransport(portCfg, rt.wireTap, rt.isolated)
	defer tr.Close()

	var busDevs []ConfiguredDevice
	devMap := make(map[string]ConfiguredDevice)
	drivers := make(map[string]protocols.Driver)
	var metas []serialbus.PollDeviceMeta

	for _, d := range allDevs {
		if (!d.Enabled && !IsRelayID(d.ID)) || d.Access.Type != "rs485" || d.Access.Bus != portCfg.ID || d.Address == nil {
			continue
		}
		drv, err := protocols.CreateDriver(d.Protocol, tr, protocols.DriverOptions{PackedInputs: true})
		if err != nil {
			continue
		}
		busDevs = append(busDevs, d)
		devMap[d.ID] = d
		drivers[d.ID] = drv
		metas = append(metas, serialbus.PollDeviceMeta{ID: d.ID, Kind: d.Kind, Protocol: d.Protocol})
	}

	safeCloseWritable := func() {
		if rt.isolated {
			return
		}
		for _, ed := range allDevs {
			if !ed.Enabled || IsRelayID(ed.ID) || ed.Access.Type != "electrical" || ed.Access.Channel == nil {
				continue
			}
			relDev, okR := devMap[ed.Access.Module]
			drv, okD := drivers[ed.Access.Module]
			if !okR || !okD || relDev.Address == nil {
				continue
			}
			_, _ = drv.Write(*relDev.Address, fmt.Sprintf("output:%d", *ed.Access.Channel), false, nil)
		}
	}
	safeCloseWritable()
	defer safeCloseWritable()

	planner := serialbus.NewTieredPollPlanner(true)
	var deferredTasks []busWriteTask

	execTask := func(task busWriteTask) {
		relDev, ok := devMap[task.relayID]
		drv, okDrv := drivers[task.relayID]
		nowCheck := rt.Mono()
		rt.mu.Lock()
		authorized, denyReason := rt.authorizeWriteLocked(task, nowCheck)
		if !ok || !okDrv || relDev.Address == nil || !authorized {
			rt.ctrl.FinishWrite(task.req, false, nowCheck)
			rt.mu.Unlock()
			if denyReason != "" && rt.diag != nil {
				rt.diag.Append(core.NewLogEntry(time.Now(), "control", task.req.Output, denyReason, true))
			}
			rt.tracker.Notify()
			return
		}
		rt.mu.Unlock()

		capKey := fmt.Sprintf("output:%d", task.channel)
		_, err := drv.Write(*relDev.Address, capKey, task.req.Enabled, nil)
		// 继电器写失败 60ms 瞬时重试一次
		if err != nil && !rt.isolated {
			time.Sleep(60 * time.Millisecond)
			_, err = drv.Write(*relDev.Address, capKey, task.req.Enabled, nil)
		}
		writeDoneMono := rt.Mono()
		if err != nil {
			if rt.diag != nil {
				rt.diag.Append(core.NewLogEntry(time.Now(), "communication", relDev.Name, fmt.Sprintf("%s · 站号 %d · 写通道 %d 失败: %v", portCfg.Name, *relDev.Address, task.channel, err), true))
			}
			rt.mu.Lock()
			rt.ctrl.FinishWrite(task.req, false, writeDoneMono)
			rt.mu.Unlock()
			rt.tracker.Notify()
			return
		}
		// 关键时序修复：先调用 FinishWrite 写入 awaitingSince，再立即回读继电器，保证回读 ReceivedMono >= awaitingSince
		rt.mu.Lock()
		rt.ctrl.FinishWrite(task.req, true, writeDoneMono)
		rt.mu.Unlock()
		rd, rErr := drv.Read(*relDev.Address)
		if rErr != nil && !rt.isolated {
			time.Sleep(60 * time.Millisecond)
			rd, rErr = drv.Read(*relDev.Address)
		}
		if rErr == nil {
			rt.applyPolledReading(relDev, rd, allDevs, configRev, rt.Mono())
		}
		rt.tracker.Notify()
	}

	drainWrites := func() {
		if !planner.HasOnlineReverifyPending() && len(deferredTasks) > 0 {
			pending := deferredTasks
			deferredTasks = nil
			for _, t := range pending {
				execTask(t)
			}
		}
		for {
			select {
			case task := <-writeQ:
				// 在线站紧接复核期，普通自动开启写指令顺延一拍；手动与保护关闭指令立即执行
				if task.req.Enabled && planner.HasOnlineReverifyPending() {
					deferredTasks = append(deferredTasks, task)
					continue
				}
				execTask(task)
			default:
				return
			}
		}
	}

	for {
		select {
		case <-stopCh:
			return
		case <-rt.stopCh:
			return
		default:
		}

		// 每两笔采集之间优先排空控制写指令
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
			case task := <-writeQ:
				// 立即唤醒处理写指令
				writeQ <- task
				continue
			case <-time.After(waitDur):
				continue
			}
		}

		dev := devMap[dueID]
		drv := drivers[dueID]
		rawReading, err := drv.Read(*dev.Address)
		ended := rt.Mono()
		if err != nil {
			rawReading = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
		}
		eff, suppressed := planner.RecordOutcome(dev.ID, rawReading, err, ended, dev.Kind, dev.Protocol, 5.0, true)
		if rt.diag != nil && !suppressed {
			ctxStr := fmt.Sprintf("%s · 站号 %d · ", portCfg.Name, *dev.Address)
			errReason := ""
			if err != nil {
				errReason = err.Error()
			}
			rt.diag.ObserveDevice(dev.Name, ctxStr, errReason)
		}
		if !suppressed {
			rt.applyPolledReading(dev, eff, allDevs, configRev, ended)
		}
	}
}

func (rt *AirRuntime) applyPolledReading(dev ConfiguredDevice, rd serialbus.DeviceReading, allDevs []ConfiguredDevice, configRev int, nowMono float64) {
	vals := make(map[string]any, len(rd.Values)+1)
	for k, v := range rd.Values {
		vals[k] = v
	}
	if dev.Kind == "pressure" && rd.Quality == "good" {
		if lvl, ok := ConvertPressureToLevel(vals); ok {
			vals["level"] = lvl
		}
	}
	if dev.Kind == "energy_meter" && rd.Quality == "good" {
		if totalEnergy, ok := vals["total_energy"].(float64); ok {
			var powerPtr *float64
			if pw, okP := vals["active_power"].(float64); okP {
				powerPtr = &pw
			}
			nowTime := time.Now()
			loc := time.FixedZone("CST", 8*3600)
			curDay := nowTime.In(loc).Format("2006-01-02")
			rt.mu.Lock()
			shouldSave := !rt.hasEnergyLedgerSaved ||
				rt.lastEnergyLedgerDay != curDay ||
				math.Abs(totalEnergy-rt.lastEnergyLedgerVal) >= 0.01 ||
				(nowMono-rt.lastEnergyLedgerMono) >= 30.0
			if shouldSave {
				rt.hasEnergyLedgerSaved = true
				rt.lastEnergyLedgerDay = curDay
				rt.lastEnergyLedgerVal = totalEnergy
				rt.lastEnergyLedgerMono = nowMono
			}
			rt.mu.Unlock()
			if shouldSave {
				_ = RecordDailyEnergyReading(rt.db, totalEnergy, powerPtr, nowTime)
			}
		}
	}

	rt.mu.Lock()
	if rt.configRev != configRev {
		rt.mu.Unlock()
		return
	}
	if rd.Quality != "good" {
		delete(rt.historyCarry, dev.ID)
	}
	rt.readings[dev.ID] = RuntimeReading{
		Quality:           rd.Quality,
		Stale:             false,
		Values:            vals,
		FeedbackConfirmed: rd.Quality == "good",
		ConfigRevision:    configRev,
		ReceivedMono:      nowMono,
	}

	// 若本次采集的是继电器，投影其各通道真实线圈反馈至绑定的电控设备（补水阀/循环泵/净水器）
	if IsRelayID(dev.ID) {
		for _, ed := range allDevs {
			if !ed.Enabled || IsRelayID(ed.ID) || ed.Access.Type != "electrical" || ed.Access.Module != dev.ID || ed.Access.Channel == nil {
				continue
			}
			metricKey := "running"
			if ed.Kind == "solenoid" {
				metricKey = "enabled"
			}
			chKey := fmt.Sprintf("output:%d", *ed.Access.Channel)
			if rd.Quality == "good" {
				if bVal, ok := vals[chKey].(bool); ok {
					rt.readings[ed.ID] = RuntimeReading{
						Quality:           "good",
						Stale:             false,
						Values:            map[string]any{metricKey: bVal},
						FeedbackConfirmed: true,
						ConfigRevision:    configRev,
						ReceivedMono:      nowMono,
					}
					continue
				}
			}
			rt.readings[ed.ID] = RuntimeReading{
				Quality:           "offline",
				Stale:             false,
				Values:            map[string]any{metricKey: nil},
				FeedbackConfirmed: false,
				ConfigRevision:    configRev,
				ReceivedMono:      nowMono,
			}
		}
	}
	rt.mu.Unlock()
	rt.tracker.Notify()
}

func (rt *AirRuntime) controlLoop() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-rt.stopCh:
			return
		case <-ticker.C:
			now := rt.Mono()
			rt.mu.Lock()
			rt.lastControlHeartbeat = now
			wMap := rt.writableLocked()
			reqs := rt.ctrl.Step(rt.readings, wMap, now)
			for _, req := range reqs {
				rt.dispatchWriteLocked(req)
			}
			events := rt.ctrl.TakeEvents()
			hasWritable := len(wMap) > 0
			rt.mu.Unlock()

			// 清理超 10s 过期的控制指令
			_, _ = rt.db.Exec(`UPDATE air_control_commands SET status='expired', message='控制指令已超时过期。' WHERE status='accepted' AND expires_at <> '' AND expires_at < ?`, time.Now().UTC().Format(time.RFC3339Nano))

			if len(events) > 0 {
				rt.persistControllerEvents(events, hasWritable)
				rt.tracker.Notify()
			}
		}
	}
}

func (rt *AirRuntime) persistControllerEvents(events []ControllerEvent, hasWritable bool) {
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	for _, ev := range events {
		if ev.CommandID != "" {
			fc := 0
			if ev.Status == "feedback_confirmed" {
				fc = 1
			}
			_, _ = rt.db.Exec(`UPDATE air_control_commands SET status = ?, message = ?, feedback_confirmed = ? WHERE id = ?`,
				ev.Status, ev.Message, fc, ev.CommandID)
		}
		if ev.Output != "" && ev.Message != "" {
			name := ev.Output
			if slot, ok := catalogByID[ev.Output]; ok {
				name = slot.Name
			}
			// 输出失败/超时报警做 5 分钟同设备同消息去重（参考 service.py:389-400）
			dedupKey := name + "|" + ev.Message
			nowT := time.Now()
			rt.mu.Lock()
			lastAt, seen := rt.lastAlarmAt[dedupKey]
			skip := seen && nowT.Sub(lastAt) < 5*time.Minute
			if !skip {
				rt.lastAlarmAt[dedupKey] = nowT
			}
			rt.mu.Unlock()
			if !skip {
				_, _ = rt.db.Exec(`INSERT INTO air_alarms(recorded_at, device, message, level) VALUES(?, ?, ?, 'warning')`,
					nowISO, name, ev.Message)
			}
		}
		if ev.HasTank {
			tankName := Tanks[ev.TankID].Name
			var activeID int64
			errFind := rt.db.QueryRow(`SELECT id FROM air_alarms WHERE device = ? AND recovered_at IS NULL ORDER BY id DESC LIMIT 1`, tankName).Scan(&activeID)
			hadActive := errFind == nil && activeID > 0
			if ev.Fault && !hadActive {
				msg := ev.Message
				if msg == "" {
					msg = "水位或已接入设备的反馈不可用，请检查采集状态。"
				}
				_, _ = rt.db.Exec(`INSERT INTO air_alarms(recorded_at, device, message, level) VALUES(?, ?, ?, 'warning')`,
					nowISO, tankName, msg)
			} else if !ev.Fault && hadActive {
				_, _ = rt.db.Exec(`UPDATE air_alarms SET recovered_at = ? WHERE device = ? AND recovered_at IS NULL`, nowISO, tankName)
			}
		}
	}
}

func (rt *AirRuntime) sampleLoop() {
	var lastSaved time.Time
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	historyMetricKeys := map[string][]string{
		"pressure":     {"level"},
		"temperature":  {"temperature"},
		"pump":         {"running"},
		"solenoid":     {"enabled"},
		"purifier":     {"running"},
		"energy_meter": {"total_energy", "active_power"},
	}

	for {
		select {
		case <-rt.stopCh:
			return
		case <-ticker.C:
			rt.mu.Lock()
			rt.lastSampleHeartbeat = rt.Mono()
			rt.mu.Unlock()

			readings, _, _, _, interval := rt.Snapshot()
			if !lastSaved.IsZero() && time.Since(lastSaved) < time.Duration(interval)*time.Second {
				continue
			}
			lastSaved = time.Now()

			// 历史采样压缩：仅保留固定设备有效数值（电表只存 total_energy + active_power）、不存继电器原始通道、维护 carry 沿用、无有效数据不写空行
			compact := make(map[string]any)
			rt.mu.Lock()
			for _, slot := range catalogSlots {
				cfg := rt.deviceByID[slot.ID]
				if !cfg.Enabled {
					delete(rt.historyCarry, slot.ID)
					continue
				}
				keys := historyMetricKeys[slot.Kind]
				if len(keys) == 0 {
					continue
				}
				r, ok := readings[slot.ID]
				if !ok || r.Quality != "good" {
					delete(rt.historyCarry, slot.ID)
					continue
				}
				if r.Stale {
					if carried, okC := rt.historyCarry[slot.ID]; okC {
						compact[slot.ID] = carried
					}
					continue
				}
				cleanVals := make(map[string]any)
				for _, mk := range keys {
					rawVal, exists := r.Values[mk]
					if !exists || rawVal == nil {
						continue
					}
					switch v := rawVal.(type) {
					case float64:
						if !math.IsNaN(v) && !math.IsInf(v, 0) {
							cleanVals[mk] = math.Round(v*1000.0) / 1000.0
						}
					case bool:
						cleanVals[mk] = v
					}
				}
				if len(cleanVals) > 0 {
					entry := map[string]any{"quality": "good", "values": cleanVals}
					compact[slot.ID] = entry
					rt.historyCarry[slot.ID] = entry
				}
			}
			rt.mu.Unlock()
			if len(compact) == 0 {
				continue
			}

			rawJSON, err := json.Marshal(compact)
			if err != nil {
				continue
			}
			nowISO := time.Now().UTC().Format(time.RFC3339Nano)
			_, _ = rt.db.Exec(`INSERT INTO air_samples(recorded_at, devices_json) VALUES(?, ?)`, nowISO, string(rawJSON))
			_, _ = rt.db.Exec(`DELETE FROM air_samples WHERE id <= COALESCE((SELECT id FROM air_samples ORDER BY id DESC LIMIT 1 OFFSET 300000), 0)`)
		}
	}
}

func (rt *AirRuntime) buildStatusDevicesMap(readings map[string]RuntimeReading) map[string]any {
	rt.mu.Lock()
	devs := make([]ConfiguredDevice, len(rt.devices))
	copy(devs, rt.devices)
	rev := rt.configRev
	rt.mu.Unlock()

	cfgByID := make(map[string]ConfiguredDevice, len(devs))
	for _, d := range devs {
		cfgByID[d.ID] = d
	}

	out := make(map[string]any, len(devs))
	for _, slot := range catalogSlots {
		cd := cfgByID[slot.ID]
		qual := "disabled"
		if cd.Enabled {
			qual = "offline"
		}
		nullVals := make(map[string]any)
		if slot.Kind == "energy_meter" {
			for _, k := range energyMeterKeys {
				nullVals[k] = nil
			}
		} else {
			for _, m := range slot.Metrics {
				nullVals[m.Key] = nil
			}
		}
		out[slot.ID] = map[string]any{
			"quality":            qual,
			"values":             nullVals,
			"feedback_confirmed": false,
		}
		if cd.Enabled {
			if r, ok := readings[slot.ID]; ok && (r.ConfigRevision == 0 || r.ConfigRevision == rev) {
				if slot.Kind == "energy_meter" {
					merged := make(map[string]any, len(energyMeterKeys))
					for _, k := range energyMeterKeys {
						merged[k] = nil
					}
					for k, v := range r.Values {
						merged[k] = v
					}
					r.Values = merged
				}
				out[slot.ID] = r
			}
		}
	}
	for _, cd := range devs {
		if !IsRelayID(cd.ID) {
			continue
		}
		metrics, _, _ := RelayMetricsAndChannels(cd.Protocol)
		nullVals := make(map[string]any, len(metrics))
		for _, m := range metrics {
			nullVals[m.Key] = nil
		}
		out[cd.ID] = map[string]any{
			"quality":            "offline",
			"values":             nullVals,
			"feedback_confirmed": false,
		}
		if r, ok := readings[cd.ID]; ok && (r.ConfigRevision == 0 || r.ConfigRevision == rev) {
			out[cd.ID] = r
		}
	}
	return out
}

// buildMqttPayload 严格对齐 api/core/telemetry.py:26-128（[status_code, value] 二元组、standby_pumps 与 energy_meter）。
func (rt *AirRuntime) buildMqttPayload() ([]byte, error) {
	ident, _, _ := ReadAirDeviceIdentity(rt.dataDir)
	readings, _, _, _, _ := rt.Snapshot()
	tanks, _ := rt.LoadTankSettingsFromDB()
	tankByID := make(map[int]TankSettingsRow, len(tanks))
	for _, t := range tanks {
		tankByID[t.TankID] = t
	}
	rt.mu.Lock()
	cfgByID := make(map[string]ConfiguredDevice, len(rt.deviceByID))
	for k, v := range rt.deviceByID {
		cfgByID[k] = v
	}
	rt.mu.Unlock()

	metricCell := func(devID, metricKey, metricType string, minVal, maxVal *float64) []any {
		cfg, okCfg := cfgByID[devID]
		if !okCfg || !cfg.Enabled {
			return []any{2, nil}
		}
		r, okR := readings[devID]
		if !okR {
			return []any{0, nil}
		}
		if r.Quality == "disabled" {
			return []any{2, nil}
		}
		if r.Stale || r.Quality == "offline" {
			return []any{0, nil}
		}
		if r.Quality != "good" {
			return []any{3, nil}
		}
		raw := r.Values[metricKey]
		if metricType == "boolean" {
			if b, okB := raw.(bool); okB {
				return []any{1, b}
			}
			return []any{1, nil}
		}
		var num float64
		var okN bool
		switch v := raw.(type) {
		case float64:
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				num = math.Round(v*1000.0) / 1000.0
				okN = true
			}
		case int:
			num = float64(v)
			okN = true
		}
		if !okN {
			return []any{1, nil}
		}
		if (minVal != nil && num < *minVal) || (maxVal != nil && num > *maxVal) {
			return []any{1, nil}
		}
		return []any{1, num}
	}

	min0, max2 := 0.0, 2.0
	tanksList := make([]map[string]any, 0, 3)
	for _, tid := range []int{1, 2, 3} {
		meta := Tanks[tid]
		cfg, okT := tankByID[tid]
		low, mid, high, delay := 0.2, 1.0, 1.5, 2
		valveMode := "auto"
		if okT {
			low, mid, high, delay = cfg.Low, cfg.Mid, cfg.High, cfg.DelayMinutes
			if cfg.Mode == "auto" || cfg.Mode == "manual" {
				valveMode = cfg.Mode
			}
		}
		deviceMode := "manual"
		if tid == 2 {
			deviceMode = "auto"
		}
		tanksList = append(tanksList, map[string]any{
			"tank_id": tid,
			"thresholds": map[string]any{
				"low":           math.Round(low*1000.0) / 1000.0,
				"mid":           math.Round(mid*1000.0) / 1000.0,
				"high":          math.Round(high*1000.0) / 1000.0,
				"delay_minutes": delay,
			},
			"modes": map[string]any{
				"valve":  valveMode,
				"device": deviceMode,
			},
			"temperature": metricCell(meta.TempID, "temperature", "number", nil, nil),
			"level":       metricCell(meta.LevelID, "level", "number", &min0, &max2),
			"valve":       metricCell(meta.ValveID, "enabled", "boolean", nil, nil),
			"device":      metricCell(meta.DeviceID, "running", "boolean", nil, nil),
		})
	}

	loc := time.FixedZone("CST", 8*3600)
	payload := map[string]any{
		"device_id": ident.DeviceCode,
		"time":      time.Now().In(loc).Format("2006-01-02 15:04:05"),
		"tanks":     tanksList,
		"standby_pumps": map[string]any{
			"heat_source": metricCell("cabinet.pump2", "running", "boolean", nil, nil),
			"hot_water":   metricCell("cabinet.hotPump2", "running", "boolean", nil, nil),
		},
		"energy_meter": map[string]any{
			"total_energy": metricCell("cabinet.meter1", "total_energy", "number", &min0, nil),
			"active_power": metricCell("cabinet.meter1", "active_power", "number", nil, nil),
		},
	}
	return json.Marshal(payload)
}
