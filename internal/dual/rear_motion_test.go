package dual

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ihmeng.cn/linux-client/internal/core"
	"ihmeng.cn/linux-client/internal/serialbus"
)

func rearTrackTestRuntime(t *testing.T) *DualRuntime {
	t.Helper()
	db, err := core.OpenSQLite(filepath.Join(t.TempDir(), "dual-rear.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := InitDualDatabase(db, ""); err != nil {
		t.Fatal(err)
	}
	vfdAddr := 3
	relayAddr := 2
	inCh1 := 1
	inCh2 := 2
	outCh1 := 1
	devs := []DualDeviceRow{
		{ID: "rear.relay", Name: "485继电器", Enabled: true, Protocol: "zhongsheng_4di4do_rtu", Address: &relayAddr, Access: map[string]any{"type": "rs485", "bus": "primary"}},
		{ID: "rear.vfd1", Name: "变频器", Enabled: true, Protocol: "yufeng_yf810_rtu", Address: &vfdAddr, Access: map[string]any{"type": "rs485", "bus": "primary"}},
		{ID: "rear.water", Name: "电磁阀2", Enabled: true, Access: map[string]any{"type": "electrical", "module": "rear.relay", "channel": outCh1}},
		{ID: "rear.left.slow", Name: "前行程开关", Enabled: true, Access: map[string]any{"type": "electrical", "module": "rear.relay", "channel": inCh1}},
		{ID: "rear.right.stop", Name: "后行程开关", Enabled: true, Access: map[string]any{"type": "electrical", "module": "rear.relay", "channel": inCh2}},
	}
	byID := make(map[string]DualDeviceRow, len(devs))
	for _, d := range devs {
		byID[d.ID] = d
	}
	rt := &DualRuntime{
		db:                    db,
		isolated:              true,
		tracker:               core.NewStateTracker(),
		startMono:             time.Now().Add(-100 * time.Second),
		authority:             "local",
		configRev:             1,
		devices:               devs,
		deviceByID:            byID,
		readings:              map[string]DualReading{},
		outputs:               map[string]any{"rear.frequency1": 0.0, "rear.water": false},
		sheds:                 map[string]*ShedState{"front": {Mode: "auto", ManualDevices: map[string]bool{}, Cycles: map[string]ManualCycleState{}, Shutdown: map[string]string{}}, "rear": {Mode: "auto", ManualDevices: map[string]bool{}, Shutdown: map[string]string{}}},
		frontAuto:             NewFrontAutoEngine(),
		offlineLogged:         map[string]bool{},
		frontExecFaultSince:   map[string]float64{},
		frontExecFaultLogged:  map[string]bool{},
		frontHumWriteFails:    map[string]int{},
		frontHumRetryAfter:    map[string]float64{},
		rearCommFaultSince:    map[string]float64{},
		historyCarry:          map[string]map[string]any{},
		pendingFinishedCycles: map[string]map[string]any{},
		cmdCh:                 make(chan CommandRecord, 8),
		urgentCh:              make(chan CommandRecord, 4),
		busWriteChs:           map[string]chan dualWriteOp{},
	}
	return rt
}

func makeRearRecipeMap(initialDir string) map[string]any {
	motion := map[string]any{
		"frequency":          30.0,
		"dwell_seconds":      60.0,
		"max_travel_seconds": 180.0,
	}
	if initialDir != "" {
		motion["initial_direction"] = initialDir
	}
	return map[string]any{
		"kind":   "rear_spray",
		"stages": []any{map[string]any{"name": "spraying", "duration_seconds": 3600.0}},
		"motion": motion,
	}
}

func setRearReadings(rt *DualRuntime, frontLim, rearLim bool, vfdFreq float64, vfdRunning bool, mono float64) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.readings["rear.left.slow"] = DualReading{Quality: "good", SampleMono: mono, FeedbackConfirmed: true, Values: map[string]any{"triggered": frontLim}}
	rt.readings["rear.right.stop"] = DualReading{Quality: "good", SampleMono: mono, FeedbackConfirmed: true, Values: map[string]any{"triggered": rearLim}}
	rt.readings["rear.vfd1"] = DualReading{Quality: "good", SampleMono: mono, FeedbackConfirmed: true, Values: map[string]any{"frequency": vfdFreq, "running": vfdRunning}}
	rt.readings["rear.water"] = DualReading{Quality: "good", SampleMono: mono, FeedbackConfirmed: true, Values: map[string]any{"enabled": false}}
}

