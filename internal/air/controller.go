package air

import (
	"math"

	"github.com/google/uuid"
)

type WriteRequest struct {
	ID        string
	Output    string
	Enabled   bool
	CommandID string
}

type ControllerEvent struct {
	CommandID string
	Status    string
	Message   string
	Output    string
	TankID    int
	HasTank   bool
	Fault     bool
}

type configSignature struct {
	initialized  bool
	mode         string
	delayMinutes int
	low          float64
	mid          float64
	high         float64
	revision     int
}

type outputControlState struct {
	sig             configSignature
	candidate       *bool
	candidateSince  float64
	pending         *WriteRequest
	awaiting        *bool
	awaitingSince   float64
	awaitingCommand string
	manual          *bool
	forceOff        bool
	retryAt         float64
	mustClose       bool
}

const (
	readingFreshSeconds = 5.0
	startupGraceSeconds = 15.0
)

type RuntimeReading struct {
	Quality           string         `json:"quality"`
	Stale             bool           `json:"stale"`
	Values            map[string]any `json:"values"`
	FeedbackConfirmed bool           `json:"feedback_confirmed"`
	ConfigRevision    int            `json:"config_revision,omitempty"`
	ReceivedMono      float64        `json:"-"`
}

func freshValueOf(readings map[string]RuntimeReading, deviceID, key string, nowMono float64) (any, bool) {
	r, ok := readings[deviceID]
	if !ok || r.Quality != "good" || r.Stale {
		return nil, false
	}
	if r.ReceivedMono <= 0 || nowMono < r.ReceivedMono || (nowMono-r.ReceivedMono) > readingFreshSeconds {
		return nil, false
	}
	val, exists := r.Values[key]
	if !exists || val == nil {
		return nil, false
	}
	switch v := val.(type) {
	case bool:
		return v, true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, false
		}
		return v, true
	case int:
		return float64(v), true
	default:
		return nil, false
	}
}

func boolPtr(b bool) *bool { return &b }

// TankController 严格实现空气能 0.1.17 三水箱控制状态机：
// - 1/2/3号补水阀：自动/手动双模式 + 默认 2 分钟防抖迟滞控制；
// - 热源循环泵(1)、热水循环泵(3)：单一开关模式 + 1 号水箱低液位强制关停与锁定保护；
// - 净水器(2)：只读无开关，完全跟随 3 号补水阀同步启停。
type TankController struct {
	settings     map[int]TankSettingsRow
	outputs      map[string]*outputControlState
	faults       map[int]bool
	events       []ControllerEvent
	monitored    map[string]bool
	monitorSince float64
	isolated     bool
}

func NewTankController() *TankController {
	outs := make(map[string]*outputControlState)
	for _, t := range Tanks {
		outs[t.ValveID] = &outputControlState{}
		outs[t.DeviceID] = &outputControlState{}
	}
	return &TankController{
		settings: make(map[int]TankSettingsRow),
		outputs:  outs,
		faults:   make(map[int]bool),
	}
}

func (c *TankController) Configure(rows []TankSettingsRow) {
	m := make(map[int]TankSettingsRow, len(rows))
	for _, r := range rows {
		m[r.TankID] = r
	}
	c.settings = m
}

func (c *TankController) cancelPending(st *outputControlState) {
	if st.pending != nil {
		if st.pending.Enabled {
			st.forceOff = true
			st.mustClose = true
			st.manual = boolPtr(false)
		}
		if st.pending.CommandID != "" {
			c.events = append(c.events, ControllerEvent{
				CommandID: st.pending.CommandID,
				Status:    "interrupted",
				Message:   "设备状态已变化，指令已取消。",
			})
		}
		st.pending = nil
	}
}

func (c *TankController) interruptFeedback(st *outputControlState) {
	if st.awaitingCommand != "" {
		c.events = append(c.events, ControllerEvent{
			CommandID: st.awaitingCommand,
			Status:    "interrupted",
			Message:   "设备反馈未确认，指令已中止。",
		})
	}
	st.awaiting = nil
	st.awaitingCommand = ""
}

