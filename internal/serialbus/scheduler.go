package serialbus

import (
	"math"
	"sync"
)

const (
	FastInterval            = 0.4
	NormalInterval          = 1.0
	SlowCheckInterval       = 1.0
	DenseBusFastInterval    = 0.8
	GantryDenseNormal       = 3.5
	MotionLimitInterval     = 0.15
	ReverifyDelay           = 0.0
	OfflineThreshold        = 3
	OfflineBackoff          = 5.0
	CoreOfflineBackoff      = 1.0
	DeepOfflineBackoff      = 20.0
	BackoffGap              = 1.2
	BackoffThreshold        = 3
	DeepBackoffThreshold    = 10
	BackoffDoubleProbeEvery = 6
	DefaultStaleAfter       = 10.0
)

func IsSlowMCU(kind, protocol string) bool {
	return protocol == "zxq_valve_rtu" || protocol == "wide_lcd_flow_rtu" || kind == "valve" || kind == "flow"
}

type PollTier string

const (
	TierFast   PollTier = "fast"
	TierNormal PollTier = "normal"
	TierSlow   PollTier = "slow"
)

func ClassifyTier(kind, protocol string) PollTier {
	switch kind {
	case "relay", "vfd":
		return TierFast
	case "display":
		return TierSlow
	}
	switch protocol {
	case "pqw_8do_rtu", "pinquan_8do", "zhongsheng_4di4do_rtu", "zhongsheng_8di8do_rtu", "yufeng_yf810_rtu":
		return TierFast
	case "onbon_bx6_serial", "zhongliang_font_serial", "zhongliang_float_rtu":
		return TierSlow
	}
	return TierNormal
}

func baseIntervalForTier(t PollTier) float64 {
	switch t {
	case TierFast:
		return FastInterval
	case TierSlow:
		return SlowCheckInterval
	default:
		return NormalInterval
	}
}

// DeviceReading 统一描述单个设备的采样快照。
type DeviceReading struct {
	Quality           string         `json:"quality"`
	Values            map[string]any `json:"values"`
	Feedback          any            `json:"feedback"`
	FeedbackConfirmed bool           `json:"feedback_confirmed"`
	FeedbackScope     string         `json:"feedback_scope,omitempty"`
	Commanded         map[string]any `json:"commanded,omitempty"`
	SampleMono        float64        `json:"sample_mono,omitempty"`
	SampledAt         string         `json:"sampled_at,omitempty"`
	Error             string         `json:"error,omitempty"`
}

func (r DeviceReading) Clone() DeviceReading {
	cp := r
	if r.Values != nil {
		cp.Values = make(map[string]any, len(r.Values))
		for k, v := range r.Values {
			cp.Values[k] = v
		}
	}
	if r.Commanded != nil {
		cp.Commanded = make(map[string]any, len(r.Commanded))
		for k, v := range r.Commanded {
			cp.Commanded[k] = v
		}
	}
	return cp
}

type PollDeviceMeta struct {
	ID          string
	Kind        string
	Protocol    string
	LimitSwitch bool // 走车态 0.15s 高频采样的行程开关站
	Core        bool // 走车核心联锁站（变频器、喷淋阀继电器等，退避上限 <= 1.0s）
}

type pollSlot struct {
	nextDue       float64
	failures      int
	forceReverify bool
	lastGood      *DeviceReading
	lastGoodMono  float64
	isCore        bool
	isLimitSwitch bool
}

type candidateItem struct {
	nextDue float64
	idx     int
	id      string
}

// TieredPollPlanner 实现跨产品统一的 RS-485 三档单步穿插轮询调度器：
// - 连续 3 次失败才判离线（第 1、2 次超时保留 lastGood 并 0s 延迟紧接复核不穿插他站）
// - 慢速单片机（zxq_valve_rtu / wide_lcd_flow_rtu）退避 3–9 次期间每次探活自动双探清缓冲
// - 单串口 >=8 站自动放宽基础周期（非走车快档 >=0.8s，走车常规档 3.5s）
// - 提供 HasOnlineReverifyPending() 支持在线站紧接复核期普通自动写避让（冷态/离线死站不阻塞）
// - 支持走车态 1:1 零空睡穿插调度（0.15s 限位站 ↔ 其他站）及核心站 <=1.0s 快速重探
type TieredPollPlanner struct {
	mu                 sync.Mutex
	graceFirstFailure  bool
	fastInterval       float64
	normalInterval     float64
	slots              map[string]*pollSlot
	fastStreak         int
	onlineSinceBackoff int
	nextBackoffAt      float64
	motionActive       bool
	lastMotionWasLimit bool
	lastOtherWasCore   bool
	busStationCount    int
}