func runRearCommand(t *testing.T, rt *DualRuntime, id, action string, payload map[string]any) (string, map[string]any) {
	t.Helper()
	cmd := CommandRecord{
		ID:        id,
		Action:    action,
		Payload:   payload,
		Source:    "local",
		ExpiresAt: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err := rt.EnqueueCommand(cmd); err != nil {
		t.Fatal(err)
	}
	rt.executeNormalCommand(<-rt.cmdCh)
	var status, resRaw string
	if err := rt.db.QueryRow(`SELECT status, result_json FROM dual_commands WHERE id = ?`, id).Scan(&status, &resRaw); err != nil {
		t.Fatal(err)
	}
	var res map[string]any
	_ = json.Unmarshal([]byte(resRaw), &res)
	return status, res
}

func TestRearTrackMemoryAutoOvertravelAndMidStop(t *testing.T) {
	rt := rearTrackTestRuntime(t)
	now := rt.Mono()
	setRearReadings(rt, false, false, 0, false, now)

	// 1. 首次启动无记录，默认向后 (+1)，轨道中间停机后记住向后未到端
	status, _ := runRearCommand(t, rt, "start-1", "start", map[string]any{"shed": "rear", "recipe": makeRearRecipeMap("")})
	if status != "executed" {
		t.Fatalf("start-1 status = %s", status)
	}
	if rt.rearMotion.direction != 1 {
		t.Fatalf("expected initial direction +1, got %d", rt.rearMotion.direction)
	}
	mem := rt.sheds["rear"].TrackMemory
	if mem == nil || mem.Zone != "between" || mem.LastDirection != "backward" || mem.NextDirection != "backward" {
		t.Fatalf("unexpected memory after mid-track start: %+v", mem)
	}

	// 2. 自动向后走到后行程开关：立即记录 rear_overtravel，下次方向翻转为 forward
	setRearReadings(rt, false, true, 30, true, rt.Mono())
	rt.stepAutomaticControl()
	mem = rt.sheds["rear"].TrackMemory
	if mem == nil || mem.Zone != "rear_overtravel" || mem.LastDirection != "backward" || mem.NextDirection != "forward" {
		t.Fatalf("expected rear_overtravel/forward after hitting rear limit, got %+v", mem)
	}

	// 3. 此时任务结束且小车惯性滑过开关停在后越位区（双开关均无车），重启恢复 checkpoint 后再启动应默认向前 (-1)
	rt.stopShedTask("rear", "stopped", nil)
	rt2 := rearTrackTestRuntime(t)
	rt2.db = rt.db
	rt2.restoreCheckpoint()
	if rt2.sheds["rear"].TrackMemory == nil || rt2.sheds["rear"].TrackMemory.Zone != "rear_overtravel" || rt2.sheds["rear"].TrackMemory.NextDirection != "forward" {
		t.Fatalf("checkpoint did not restore track_memory: %+v", rt2.sheds["rear"].TrackMemory)
	}
	setRearReadings(rt2, false, false, 0, false, rt2.Mono())
	status, _ = runRearCommand(t, rt2, "start-2", "start", map[string]any{"shed": "rear", "recipe": makeRearRecipeMap("")})
	if status != "executed" {
		t.Fatalf("start-2 status = %s", status)
	}
	if rt2.rearMotion.direction != -1 {
		t.Fatalf("expected start from rear_overtravel to move forward (-1), got %d", rt2.rearMotion.direction)
	}
	if rt2.sheds["rear"].TrackMemory.Zone != "rear_overtravel" {
		t.Fatalf("zone should stay rear_overtravel until clearing rear limit, got %+v", rt2.sheds["rear"].TrackMemory)
	}

	// 4. 向前经过后行程开关并脱离满 2s 后更新为 between/forward
	m0 := rt2.Mono()
	setRearReadings(rt2, false, true, 30, true, m0)
	rt2.rearMotion.Step(false, true, m0, nil, false)
	rt2.rearMotion.Step(false, false, m0+0.5, nil, false)
	// 用模拟单调偏移让 stepAutomaticControl 观测到 leftOrigin 刚置位
	rt2.startMono = time.Now().Add(-105 * time.Second)
	setRearReadings(rt2, false, false, 30, true, rt2.Mono())
	rt2.stepAutomaticControl()
	mem = rt2.sheds["rear"].TrackMemory
	if mem == nil || mem.Zone != "between" || mem.LastDirection != "forward" || mem.NextDirection != "forward" {
		t.Fatalf("expected between/forward after clearing rear limit, got %+v", mem)
	}

	// 5. 到达前行程开关：立即记录 front_overtravel，下次方向翻转为 backward
	setRearReadings(rt2, true, false, 30, true, rt2.Mono())
	rt2.stepAutomaticControl()
	mem = rt2.sheds["rear"].TrackMemory
	if mem == nil || mem.Zone != "front_overtravel" || mem.LastDirection != "forward" || mem.NextDirection != "backward" {
		t.Fatalf("expected front_overtravel/backward after hitting front limit, got %+v", mem)
	}
}

func TestRearTrackMemoryManualMoveAndLimitCrossing(t *testing.T) {
	rt := rearTrackTestRuntime(t)
	relayRow := rt.deviceByID["rear.relay"]
	pushRelay := func(frontLim, rearLim bool) {
		rd := serialbus.DeviceReading{
			Quality:           "good",
			FeedbackConfirmed: true,
			Values: map[string]any{
				"input:1":  frontLim,
				"input:2":  rearLim,
				"output:1": false,
			},
		}
		rt.applyDualPolledReading(relayRow, rd, rt.devices, rt.configRev, rt.Mono())
	}

	pushRelay(false, false)

	// 1. 手动向后 (+30Hz) 触发后行程开关后停止，即使滑过开关恢复无车，仍保留 rear_overtravel / forward
	rt.outputs["rear.frequency1"] = 30.0
	rt.recordRearManualOutput(30.0)
	pushRelay(false, true)
	rt.outputs["rear.frequency1"] = 0.0
	rt.recordRearManualOutput(0.0)
	pushRelay(false, false)

	mem := rt.sheds["rear"].TrackMemory
	if mem == nil || mem.Zone != "rear_overtravel" || mem.LastDirection != "backward" || mem.NextDirection != "forward" {
		t.Fatalf("manual backward into rear overtravel failed: %+v", mem)
	}

	// 2. 手动向前 (-30Hz) 经过后行程开关并离开：更新为 between / forward
	rt.outputs["rear.frequency1"] = -30.0
	rt.recordRearManualOutput(-30.0)
	if rt.sheds["rear"].TrackMemory.Zone != "rear_overtravel" {
		t.Fatalf("should remain rear_overtravel before crossing rear limit: %+v", rt.sheds["rear"].TrackMemory)
	}
	pushRelay(false, true)
	if rt.sheds["rear"].TrackMemory.Zone != "rear_overtravel" {
		t.Fatalf("should remain rear_overtravel while on rear limit: %+v", rt.sheds["rear"].TrackMemory)
	}
	pushRelay(false, false)
	mem = rt.sheds["rear"].TrackMemory
	if mem == nil || mem.Zone != "between" || mem.LastDirection != "forward" || mem.NextDirection != "forward" {
		t.Fatalf("expected between/forward after manually exiting rear_overtravel: %+v", mem)
	}

	// 3. 手动继续向前撞到前行程开关 -> front_overtravel / backward
	pushRelay(true, false)
	mem = rt.sheds["rear"].TrackMemory
	if mem == nil || mem.Zone != "front_overtravel" || mem.LastDirection != "forward" || mem.NextDirection != "backward" {
		t.Fatalf("expected front_overtravel/backward on front limit: %+v", mem)
	}

	// 4. 手动向后离开前行程开关 -> between / backward
	rt.outputs["rear.frequency1"] = 30.0
	rt.recordRearManualOutput(30.0)
	pushRelay(false, false)
	mem = rt.sheds["rear"].TrackMemory
	if mem == nil || mem.Zone != "between" || mem.LastDirection != "backward" || mem.NextDirection != "backward" {
		t.Fatalf("expected between/backward after manually exiting front_overtravel: %+v", mem)
	}
}

func TestRearStartManualDirectionOverrideAndLimitLock(t *testing.T) {
	rt := rearTrackTestRuntime(t)
	now := rt.Mono()

	// 1. 实时后行程有车时，强制禁止向后启动
	setRearReadings(rt, false, true, 0, false, now)
	status, res := runRearCommand(t, rt, "blocked-rear", "start", map[string]any{"shed": "rear", "recipe": makeRearRecipeMap("backward")})
	if status != "rejected" || res["code"] != "direction_blocked" || !strings.Contains(res["message"].(string), "后行程开关有车") {
		t.Fatalf("expected direction_blocked on rear limit, got status=%s res=%+v", status, res)
	}

	// 2. 实时前行程有车时，强制禁止向前启动
	setRearReadings(rt, true, false, 0, false, now)
	status, res = runRearCommand(t, rt, "blocked-front", "start", map[string]any{"shed": "rear", "recipe": makeRearRecipeMap("forward")})
	if status != "rejected" || res["code"] != "direction_blocked" || !strings.Contains(res["message"].(string), "前行程开关有车") {
		t.Fatalf("expected direction_blocked on front limit, got status=%s res=%+v", status, res)
	}

	// 3. 双开关无车但记录在 rear_overtravel 时，允许操作员在弹窗中手动改向为 backward
	rt.sheds["rear"].TrackMemory = &RearTrackMemory{Zone: "rear_overtravel", LastDirection: "backward", NextDirection: "forward"}
	setRearReadings(rt, false, false, 0, false, now)
	status, _ = runRearCommand(t, rt, "override-dir", "start", map[string]any{"shed": "rear", "recipe": makeRearRecipeMap("backward")})
	if status != "executed" {
		t.Fatalf("expected manual direction override to succeed, got %s", status)
	}
	if rt.rearMotion.direction != 1 {
		t.Fatalf("expected direction +1 after manual override, got %d", rt.rearMotion.direction)
	}
	if rt.sheds["rear"].TrackMemory.Zone != "between" || rt.sheds["rear"].TrackMemory.NextDirection != "backward" {
		t.Fatalf("expected track memory updated to between/backward, got %+v", rt.sheds["rear"].TrackMemory)
	}

	// 4. 非法方向参数应被拒绝
	rt.stopShedTask("rear", "stopped", nil)
	status, res = runRearCommand(t, rt, "invalid-dir", "start", map[string]any{"shed": "rear", "recipe": makeRearRecipeMap("sideways")})
	if status != "rejected" || res["code"] != "invalid_recipe" {
		t.Fatalf("expected invalid_recipe for invalid direction, got status=%s res=%+v", status, res)
	}

	// 5. 重启恢复后 resume 按持久化的 TrackMemory 重建门架状态机
	rt.sheds["rear"].TrackMemory = &RearTrackMemory{Zone: "rear_overtravel", LastDirection: "backward", NextDirection: "forward"}
	status, _ = runRearCommand(t, rt, "start-for-resume", "start", map[string]any{"shed": "rear", "recipe": makeRearRecipeMap("")})
	if status != "executed" {
		t.Fatalf("start-for-resume failed: %s", status)
	}
	rtRestored := rearTrackTestRuntime(t)
	rtRestored.db = rt.db
	rtRestored.restoreCheckpoint()
	setRearReadings(rtRestored, false, false, 0, false, rtRestored.Mono())
	status, _ = runRearCommand(t, rtRestored, "resume-1", "resume", map[string]any{"shed": "rear"})
	if status != "executed" {
		t.Fatalf("resume-1 failed: %s", status)
	}
	if rtRestored.rearMotion == nil || rtRestored.rearMotion.direction != -1 {
		t.Fatalf("expected resumed rearMotion direction -1, got %+v", rtRestored.rearMotion)
	}
}