func (c *TankController) enqueueRequest(output string, enabled bool, commandID string) WriteRequest {
	st := c.outputs[output]
	c.cancelPending(st)
	req := WriteRequest{
		ID:        uuid.NewString(),
		Output:    output,
		Enabled:   enabled,
		CommandID: commandID,
	}
	cp := req
	st.pending = &cp
	st.awaiting = nil
	st.candidate = nil
	return req
}

func (c *TankController) FinishWrite(req WriteRequest, success bool, nowMono float64) {
	st, ok := c.outputs[req.Output]
	if !ok || st.pending == nil || st.pending.ID != req.ID {
		return
	}
	st.pending = nil
	if success {
		st.awaiting = boolPtr(req.Enabled)
		st.awaitingSince = nowMono
		st.awaitingCommand = req.CommandID
	} else {
		st.forceOff = true
		st.manual = boolPtr(false)
		st.retryAt = nowMono + 1.0
	}
	if req.CommandID != "" {
		status := "rejected"
		msg := "设备指令执行失败。"
		if success {
			status = "executed"
			msg = "指令已执行，请查看设备反馈。"
		}
		c.events = append(c.events, ControllerEvent{
			CommandID: req.CommandID,
			Status:    status,
			Message:   msg,
		})
	}
	if !success {
		c.events = append(c.events, ControllerEvent{
			Output:  req.Output,
			Message: "设备指令执行失败。",
		})
	}
}

func (c *TankController) feedbackOf(readings map[string]RuntimeReading, tank TankRoleMap, role string, nowMono float64) *bool {
	key := "running"
	devID := tank.DeviceID
	if role == "valve" {
		key = "enabled"
		devID = tank.ValveID
	}
	v, ok := freshValueOf(readings, devID, key, nowMono)
	if !ok {
		return nil
	}
	b, isB := v.(bool)
	if !isB {
		return nil
	}
	return boolPtr(b)
}

func (c *TankController) tankLevelOf(tankID int, readings map[string]RuntimeReading, nowMono float64) *float64 {
	t, ok := Tanks[tankID]
	if !ok {
		return nil
	}
	v, ok := freshValueOf(readings, t.LevelID, "level", nowMono)
	if !ok {
		return nil
	}
	f, isF := v.(float64)
	if !isF || f < 0.0 || f > 2.0 {
		return nil
	}
	return &f
}

func (c *TankController) manualReady(tankID int, role string, readings map[string]RuntimeReading, writable map[string]bool, nowMono float64) bool {
	t := Tanks[tankID]
	outID := t.DeviceID
	if role == "valve" {
		outID = t.ValveID
	}
	return writable[outID] && c.feedbackOf(readings, t, role, nowMono) != nil
}

func (c *TankController) ManualRequest(tankID int, role string, enabled bool, commandID string, readings map[string]RuntimeReading, writable map[string]bool, nowMono float64) (*WriteRequest, string) {
	cfg, ok := c.settings[tankID]
	if !ok {
		return nil, "水箱配置不存在。"
	}
	t := Tanks[tankID]
	outID := t.DeviceID
	if role == "valve" {
		outID = t.ValveID
	}
	ready := c.manualReady(tankID, role, readings, writable, nowMono)

	if role == "valve" {
		if cfg.Mode != "manual" {
			return nil, "请先切换为手动模式。"
		}
		if !writable[outID] || (enabled && !ready) {
			if enabled {
				return nil, "设备反馈异常，无法开启。"
			}
			return nil, "设备控制不可用。"
		}
	} else if tankID == 2 {
		return nil, "净水器跟随3号补水阀同步运行，无需单独操作。"
	} else {
		if !writable[outID] || (enabled && !ready) {
			if enabled {
				return nil, "设备反馈异常，无法开启。"
			}
			return nil, "设备控制不可用。"
		}
		if enabled {
			cfg1, has1 := c.settings[1]
			var lvl1 *float64
			if has1 {
				lvl1 = c.tankLevelOf(1, readings, nowMono)
			}
			low1 := 0.2
			if has1 {
				low1 = cfg1.Low
			}
			if lvl1 == nil {
				return nil, "1号水箱水位异常，无法开启。"
			}
			if *lvl1 < low1 {
				return nil, "1号水箱低于低水位，请先补水。"
			}
		}
	}

	st := c.outputs[outID]
	if st.pending != nil || st.awaiting != nil {
		return nil, "设备指令处理中，请稍后重试。"
	}
	if enabled && st.forceOff {
		return nil, "请等待设备关闭反馈。"
	}
	st.manual = boolPtr(enabled)
	req := c.enqueueRequest(outID, enabled, commandID)
	return &req, ""
}