func NewTieredPollPlanner(graceOnFirstFailure bool) *TieredPollPlanner {
	return &TieredPollPlanner{
		graceFirstFailure: graceOnFirstFailure,
		fastInterval:      FastInterval,
		normalInterval:    NormalInterval,
		slots:             make(map[string]*pollSlot),
		nextBackoffAt:     math.Inf(-1),
	}
}

func (p *TieredPollPlanner) SetIntervals(fast, normal float64) {
	p.mu.Lock()
	if fast > 0 {
		p.fastInterval = fast
	}
	if normal > 0 {
		p.normalInterval = normal
	}
	p.mu.Unlock()
}

func (p *TieredPollPlanner) isReverifyingLocked(slot *pollSlot) bool {
	if slot == nil {
		return false
	}
	if slot.forceReverify {
		return true
	}
	if !p.graceFirstFailure {
		return false
	}
	if slot.lastGood != nil {
		return slot.failures >= 1 && slot.failures < BackoffThreshold
	}
	return slot.failures == 1
}

// SetMotionActive 切换低温棚走车高频 1:1 穿插调度模式。
func (p *TieredPollPlanner) SetMotionActive(active bool) {
	p.mu.Lock()
	p.motionActive = active
	if !active {
		p.lastMotionWasLimit = false
		p.lastOtherWasCore = false
	}
	p.mu.Unlock()
}

// HasOnlineReverifyPending 判断是否存在原本在线的站点正处于第 1 或第 2 次失败的紧接复核期。
// 冷态未上线死站（lastGood == nil）或已离线死站（failures >= 3）绝不返回 true，防止阻塞自动写指令。
func (p *TieredPollPlanner) HasOnlineReverifyPending() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, slot := range p.slots {
		if slot.lastGood != nil && slot.failures >= 1 && slot.failures < OfflineThreshold && p.isReverifyingLocked(slot) {
			return true
		}
	}
	return false
}

func pickEarliest(cands []candidateItem) candidateItem {
	best := cands[0]
	for _, c := range cands[1:] {
		if c.nextDue < best.nextDue || (c.nextDue == best.nextDue && c.idx < best.idx) {
			best = c
		}
	}
	return best
}

// NextDueDevice 每次仅选出 1 台当前最应执行的设备；无到期设备时返回 ("", waitSeconds)。
func (p *TieredPollPlanner) NextDueDevice(devices []PollDeviceMeta, now float64) (string, float64) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(devices) == 0 {
		return "", 0.1
	}

	p.busStationCount = len(devices)
	activeIDs := make(map[string]bool, len(devices))
	for _, d := range devices {
		activeIDs[d.ID] = true
		slot, ok := p.slots[d.ID]
		if !ok {
			slot = &pollSlot{nextDue: math.Inf(-1)}
			p.slots[d.ID] = slot
		}
		slot.isCore = d.Core
		slot.isLimitSwitch = d.LimitSwitch
	}
	for id := range p.slots {
		if !activeIDs[id] {
			delete(p.slots, id)
		}
	}

	if p.motionActive {
		return p.nextDueMotionLocked(devices, now)
	}

	var reverifyDue, backoffDue, fastDue, normalDue, slowDue []candidateItem
	earliest := math.Inf(1)

	for idx, d := range devices {
		slot := p.slots[d.ID]
		if slot.nextDue > now {
			if wait := slot.nextDue - now; wait < earliest {
				earliest = wait
			}
			continue
		}
		item := candidateItem{nextDue: slot.nextDue, idx: idx, id: d.ID}
		if p.isReverifyingLocked(slot) {
			reverifyDue = append(reverifyDue, item)
			continue
		}
		if slot.failures >= BackoffThreshold {
			if now >= p.nextBackoffAt {
				backoffDue = append(backoffDue, item)
			} else if wait := p.nextBackoffAt - now; wait < earliest {
				earliest = wait
			}
			continue
		}
		switch ClassifyTier(d.Kind, d.Protocol) {
		case TierFast:
			fastDue = append(fastDue, item)
		case TierSlow:
			slowDue = append(slowDue, item)
		default:
			normalDue = append(normalDue, item)
		}
	}

	if len(reverifyDue) > 0 {
		return pickEarliest(reverifyDue).id, 0
	}
	if len(slowDue) > 0 {
		best := pickEarliest(slowDue)
		if (len(fastDue) == 0 && len(normalDue) == 0) || (now-best.nextDue >= 0.5) {
			p.fastStreak = 0
			p.onlineSinceBackoff++
			return best.id, 0
		}
	}
	if len(backoffDue) > 0 {
		best := pickEarliest(backoffDue)
		if (len(fastDue) == 0 && len(normalDue) == 0) || (p.onlineSinceBackoff >= 3 && now-best.nextDue >= 0.5) {
			p.fastStreak = 0
			p.onlineSinceBackoff = 0
			return best.id, 0
		}
	}
	if len(fastDue) > 0 && len(normalDue) > 0 {
		bestNormal := pickEarliest(normalDue)
		if p.fastStreak >= 1 && now-bestNormal.nextDue >= 0.4 {
			p.fastStreak = 0
			p.onlineSinceBackoff++
			return bestNormal.id, 0
		}
	}
	if len(fastDue) > 0 {
		p.fastStreak++
		p.onlineSinceBackoff++
		return pickEarliest(fastDue).id, 0
	}
	if len(normalDue) > 0 {
		p.fastStreak = 0
		p.onlineSinceBackoff++
		return pickEarliest(normalDue).id, 0
	}
	if len(slowDue) > 0 {
		p.fastStreak = 0
		p.onlineSinceBackoff++
		return pickEarliest(slowDue).id, 0
	}
	if len(backoffDue) > 0 {
		p.fastStreak = 0
		p.onlineSinceBackoff = 0
		return pickEarliest(backoffDue).id, 0
	}

	if math.IsInf(earliest, 1) {
		return "", 0.05
	}
	wait := math.Max(0.005, math.Min(earliest, 0.05))
	return "", wait
}

