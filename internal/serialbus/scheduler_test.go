package serialbus

import (
	"errors"
	"math"
	"testing"
)

func TestSchedulerThreeFailuresOfflineAndWriteYield(t *testing.T) {
	p := NewTieredPollPlanner(true)
	devs := []PollDeviceMeta{{ID: "front.valve", Kind: "valve", Protocol: "zxq_valve_rtu"}}
	p.NextDueDevice(devs, 10.0)

	good := DeviceReading{Quality: "good", Values: map[string]any{"opening": 50.0}}
	r, suppressed := p.RecordOutcome("front.valve", good, nil, 10.0, "valve", "zxq_valve_rtu", 10.0, true)
	if suppressed || r.Quality != "good" {
		t.Fatalf("expected good reading, got %+v suppressed=%v", r, suppressed)
	}
	if p.HasOnlineReverifyPending() {
		t.Fatalf("should not have reverify pending when online")
	}

	offline := DeviceReading{Quality: "offline"}
	// 第 1 次失败：保留 last_good，0s 零延迟紧接复核，触发写避让
	r1, sup1 := p.RecordOutcome("front.valve", offline, errors.New("timeout"), 11.0, "valve", "zxq_valve_rtu", 10.0, true)
	if !sup1 || r1.Quality != "good" || !p.HasOnlineReverifyPending() {
		t.Fatalf("1st failure should suppress offline & mark reverify pending: r=%+v sup=%v pending=%v", r1, sup1, p.HasOnlineReverifyPending())
	}
	if id, wait := p.NextDueDevice(devs, 11.0); id != "front.valve" || wait != 0 {
		t.Fatalf("1st failure should be immediately due (ReverifyDelay=0s), got id=%q wait=%v", id, wait)
	}

	// 第 2 次失败：仍保留 last_good，0s 零延迟紧接复核，仍触发写避让
	r2, sup2 := p.RecordOutcome("front.valve", offline, errors.New("timeout"), 11.2, "valve", "zxq_valve_rtu", 10.0, true)
	if !sup2 || r2.Quality != "good" || !p.HasOnlineReverifyPending() {
		t.Fatalf("2nd failure should still suppress offline & mark reverify pending: r=%+v sup=%v pending=%v", r2, sup2, p.HasOnlineReverifyPending())
	}

	// 第 3 次失败：正式离线，解除复核写避让（死站不阻塞总线）
	r3, sup3 := p.RecordOutcome("front.valve", offline, errors.New("timeout"), 11.4, "valve", "zxq_valve_rtu", 10.0, true)
	if sup3 || r3.Quality != "offline" || p.HasOnlineReverifyPending() {
		t.Fatalf("3rd failure must mark offline & clear reverify pending: r=%+v sup=%v pending=%v", r3, sup3, p.HasOnlineReverifyPending())
	}

	// 慢速单片机在 3–9 次退避探活失败后立即自动双探（forceReverify=true, nextDue=now）
	p.RecordOutcome("front.valve", offline, errors.New("timeout"), 17.0, "valve", "zxq_valve_rtu", 10.0, true)
	if id, wait := p.NextDueDevice(devs, 17.0); id != "front.valve" || wait != 0 {
		t.Fatalf("slow MCU backoff probe should immediately double-probe, got id=%q wait=%v", id, wait)
	}
}

func TestSchedulerMotionInterleaveAndCoreBackoffCap(t *testing.T) {
	p := NewTieredPollPlanner(true)
	p.SetMotionActive(true)
	devs := []PollDeviceMeta{
		{ID: "limit_relay", Kind: "relay", Protocol: "zhongsheng_4di4do_rtu", LimitSwitch: true},
		{ID: "rear.vfd1", Kind: "vfd", Protocol: "yufeng_yf810_rtu", Core: true},
		{ID: "front.sensor1", Kind: "temperature", Protocol: "reference_th_rtu"},
	}

	// 初始：限位 -> 核心 -> 限位 -> 常规 1:1 穿插
	id1, _ := p.NextDueDevice(devs, 1.0)
	if id1 != "limit_relay" {
		t.Fatalf("expected limit_relay first, got %q", id1)
	}
	p.RecordOutcome(id1, DeviceReading{Quality: "good"}, nil, 1.0, "relay", "zhongsheng_4di4do_rtu", 10.0, true)

	id2, _ := p.NextDueDevice(devs, 1.05)
	if id2 != "rear.vfd1" {
		t.Fatalf("expected core station rear.vfd1 after limit_relay, got %q", id2)
	}
	// 连续 3 次失败后，核心站退避上限 <= 1.0s
	p.RecordOutcome("rear.vfd1", DeviceReading{Quality: "offline"}, errors.New("timeout"), 1.05, "vfd", "yufeng_yf810_rtu", 10.0, true)
	p.RecordOutcome("rear.vfd1", DeviceReading{Quality: "offline"}, errors.New("timeout"), 1.20, "vfd", "yufeng_yf810_rtu", 10.0, true)
	p.RecordOutcome("rear.vfd1", DeviceReading{Quality: "offline"}, errors.New("timeout"), 1.35, "vfd", "yufeng_yf810_rtu", 10.0, true)

	nextDue := p.slots["rear.vfd1"].nextDue
	if math.Abs(nextDue-2.35) > 1e-6 {
		t.Fatalf("core station offline backoff should cap at 1.0s (2.35), got %.3f", nextDue)
	}

	// 在限位站未到 1.15s 时不空睡，直接派发常规传感器
	id3, wait3 := p.NextDueDevice(devs, 1.08)
	if id3 != "front.sensor1" || wait3 != 0 {
		t.Fatalf("expected zero-idle-sleep dispatch front.sensor1, got id=%q wait=%v", id3, wait3)
	}
}