func (c *TankController) markUnready(st *outputControlState) {
	st.forceOff = true
	st.manual = boolPtr(false)
	st.candidate = nil
	if st.pending != nil && st.pending.Enabled {
		c.cancelPending(st)
	}
	if st.awaiting != nil && *st.awaiting {
		st.mustClose = true
		c.interruptFeedback(st)
	}
}

func (c *TankController) advanceAwaiting(output string, st *outputControlState, current *bool, readings map[string]RuntimeReading, nowMono float64) {
	if st.awaiting == nil {
		return
	}
	rec := readings[output].ReceivedMono
	if current != nil && *current == *st.awaiting && rec >= st.awaitingSince {
		if st.awaitingCommand != "" {
			c.events = append(c.events, ControllerEvent{
				CommandID: st.awaitingCommand,
				Status:    "feedback_confirmed",
				Message:   "设备反馈已确认。",
			})
		}
		if !*st.awaiting {
			st.mustClose = false
		}
		st.awaitingCommand = ""
		st.awaiting = nil
	} else if nowMono-st.awaitingSince >= 10.0 {
		st.mustClose = st.mustClose || *st.awaiting
		st.manual = boolPtr(false)
		c.interruptFeedback(st)
		st.forceOff = true
		c.events = append(c.events, ControllerEvent{
			Output:  output,
			Message: "设备输出反馈超时。",
		})
	}
}

func (c *TankController) advanceForceOff(output string, st *outputControlState, current *bool, writable map[string]bool, nowMono float64, requests *[]WriteRequest) bool {
	if !st.forceOff {
		return false
	}
	st.candidate = nil
	if current != nil && !*current && !st.mustClose && st.pending == nil && st.awaiting == nil {
		st.forceOff = false
	} else if writable[output] && st.pending == nil && st.awaiting == nil && nowMono >= st.retryAt {
		*requests = append(*requests, c.enqueueRequest(output, false, ""))
	}
	return true
}

func (c *TankController) stepValve(tankID int, tank TankRoleMap, cfg TankSettingsRow, level *float64, current *bool, readings map[string]RuntimeReading, writable map[string]bool, nowMono float64, requests *[]WriteRequest) {
	outID := tank.ValveID
	st := c.outputs[outID]
	hwReady := c.manualReady(tankID, "valve", readings, writable, nowMono)
	roleReady := hwReady
	if cfg.Mode != "manual" {
		roleReady = level != nil && hwReady
	}
	sig := configSignature{
		initialized: true, mode: cfg.Mode, delayMinutes: cfg.DelayMinutes,
		low: cfg.Low, mid: cfg.Mid, high: cfg.High, revision: cfg.Revision,
	}
	if sig != st.sig {
		prevMode := ""
		if st.sig.initialized {
			prevMode = st.sig.mode
		}
		st.sig = sig
		st.candidate = nil
		c.cancelPending(st)
		if st.awaiting != nil && *st.awaiting {
			st.forceOff = true
			st.mustClose = true
			st.manual = boolPtr(false)
			c.interruptFeedback(st)
		}
		if cfg.Mode == "manual" {
			if st.forceOff {
				st.manual = boolPtr(false)
			} else if prevMode != "manual" {
				if current != nil {
					st.manual = boolPtr(*current)
				} else {
					st.manual = nil
				}
			}
		} else {
			st.manual = nil
		}
	}
	if !roleReady {
		c.markUnready(st)
	}
	c.advanceAwaiting(outID, st, current, readings, nowMono)
	if c.advanceForceOff(outID, st, current, writable, nowMono, requests) {
		return
	}
	if !roleReady || st.pending != nil || st.awaiting != nil || current == nil {
		return
	}
	if cfg.Mode == "manual" {
		desired := *current
		if st.manual != nil {
			desired = *st.manual
		}
		if desired != *current {
			*requests = append(*requests, c.enqueueRequest(outID, desired, ""))
		}
		return
	}

	// 自动模式：低于中水位防抖开启，达到高水位防抖关闭，中~高区间保持当前状态
	desired := *current
	if *level < cfg.Mid {
		desired = true
	} else if *level >= cfg.High {
		desired = false
	}
	if desired == *current {
		st.candidate = nil
	} else if st.candidate == nil || *st.candidate != desired {
		st.candidate = boolPtr(desired)
		st.candidateSince = nowMono
	} else if nowMono-st.candidateSince >= float64(cfg.DelayMinutes*60) {
		*requests = append(*requests, c.enqueueRequest(outID, desired, ""))
	}
}