// nextDueMotionLocked 走车期间 1:1 零空睡穿插调度：
// 1. 优先响应在线站紧接复核（reverifyDue）；
// 2. 限位站（0.15s）与 1 个其他站 1:1 穿插；
// 3. 其他站拍中，核心联锁站（变频器、喷淋阀继电器）与常规传感器公平交替；
// 4. 若某侧暂未到期而另一侧已有到期站，直接派发不空睡。
func (p *TieredPollPlanner) nextDueMotionLocked(devices []PollDeviceMeta, now float64) (string, float64) {
	var reverifyDue, limitDue, coreDue, regularDue, backoffDue []candidateItem
	earliest := math.Inf(1)

	for idx, d := range devices {
		slot := p.slots[d.ID]
		if slot.nextDue > now {
			if wait := slot.nextDue - now; wait < earliest {
				earliest = wait
			}
			continue
		}
		item := candidateItem{nextDue: slot.nextDue, idx: idx, id: d.ID}
		if p.isReverifyingLocked(slot) {
			reverifyDue = append(reverifyDue, item)
			continue
		}
		if slot.failures >= BackoffThreshold {
			if d.Core || d.LimitSwitch {
				// 核心站和限位站退避 <=1.0s 到期即直接重探，不受全局 BackoffGap 节流
				if d.LimitSwitch {
					limitDue = append(limitDue, item)
				} else {
					coreDue = append(coreDue, item)
				}
			} else if now >= p.nextBackoffAt {
				backoffDue = append(backoffDue, item)
			} else if wait := p.nextBackoffAt - now; wait < earliest {
				earliest = wait
			}
			continue
		}
		if d.LimitSwitch {
			limitDue = append(limitDue, item)
		} else if d.Core {
			coreDue = append(coreDue, item)
		} else {
			regularDue = append(regularDue, item)
		}
	}

	if len(reverifyDue) > 0 {
		return pickEarliest(reverifyDue).id, 0
	}

	pickOther := func() (string, bool) {
		if len(coreDue) > 0 && len(regularDue) > 0 {
			if p.lastOtherWasCore {
				p.lastOtherWasCore = false
				return pickEarliest(regularDue).id, true
			}
			p.lastOtherWasCore = true
			return pickEarliest(coreDue).id, true
		}
		if len(coreDue) > 0 {
			p.lastOtherWasCore = true
			return pickEarliest(coreDue).id, true
		}
		if len(regularDue) > 0 {
			p.lastOtherWasCore = false
			return pickEarliest(regularDue).id, true
		}
		if len(backoffDue) > 0 {
			p.lastOtherWasCore = false
			return pickEarliest(backoffDue).id, true
		}
		return "", false
	}

	if p.lastMotionWasLimit {
		if id, ok := pickOther(); ok {
			p.lastMotionWasLimit = false
			return id, 0
		}
		if len(limitDue) > 0 {
			p.lastMotionWasLimit = true
			return pickEarliest(limitDue).id, 0
		}
	} else {
		if len(limitDue) > 0 {
			p.lastMotionWasLimit = true
			return pickEarliest(limitDue).id, 0
		}
		if id, ok := pickOther(); ok {
			p.lastMotionWasLimit = false
			return id, 0
		}
	}

	if math.IsInf(earliest, 1) {
		return "", 0.02
	}
	wait := math.Max(0.005, math.Min(earliest, 0.02))
	return "", wait
}

