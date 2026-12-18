package dual

import (
	"errors"
	"math"
	"time"
)

// ============================================================================
// 双棚养生系统核心控制状态机（高温三阶段两位控温+独立雾化、低温往复移动喷淋）
// ============================================================================

type StageSpec struct {
	Name            string  `json:"name"`
	DurationSeconds float64 `json:"duration_seconds"`
}

type AtomizerTiming struct {
	RunMinutes  int `json:"runMinutes"`
	StopMinutes int `json:"stopMinutes"`
}

type FrontRecipe struct {
	Kind     string `json:"kind"`
	Humidity *struct {
		Lower float64  `json:"lower"`
		Upper *float64 `json:"upper,omitempty"`
	} `json:"humidity,omitempty"`
	Thermal *struct {
		MaximumTemperature       float64 `json:"maximum_temperature"`
		TargetCoolingTemperature float64 `json:"target_cooling_temperature"`
	} `json:"thermal,omitempty"`
	Atomizers map[string]AtomizerTiming `json:"atomizers,omitempty"`
	Stages    []StageSpec               `json:"stages"`
}

type RearMotionParams struct {
	Frequency        float64  `json:"frequency"`
	SlowFrequency    *float64 `json:"slow_frequency,omitempty"`
	DwellSeconds     float64  `json:"dwell_seconds"`
	MaxTravelSeconds *float64 `json:"max_travel_seconds,omitempty"`
	BallValveOpen    bool     `json:"ball_valve_open,omitempty"`
	InitialDirection string   `json:"initial_direction,omitempty"`
}

type RearRecipe struct {
	Kind   string           `json:"kind"`
	Stages []StageSpec      `json:"stages"`
	Motion RearMotionParams `json:"motion"`
}

type ThermalState struct {
	Stage             int     `json:"stage"`
	Elapsed           float64 `json:"elapsed"`
	Duration          float64 `json:"duration"`
	Temperature       float64 `json:"temperature"`
	TargetTemperature float64 `json:"target_temperature"`
}

type CuringTask struct {
	ID                 string         `json:"id"`
	BeamID             *string        `json:"beam_id"`
	Shed               string         `json:"shed"`
	TrolleyNumber      *int           `json:"trolley_number"`
	Status             string         `json:"status"`
	StartedAt          string         `json:"started_at"`
	FinishedAt         *string        `json:"finished_at"`
	ExpectedFinishedAt string         `json:"expected_finished_at"`
	StageIndex         int            `json:"stage_index"`
	StageElapsed       float64        `json:"stage_elapsed"`
	Elapsed            float64        `json:"elapsed"`
	Recoveries         int            `json:"recoveries"`
	Simulation         bool           `json:"simulation"`
	Recipe             map[string]any `json:"recipe"`
	ThermalState       *ThermalState  `json:"thermal_state,omitempty"`
}

type ManualCycleState struct {
	RunMinutes  int     `json:"run_minutes"`
	StopMinutes int     `json:"stop_minutes"`
	Phase       string  `json:"phase"`
	Deadline    float64 `json:"deadline"`
}

type TaskSummary struct {
	Status       string  `json:"status"`
	Elapsed      float64 `json:"elapsed"`
	TotalSeconds float64 `json:"total_seconds"`
	StartedAt    string  `json:"started_at"`
	FinishedAt   string  `json:"finished_at"`
	FaultMessage *string `json:"fault_message"`
}

type MotionDetail struct {
	Phase            string   `json:"phase"`
	Direction        string   `json:"direction"`
	Frequency        float64  `json:"frequency"`
	PassElapsed      float64  `json:"pass_elapsed"`
	MaxTravelSeconds *float64 `json:"max_travel_seconds"`
	DwellSeconds     float64  `json:"dwell_seconds"`
	DwellRemaining   float64  `json:"dwell_remaining"`
}