func (c *TankController) stepPump(tankID int, tank TankRoleMap, current *bool, level1 *float64, low1 float64, readings map[string]RuntimeReading, writable map[string]bool, nowMono float64, requests *[]WriteRequest) {
	outID := tank.DeviceID
	st := c.outputs[outID]
	hwReady := c.manualReady(tankID, "device", readings, writable, nowMono)
	roleReady := hwReady && level1 != nil
	if !st.sig.initialized {
		st.sig = configSignature{initialized: true, mode: "pump"}
		if st.forceOff {
			st.manual = boolPtr(false)
		} else if current != nil {
			st.manual = boolPtr(*current)
		}
	}
	if !roleReady {
		c.markUnready(st)
	} else if *level1 < low1 {
		st.manual = boolPtr(false)
		st.candidate = nil
		if st.pending != nil && st.pending.Enabled {
			c.cancelPending(st)
		}
		if st.awaiting != nil && *st.awaiting {
			st.forceOff = true
			st.mustClose = true
			c.interruptFeedback(st)
		}
	}
	c.advanceAwaiting(outID, st, current, readings, nowMono)
	if c.advanceForceOff(outID, st, current, writable, nowMono, requests) {
		return
	}
	if !roleReady || st.pending != nil || st.awaiting != nil || current == nil {
		return
	}
	if *level1 < low1 {
		if *current {
			*requests = append(*requests, c.enqueueRequest(outID, false, ""))
		}
		return
	}
	desired := *current
	if st.manual != nil {
		desired = *st.manual
	}
	if desired != *current {
		*requests = append(*requests, c.enqueueRequest(outID, desired, ""))
	}
}

func (c *TankController) stepPurifier(tank TankRoleMap, current *bool, v3Current *bool, readings map[string]RuntimeReading, writable map[string]bool, nowMono float64, requests *[]WriteRequest) {
	outID := tank.DeviceID
	st := c.outputs[outID]
	st.manual = nil
	hwReady := c.manualReady(2, "device", readings, writable, nowMono)
	if !hwReady {
		c.markUnready(st)
	}

	_, has3 := c.settings[3]
	v3Ready := has3 && c.manualReady(3, "valve", readings, writable, nowMono)
	v3St := c.outputs[Tanks[3].ValveID]

	desired := false
	if !v3Ready || v3St.forceOff || (v3St.pending != nil && !v3St.pending.Enabled) || (v3St.awaiting != nil && !*v3St.awaiting) {
		desired = false
	} else if (v3St.pending != nil && v3St.pending.Enabled) || (v3St.awaiting != nil && *v3St.awaiting) || (v3Current != nil && *v3Current) {
		desired = true
	}

	if !desired {
		if st.pending != nil && st.pending.Enabled {
			c.cancelPending(st)
		}
		if st.awaiting != nil && *st.awaiting {
			st.forceOff = true
			st.mustClose = true
			c.interruptFeedback(st)
		}
	}
	c.advanceAwaiting(outID, st, current, readings, nowMono)
	if c.advanceForceOff(outID, st, current, writable, nowMono, requests) {
		return
	}
	if !hwReady || st.pending != nil || st.awaiting != nil || current == nil {
		return
	}
	if desired != *current {
		*requests = append(*requests, c.enqueueRequest(outID, desired, ""))
	}
}