// RecordOutcome 更新设备轮询状态：连续 3 次失败才判离线（第 1、2 次超时保留上次有效读数并 0s 延迟紧接复核）。
func (p *TieredPollPlanner) RecordOutcome(deviceID string, reading DeviceReading, err error, now float64, kind, protocol string, staleAfter float64, touchedWire bool) (DeviceReading, bool) {
	if staleAfter <= 0 {
		staleAfter = DefaultStaleAfter
	}
	tier := ClassifyTier(kind, protocol)

	p.mu.Lock()
	defer p.mu.Unlock()

	fastInt := p.fastInterval
	normalInt := p.normalInterval
	if p.busStationCount >= 8 {
		if !p.motionActive && fastInt < DenseBusFastInterval {
			fastInt = DenseBusFastInterval
		}
		if p.motionActive && normalInt < GantryDenseNormal {
			normalInt = GantryDenseNormal
		}
	}
	baseInterval := normalInt
	switch tier {
	case TierFast:
		baseInterval = fastInt
	case TierSlow:
		baseInterval = SlowCheckInterval
	}

	slot, ok := p.slots[deviceID]
	if !ok {
		slot = &pollSlot{}
		p.slots[deviceID] = slot
	}

	if err == nil && reading.Quality != "offline" {
		slot.failures = 0
		slot.forceReverify = false
		interval := baseInterval
		if p.motionActive {
			if slot.isLimitSwitch {
				interval = MotionLimitInterval
			} else if slot.isCore && interval > math.Max(0.5, fastInt) {
				interval = math.Max(0.5, fastInt)
			}
		}
		if touchedWire {
			slot.nextDue = now + interval
		} else {
			slot.nextDue = now + SlowCheckInterval
		}
		if reading.Quality == "good" {
			cp := reading.Clone()
			slot.lastGood = &cp
			slot.lastGoodMono = now
		} else if reading.Quality == "disabled" {
			slot.lastGood = nil
		}
		return reading, false
	}

	prevFailures := slot.failures
	wasForced := slot.forceReverify
	slot.forceReverify = false
	slot.failures++

	// 在线站第 1、2 次失败保留上次有效读数并 0s 延迟紧接复核
	if p.graceFirstFailure && slot.failures < OfflineThreshold && slot.lastGood != nil && now >= slot.lastGoodMono && (now-slot.lastGoodMono) <= staleAfter {
		slot.nextDue = now + ReverifyDelay
		return slot.lastGood.Clone(), true
	}

	slot.lastGood = nil
	if p.graceFirstFailure && slot.failures == 1 {
		// 冷态/启动首次无应答，0s 延迟立即紧接复核一次
		slot.nextDue = now + ReverifyDelay
		return reading, false
	}

	if slot.failures >= BackoffThreshold {
		// 走车态核心站/限位站退避上限 <= 1.0s，保障快速重探恢复
		if p.motionActive && (slot.isCore || slot.isLimitSwitch) {
			slot.nextDue = now + CoreOfflineBackoff
			return reading, false
		}
		slowMCU := IsSlowMCU(kind, protocol)
		shouldDoubleProbe := p.graceFirstFailure && !wasForced &&
			prevFailures >= BackoffThreshold && prevFailures < DeepBackoffThreshold &&
			(slowMCU || slot.failures%BackoffDoubleProbeEvery == 0)
		if shouldDoubleProbe {
			slot.forceReverify = true
			slot.nextDue = now + ReverifyDelay
		} else {
			backoff := OfflineBackoff
			if slot.failures >= DeepBackoffThreshold {
				backoff = DeepOfflineBackoff
			}
			slot.nextDue = now + backoff
			if prevFailures >= BackoffThreshold {
				if nextGlobal := now + BackoffGap; nextGlobal > p.nextBackoffAt {
					p.nextBackoffAt = nextGlobal
				}
			}
		}
	} else {
		slot.nextDue = now + math.Min(baseInterval, 0.5)
	}
	return reading, false
}