type RearTrackMemory struct {
	LastDirection string `json:"last_direction,omitempty"` // "backward" (+Hz) | "forward" (-Hz)
	NextDirection string `json:"next_direction,omitempty"` // "backward" | "forward"
	Zone          string `json:"zone,omitempty"`           // "front_overtravel" | "between" | "rear_overtravel" | "unknown"
	UpdatedAt     string `json:"updated_at,omitempty"`
}

type ShedState struct {
	BeamID           *string                     `json:"beam_id"`
	EnteredAt        *string                     `json:"entered_at"`
	TrolleyNumber    *int                        `json:"trolley_number"`
	Mode             string                      `json:"mode"`
	ManualDevices    map[string]bool             `json:"manual_devices"`
	ManualFrequency  *float64                    `json:"manual_frequency,omitempty"`
	MotionPhase      *string                     `json:"motion_phase,omitempty"`
	MotionDetail     *MotionDetail               `json:"motion_detail,omitempty"`
	TrackMemory      *RearTrackMemory            `json:"track_memory,omitempty"`
	Cycles           map[string]ManualCycleState `json:"cycles,omitempty"`
	Shutdown         map[string]string           `json:"shutdown"`
	Recovery         *string                     `json:"recovery"`
	Fault            *string                     `json:"fault"`
	FaultMessage     *string                     `json:"fault_message"`
	LastDisplayCycle map[string]any              `json:"last_display_cycle,omitempty"`
	LastTaskSummary  *TaskSummary                `json:"last_task_summary"`
	Task             *CuringTask                 `json:"task"`
}

type EmergencyItem struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

type EmergencyState struct {
	Active      bool                     `json:"active"`
	Status      string                   `json:"status"`
	RequestedAt *string                  `json:"requested_at"`
	Items       map[string]EmergencyItem `json:"items"`
}

func ValidateFrontRecipe(raw map[string]any) (*FrontRecipe, float64, error) {
	kind, _ := raw["kind"].(string)
	if kind != "front_curing" {
		return nil, 0, errors.New("高温棚工艺配方类型不正确。")
	}
	var rec FrontRecipe
	b, _ := jsonMarshal(raw)
	if err := jsonUnmarshal(b, &rec); err != nil {
		return nil, 0, errors.New("高温棚工艺参数格式无效。")
	}
	if rec.Thermal == nil || !(0 <= rec.Thermal.TargetCoolingTemperature && rec.Thermal.TargetCoolingTemperature < rec.Thermal.MaximumTemperature && rec.Thermal.MaximumTemperature <= 120) {
		return nil, 0, errors.New("温度参数须满足：0 ≤ 目标降温温度 < 最高控制温度。")
	}
	if rec.Humidity == nil || rec.Humidity.Lower < 0 || rec.Humidity.Lower > 100 {
		return nil, 0, errors.New("湿度目标须在 0–100%RH 之间。")
	}
	expectedNames := []string{"heating", "holding", "cooling"}
	if len(rec.Stages) != 3 {
		return nil, 0, errors.New("高温棚须包含升温、恒温、降温三个阶段。")
	}
	var totalSec float64
	for i, st := range rec.Stages {
		if st.Name != expectedNames[i] || st.DurationSeconds <= 0 || st.DurationSeconds > 3600000 {
			return nil, 0, errors.New("高温棚各阶段时长须大于 0 且不超过上限。")
		}
		totalSec += st.DurationSeconds
	}
	for _, k := range []string{"a", "b"} {
		tm, ok := rec.Atomizers[k]
		if !ok || tm.RunMinutes <= 0 || tm.StopMinutes <= 0 {
			return nil, 0, errors.New("请填写有效的 A/B 侧雾化器运行与间歇分钟数。")
		}
	}
	return &rec, totalSec, nil
}