// 配置激活后只监视已接入设备。隔离运行不因缺少外设产生报警或恢复事件。
func (c *TankController) resetMonitoring(devices []ConfiguredDevice, isolated bool, now float64) {
	c.monitored = make(map[string]bool)
	c.monitorSince = now
	c.isolated = isolated
	clear(c.faults)
	if !isolated {
		for _, d := range devices {
			c.monitored[d.ID] = d.Enabled
		}
	}
}

func (c *TankController) observeTank(tank TankRoleMap, writable map[string]bool, level *float64, valveFB, deviceFB *bool, now float64) {
	enabled := c.monitored
	if enabled == nil {
		enabled = writable
	}
	valve, device := enabled[tank.ValveID], enabled[tank.DeviceID]
	levelExpected := enabled[tank.LevelID] || (valve && c.settings[tank.TankID].Mode != "manual")
	if !levelExpected && !valve && !device {
		if !c.isolated {
			if previous, known := c.faults[tank.TankID]; !known || previous {
				c.events = append(c.events, ControllerEvent{TankID: tank.TankID, HasTank: true, Fault: false})
				c.faults[tank.TankID] = false
			}
		}
		return
	}
	levelMissingConfig := levelExpected && !enabled[tank.LevelID]
	fault := (levelExpected && level == nil) ||
		(valve && (!writable[tank.ValveID] || valveFB == nil)) ||
		(device && (!writable[tank.DeviceID] || deviceFB == nil))
	previous, known := c.faults[tank.TankID]
	// 初始未知等待启动/重载首轮采样宽限期；首次有效立即对账，关闭重启前未恢复记录。
	if (known && previous == fault) || (!known && fault && now-c.monitorSince < startupGraceSeconds) {
		return
	}
	ev := ControllerEvent{TankID: tank.TankID, HasTank: true, Fault: fault}
	if fault && levelMissingConfig {
		ev.Message = "自动模式需要液位传感器，当前未接入，请检查设备配置或切换手动模式。"
	}
	c.events = append(c.events, ev)
	c.faults[tank.TankID] = fault
}

func (c *TankController) Step(readings map[string]RuntimeReading, writable map[string]bool, nowMono float64) []WriteRequest {
	var requests []WriteRequest
	levels := make(map[int]*float64, 3)
	valveFB := make(map[int]*bool, 3)
	devFB := make(map[int]*bool, 3)

	for _, tid := range []int{1, 2, 3} {
		cfg, ok := c.settings[tid]
		if !ok {
			continue
		}
		tank := Tanks[tid]
		lvl := c.tankLevelOf(tid, readings, nowMono)
		vfb := c.feedbackOf(readings, tank, "valve", nowMono)
		dfb := c.feedbackOf(readings, tank, "device", nowMono)
		levels[tid] = lvl
		valveFB[tid] = vfb
		devFB[tid] = dfb

		c.observeTank(tank, writable, lvl, vfb, dfb, nowMono)
		c.stepValve(tid, tank, cfg, lvl, vfb, readings, writable, nowMono, &requests)
	}

	cfg1, has1 := c.settings[1]
	var lvl1 *float64
	low1 := 0.2
	if has1 {
		lvl1 = levels[1]
		low1 = cfg1.Low
	}

	for _, tid := range []int{1, 3} {
		if _, ok := c.settings[tid]; ok {
			c.stepPump(tid, Tanks[tid], devFB[tid], lvl1, low1, readings, writable, nowMono, &requests)
		}
	}
	if _, ok := c.settings[2]; ok {
		c.stepPurifier(Tanks[2], devFB[2], valveFB[3], readings, writable, nowMono, &requests)
	}
	return requests
}

func (c *TankController) Intents() map[string]any {
	out := make(map[string]any, len(c.outputs))
	for k, st := range c.outputs {
		if st.manual == nil {
			out[k] = nil
		} else {
			out[k] = *st.manual
		}
	}
	return out
}

func (c *TankController) TakeEvents() []ControllerEvent {
	ev := c.events
	c.events = nil
	return ev
}