func ValidateRearRecipe(raw map[string]any) (*RearRecipe, float64, error) {
	kind, _ := raw["kind"].(string)
	if kind != "rear_spray" {
		return nil, 0, errors.New("低温棚工艺配方类型不正确。")
	}
	var rec RearRecipe
	b, _ := jsonMarshal(raw)
	if err := jsonUnmarshal(b, &rec); err != nil {
		return nil, 0, errors.New("低温棚工艺参数格式无效。")
	}
	if len(rec.Stages) != 1 || rec.Stages[0].Name != "spraying" || rec.Stages[0].DurationSeconds <= 0 || rec.Stages[0].DurationSeconds > 3600000 {
		return nil, 0, errors.New("低温棚喷淋总时长无效。")
	}
	if rec.Motion.Frequency <= 0 || rec.Motion.Frequency > 400 {
		return nil, 0, errors.New("行走频率须在 0–400Hz 之间。")
	}
	if rec.Motion.DwellSeconds <= 0 || rec.Motion.DwellSeconds > 3600000 {
		return nil, 0, errors.New("单程间歇停留时间须大于 0。")
	}
	if rec.Motion.MaxTravelSeconds != nil && (*rec.Motion.MaxTravelSeconds < 5 || *rec.Motion.MaxTravelSeconds > 7200) {
		return nil, 0, errors.New("单程超时保护须在 5–7200 秒之间。")
	}
	if rec.Motion.InitialDirection != "" && rec.Motion.InitialDirection != "backward" && rec.Motion.InitialDirection != "forward" {
		return nil, 0, errors.New("初始行走方向参数无效。")
	}
	return &rec, rec.Stages[0].DurationSeconds, nil
}

// sampleConfirmation 跟踪连续采样防抖确认
type sampleConfirmation struct {
	hasTarget  bool
	targetVal  float64
	sinceMono  float64
	lastSample float64
}

func (c *sampleConfirmation) reset() {
	c.hasTarget = false
}

func (c *sampleConfirmation) ready(target *float64, sampleMono, confirmSec float64) bool {
	if target == nil {
		c.hasTarget = false
		return false
	}
	if sampleMono == c.lastSample {
		return false
	}
	c.lastSample = sampleMono
	if !c.hasTarget || *target != c.targetVal {
		c.hasTarget = true
		c.targetVal = *target
		c.sinceMono = sampleMono
	}
	return (sampleMono - c.sinceMono) >= confirmSec
}

// FrontAutoEngine 高温前棚自动控制算法
type FrontAutoEngine struct {
	taskID                string
	stageIdx              int
	valveConfirm          sampleConfirmation
	humidConfirm          sampleConfirmation
	continuousHumidifying *bool
	timedPausePending     map[string]bool
	lastChange            map[string]float64
	valvePendingTarget    *float64
	valvePendingIssued    float64
}

func NewFrontAutoEngine() *FrontAutoEngine {
	return &FrontAutoEngine{
		stageIdx:          -1,
		timedPausePending: make(map[string]bool),
		lastChange:        make(map[string]float64),
	}
}

func (e *FrontAutoEngine) ClearValvePending() {
	e.valvePendingTarget = nil
	e.valvePendingIssued = 0
}

func (e *FrontAutoEngine) NoteOutputApplied(output string, val any, mono float64) {
	if output == "front.valve" {
		if f, ok := asFloat(val); ok {
			e.valvePendingTarget = &f
			e.valvePendingIssued = mono
		}
		return
	}
	e.lastChange[output] = mono
	if b, ok := val.(bool); ok && !b {
		delete(e.timedPausePending, output)
	}
}

func (e *FrontAutoEngine) Step(task *CuringTask, rec *FrontRecipe, outputs map[string]any, tempVal, tempMono, humVal, humMono *float64, valveOpening, valveMono *float64, manualDevs map[string]bool, sprayEnabled bool, mono float64) map[string]any {
	desired := make(map[string]any)
	if task == nil || rec == nil {
		return desired
	}
	if task.ID != e.taskID {
		e.taskID = task.ID
		e.stageIdx = -1
		e.valveConfirm.reset()
		e.humidConfirm.reset()
		e.continuousHumidifying = nil
		e.timedPausePending = make(map[string]bool)
		e.valvePendingTarget = nil
	}

	// 1. 温度给定与球阀两位控制（1℃ 回差、10s 确认、30s 保持、超温立即关阀）
	if rec.Thermal != nil && tempVal != nil && tempMono != nil && task.StageIndex >= 0 && task.StageIndex < len(rec.Stages) {
		dur := rec.Stages[task.StageIndex].DurationSeconds
		maxT := rec.Thermal.MaximumTemperature
		coolT := rec.Thermal.TargetCoolingTemperature
		targetT := maxT
		if task.StageIndex >= 2 {
			prog := 1.0
			if dur > 0 {
				prog = math.Min(1.0, math.Max(0.0, task.StageElapsed/dur))
			}
			targetT = maxT - (maxT-coolT)*prog
		}
		task.ThermalState = &ThermalState{
			Stage:             task.StageIndex,
			Elapsed:           task.StageElapsed,
			Duration:          dur,
			Temperature:       *tempVal,
			TargetTemperature: math.Round(targetT*100.0) / 100.0,
		}

		if !manualDevs["front.valve"] && valveOpening != nil && valveMono != nil {
			if e.stageIdx != task.StageIndex {
				e.stageIdx = task.StageIndex
				e.valveConfirm.reset()
			}
			curOpen := *valveOpening
			if e.valvePendingTarget != nil {
				if *valveMono > e.valvePendingIssued && math.Abs(curOpen-*e.valvePendingTarget) <= 1.0 {
					e.valvePendingTarget = nil
					e.lastChange["front.valve"] = mono
				} else if *tempVal >= maxT && *e.valvePendingTarget != 0 {
					e.valveConfirm.reset()
					desired["front.valve"] = 0.0
				}
			} else if *tempVal >= maxT {
				e.valveConfirm.reset()
				if curOpen > 1.0 {
					desired["front.valve"] = 0.0
				}
			} else {
				var reqOpen *float64
				if curOpen > 1.0 && *tempVal >= targetT {
					z := 0.0
					reqOpen = &z
				} else if curOpen < 99.0 && *tempVal <= targetT-1.0 {
					full := 100.0
					reqOpen = &full
				}
				lastChg, hasChg := e.lastChange["front.valve"]
				if e.valveConfirm.ready(reqOpen, *tempMono, 10.0) && (!hasChg || mono-lastChg >= 30.0) && reqOpen != nil {
					desired["front.valve"] = *reqOpen
				}
			}
		}
	}

	// 2. 雾化器 A/B 与可选喷淋电磁阀湿度+定时控制（已达湿后的定时喷关循环在传感器全断连降级期继续运行）
	if rec.Humidity != nil && ((humVal != nil && humMono != nil) || (e.continuousHumidifying != nil && !*e.continuousHumidifying)) {
		activeHum := []string{"front.atomizer1", "front.atomizer2"}
		if _, hasSpray := rec.Atomizers["spray"]; hasSpray && sprayEnabled {
			activeHum = append(activeHum, "front.spray")
		}
		var autoHum []string
		for _, id := range activeHum {
			if !manualDevs[id] {
				autoHum = append(autoHum, id)
			}
		}
		if len(autoHum) > 0 {
			if humVal != nil && humMono != nil {
				stopAt := rec.Humidity.Lower
				if rec.Humidity.Upper != nil {
					stopAt = *rec.Humidity.Upper
				}
				startBelow := math.Max(0, stopAt-2.0)
				if rec.Humidity.Upper != nil {
					startBelow = rec.Humidity.Lower
				}

				if e.continuousHumidifying == nil {
					ch := *humVal < stopAt
					e.continuousHumidifying = &ch
					if !ch {
						for _, o := range autoHum {
							if asBool(outputs[o]) {
								e.timedPausePending[o] = true
							} else {
								e.lastChange[o] = mono
							}
						}
					}
				} else {
					var req *float64
					if *e.continuousHumidifying && *humVal >= stopAt {
						z := 0.0
						req = &z
					} else if !*e.continuousHumidifying && *humVal < startBelow {
						one := 1.0
						req = &one
					}
					if e.humidConfirm.ready(req, *humMono, 10.0) && req != nil {
						nextCont := *req > 0.5
						e.continuousHumidifying = &nextCont
						if !nextCont {
							for _, o := range autoHum {
								if asBool(outputs[o]) {
									e.timedPausePending[o] = true
								} else {
									e.lastChange[o] = mono
								}
							}
						} else {
							e.timedPausePending = make(map[string]bool)
						}
					}
				}
			}

			if e.continuousHumidifying != nil && *e.continuousHumidifying {
				for _, o := range autoHum {
					if !asBool(outputs[o]) {
						desired[o] = true
					}
				}
			} else {
				timingKeys := map[string]string{"front.atomizer1": "a", "front.atomizer2": "b", "front.spray": "spray"}
				for _, o := range autoHum {
					tm, ok := rec.Atomizers[timingKeys[o]]
					if !ok {
						tm = AtomizerTiming{RunMinutes: 5, StopMinutes: 5}
					}
					lastChg, hasChg := e.lastChange[o]
					if asBool(outputs[o]) {
						if e.timedPausePending[o] || !hasChg || (mono-lastChg >= float64(tm.RunMinutes*60)) {
							desired[o] = false
						}
					} else {
						delete(e.timedPausePending, o)
						if !hasChg || (mono-lastChg >= float64(tm.StopMinutes*60)) {
							desired[o] = true
						}
					}
				}
			}
		}
	}
	return desired
}

// RearMotionEngine 低温后棚门架往复移动喷淋引擎
type RearMotionEngine struct {
	direction         int // +1 向后(+Hz -> rear.right.stop), -1 向前(-Hz -> rear.left.slow)
	params            RearMotionParams
	phase             string // "travel" | "stopping" | "dwell"
	appliedFreq       float64
	appliedSpray      bool
	dwellUntil        float64
	seenOrigin        bool
	leftOrigin        bool
	clearSince        *float64
	originActiveSince *float64
	travelStartedAt   float64
}

func rearDirString(dir int) string {
	if dir < 0 {
		return "forward"
	}
	return "backward"
}

// ResolveRearInitialDirection 综合实时限位、显式选择方向与上次方向/越位区记录决定起步方向（+1 向后 / -1 向前）。
func ResolveRearInitialDirection(requested string, frontTriggered, rearTriggered bool, memory *RearTrackMemory) int {
	if rearTriggered && !frontTriggered {
		return -1
	}
	if frontTriggered && !rearTriggered {
		return 1
	}
	if requested == "forward" {
		return -1
	}
	if requested == "backward" {
		return 1
	}
	if memory != nil {
		if memory.NextDirection == "forward" {
			return -1
		}
		if memory.NextDirection == "backward" {
			return 1
		}
		if memory.Zone == "rear_overtravel" {
			return -1
		}
		if memory.Zone == "front_overtravel" {
			return 1
		}
		if memory.LastDirection == "forward" {
			return -1
		}
	}
	return 1
}

func NewRearMotionEngine(params RearMotionParams, frontTriggered, rearTriggered bool, memory *RearTrackMemory, mono float64) *RearMotionEngine {
	dir := ResolveRearInitialDirection(params.InitialDirection, frontTriggered, rearTriggered, memory)
	eng := &RearMotionEngine{
		direction: dir,
		params:    params,
		phase:     "travel",
	}
	eng.resetLeg(frontTriggered, rearTriggered, mono)
	return eng
}

func (m *RearMotionEngine) resetLeg(frontTriggered, rearTriggered bool, mono float64) {
	originActive := frontTriggered
	if m.direction < 0 {
		originActive = rearTriggered
	}
	m.seenOrigin = originActive
	m.leftOrigin = false
	m.clearSince = nil
	if originActive {
		cp := mono
		m.originActiveSince = &cp
	} else {
		m.originActiveSince = nil
	}
	m.travelStartedAt = mono
}

func (m *RearMotionEngine) NoteApplied(freq float64, spray bool) {
	m.appliedFreq = freq
	m.appliedSpray = spray
}

func (m *RearMotionEngine) Detail(mono float64, manualFreq *float64) MotionDetail {
	dirStr := "backward"
	if m.direction < 0 {
		dirStr = "forward"
	}
	freq := 0.0
	passEl := 0.0
	if m.phase == "travel" {
		freq = m.params.Frequency
		if manualFreq != nil && *manualFreq > 0 {
			freq = *manualFreq
		}
		passEl = math.Max(0, math.Round((mono-m.travelStartedAt)*10.0)/10.0)
	}
	dwellRem := 0.0
	if m.phase == "dwell" && m.dwellUntil > mono {
		dwellRem = math.Round((m.dwellUntil-mono)*10.0) / 10.0
	}
	return MotionDetail{
		Phase:            m.phase,
		Direction:        dirStr,
		Frequency:        freq,
		PassElapsed:      passEl,
		MaxTravelSeconds: m.params.MaxTravelSeconds,
		DwellSeconds:     m.params.DwellSeconds,
		DwellRemaining:   dwellRem,
	}
}

// CheckTravelTimeout 允许在限位通信短暂抖动期仍强制检查单程行走超时。
func (m *RearMotionEngine) CheckTravelTimeout(mono float64) error {
	if m.phase == "travel" && m.params.MaxTravelSeconds != nil && (mono-m.travelStartedAt) > *m.params.MaxTravelSeconds {
		return errors.New("门架单程行走超时未触发行程开关，触发移动喷淋停机流程。")
	}
	return nil
}

func (m *RearMotionEngine) Step(frontTriggered, rearTriggered bool, mono float64, manualFreq *float64, stoppedConfirmed bool) (targetFreq float64, targetSpray bool, err error) {
	if frontTriggered && rearTriggered {
		return 0, false, errors.New("前后行程开关同时触发，触发移动喷淋停机流程。")
	}
	if m.phase == "stopping" {
		if m.appliedFreq != 0 || m.appliedSpray || !stoppedConfirmed {
			return 0, false, nil
		}
		m.dwellUntil = mono + m.params.DwellSeconds
		m.phase = "dwell"
	}
	if m.phase == "dwell" {
		if mono < m.dwellUntil || !stoppedConfirmed {
			return 0, false, nil
		}
		m.direction *= -1
		m.resetLeg(frontTriggered, rearTriggered, mono)
		m.phase = "travel"
	}

	destActive := rearTriggered
	originActive := frontTriggered
	if m.direction < 0 {
		destActive = frontTriggered
		originActive = rearTriggered
	}

	if destActive {
		m.phase = "stopping"
		return 0, false, nil
	}
	if originActive {
		m.clearSince = nil
		if m.leftOrigin {
			return 0, false, errors.New("行程开关信号异常，触发移动喷淋停机流程。")
		}
		m.seenOrigin = true
		if m.originActiveSince == nil {
			cp := mono
			m.originActiveSince = &cp
		} else if mono-*m.originActiveSince >= 15.0 {
			return 0, false, errors.New("门架未离开起点行程开关，触发移动喷淋停机流程。")
		}
	} else {
		m.originActiveSince = nil
		if m.seenOrigin && !m.leftOrigin {
			if m.clearSince == nil {
				cp := mono
				m.clearSince = &cp
			} else if mono-*m.clearSince >= 2.0 {
				m.leftOrigin = true
			}
		}
	}

	if m.params.MaxTravelSeconds != nil && (mono-m.travelStartedAt) > *m.params.MaxTravelSeconds {
		return 0, false, errors.New("门架单程行走超时未触发行程开关，触发移动喷淋停机流程。")
	}
	freq := m.params.Frequency
	if manualFreq != nil && *manualFreq > 0 {
		freq = *manualFreq
	}
	return float64(m.direction) * freq, true, nil
}

func asFloat(v any) (float64, bool) {
	switch val := v.(type) {
	case float64:
		return val, !math.IsNaN(val) && !math.IsInf(val, 0)
	case int:
		return float64(val), true
	default:
		return 0, false
	}
}

func asBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func parseTimeFlexible(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}
