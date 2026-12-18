package dual

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ihmeng.cn/linux-client/internal/protocols"
	"ihmeng.cn/linux-client/internal/serialbus"
)

func prepareActivateDraftRevision(t *testing.T, rt *DualRuntime) int {
	t.Helper()
	res, err := rt.db.Exec(
		`INSERT INTO dual_config_revisions(base_revision, catalog_version, serial_ports_json, devices_json, inactive_rear_json, created_at) VALUES(1, 7, '[]', '[]', '[]', ?)`,
		time.Now().UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return int(id)
}

func configActivateTestRuntime(t *testing.T) (*DualRuntime, int) {
	t.Helper()
	rt := rearTrackTestRuntime(t)
	valveAddr := 7
	relayAddr := 1
	outCh2 := 2
	rt.devices = append(rt.devices,
		DualDeviceRow{ID: "front.valve", Name: "电动球阀", Enabled: true, Protocol: "zxq_valve_rtu", Address: &valveAddr, Access: map[string]any{"type": "rs485", "bus": "primary"}},
		DualDeviceRow{ID: "front.relay", Name: "8路继电器", Enabled: true, Protocol: "pqw_8do_rtu", Address: &relayAddr, Access: map[string]any{"type": "rs485", "bus": "primary"}},
		DualDeviceRow{ID: "front.atomizer1", Name: "超声波雾化器1", Enabled: true, Access: map[string]any{"type": "electrical", "module": "front.relay", "channel": outCh2}},
	)
	for _, d := range rt.devices {
		rt.deviceByID[d.ID] = d
	}
	rt.outputs["front.valve"] = 0.0
	rt.outputs["front.atomizer1"] = false
	rev := prepareActivateDraftRevision(t, rt)
	return rt, rev
}

func TestActivateConfigurationNamedBlockingReasons(t *testing.T) {
	rt, draftRev := configActivateTestRuntime(t)

	// 1. 高温棚有暂停待恢复任务 -> 点名具体棚位与暂停态
	blocked := "blocked"
	rt.sheds["front"].Task = &CuringTask{ID: "t1", Shed: "front", Status: "running"}
	rt.sheds["front"].Recovery = &blocked
	status, res := runRearCommand(t, rt, "act-paused", "activate_configuration", map[string]any{"revision": draftRev, "expected_revision": 1})
	if status != "rejected" || res["code"] != "not_idle" || !strings.Contains(res["message"].(string), "高温棚有暂停待恢复的养护任务") {
		t.Fatalf("expected paused front task message, got status=%s res=%+v", status, res)
	}
	rt.sheds["front"].Task = nil
	rt.sheds["front"].Recovery = nil

	// 2. 手动输出未关闭（球阀停在 50%）-> 点名高温棚电动球阀
	rt.outputs["front.valve"] = 50.0
	status, res = runRearCommand(t, rt, "act-valve-open", "activate_configuration", map[string]any{"revision": draftRev, "expected_revision": 1})
	if status != "rejected" || res["code"] != "outputs_active" || res["message"] != "请先在实时状态页关闭设备输出（高温棚电动球阀），再修改配置。" {
		t.Fatalf("expected named active output message, got status=%s res=%+v", status, res)
	}
	rt.outputs["front.valve"] = 0.0

	// 3. 内存 outputs 为 0，但在线实测反馈显示电动球阀仍在 45% -> 同样点名拦截
	rt.readings["front.valve"] = DualReading{
		Quality:           "good",
		SampleMono:        rt.Mono(),
		FeedbackConfirmed: true,
		Values:            map[string]any{"opening": 45.0},
	}
	status, res = runRearCommand(t, rt, "act-valve-fb-open", "activate_configuration", map[string]any{"revision": draftRev, "expected_revision": 1})
	if status != "rejected" || res["code"] != "outputs_active" || !strings.Contains(res["message"].(string), "高温棚电动球阀") {
		t.Fatalf("expected feedback-open valve rejection, got status=%s res=%+v", status, res)
	}
	rt.readings["front.valve"] = DualReading{
		Quality:           "good",
		SampleMono:        rt.Mono(),
		FeedbackConfirmed: true,
		Values:            map[string]any{"opening": 0.0},
	}

	// 4. 手动定时循环未停 -> 点名高温棚A侧雾化器
	rt.sheds["front"].Cycles["front.atomizer1"] = ManualCycleState{RunMinutes: 5, StopMinutes: 5, Phase: "run_off", Deadline: rt.Mono() + 60}
	status, res = runRearCommand(t, rt, "act-cycle", "activate_configuration", map[string]any{"revision": draftRev, "expected_revision": 1})
	if status != "rejected" || res["code"] != "outputs_active" || !strings.Contains(res["message"].(string), "高温棚A侧雾化器") {
		t.Fatalf("expected active manual cycle rejection, got status=%s res=%+v", status, res)
	}
	delete(rt.sheds["front"].Cycles, "front.atomizer1")

	// 5. 上次关闭指令失败且当前离线（即使 outputs 仍停留在 100%）-> 优先报“上次关闭指令未确认”
	rt.outputs["front.valve"] = 100.0
	rt.sheds["front"].Shutdown["front.valve"] = "failed"
	rt.readings["front.valve"] = DualReading{Quality: "offline", SampleMono: rt.Mono(), Values: map[string]any{}}
	status, res = runRearCommand(t, rt, "act-shutdown-fail", "activate_configuration", map[string]any{"revision": draftRev, "expected_revision": 1})
	if status != "rejected" || res["code"] != "shutdown_unconfirmed" || res["message"] != "高温棚电动球阀 上次关闭指令未确认，请检查该设备连接后再试。" {
		t.Fatalf("expected shutdown_unconfirmed message, got status=%s res=%+v", status, res)
	}
}

func TestShutdownFailedAutoClearedOnReconnectConfirmOrManualClose(t *testing.T) {
	rt, draftRev := configActivateTestRuntime(t)

	// 1. 电动球阀上次关闭失败（断线），重连后反馈仍为 50% -> 绝不清除 failed
	rt.outputs["front.valve"] = 50.0
	rt.sheds["front"].Shutdown["front.valve"] = "failed"
	valveRow := rt.deviceByID["front.valve"]
	rt.applyDualPolledReading(valveRow, serialbus.DeviceReading{
		Quality:           "good",
		FeedbackConfirmed: true,
		Values:            map[string]any{"opening": 50.0},
	}, rt.devices, rt.configRev, rt.Mono())
	if rt.sheds["front"].Shutdown["front.valve"] != "failed" {
		t.Fatalf("valve still at 50%% must keep shutdown=failed, got %q", rt.sheds["front"].Shutdown["front.valve"])
	}

	// 2. 重连后有效反馈确认开度已归零 (0%) -> 自动清除 failed 并归零输出，配置激活放行
	rt.applyDualPolledReading(valveRow, serialbus.DeviceReading{
		Quality:           "good",
		FeedbackConfirmed: true,
		Values:            map[string]any{"opening": 0.0},
	}, rt.devices, rt.configRev, rt.Mono())
	if rt.sheds["front"].Shutdown["front.valve"] != "executed" {
		t.Fatalf("expected shutdown cleared to executed after confirmed 0%% opening, got %q", rt.sheds["front"].Shutdown["front.valve"])
	}
	if v, _ := asFloat(rt.outputs["front.valve"]); v != 0.0 {
		t.Fatalf("expected outputs[front.valve] reconciled to 0, got %v", rt.outputs["front.valve"])
	}

	// 3. 继电器输出与变频器同理：重连读回已关闭 -> 自动清除 failed
	rt.sheds["front"].Shutdown["front.atomizer1"] = "failed"
	rt.outputs["front.atomizer1"] = true
	rt.applyDualPolledReading(rt.deviceByID["front.relay"], serialbus.DeviceReading{
		Quality:           "good",
		FeedbackConfirmed: true,
		Values:            map[string]any{"output:2": false},
	}, rt.devices, rt.configRev, rt.Mono())
	if rt.sheds["front"].Shutdown["front.atomizer1"] != "executed" {
		t.Fatalf("expected atomizer1 shutdown cleared on relay feedback false, got %q", rt.sheds["front"].Shutdown["front.atomizer1"])
	}

	rt.sheds["rear"].Shutdown["rear.frequency1"] = "failed"
	rt.outputs["rear.frequency1"] = 30.0
	rt.applyDualPolledReading(rt.deviceByID["rear.vfd1"], serialbus.DeviceReading{
		Quality:           "good",
		FeedbackConfirmed: true,
		Values:            map[string]any{"frequency": 0.0, "running": false},
	}, rt.devices, rt.configRev, rt.Mono())
	if rt.sheds["rear"].Shutdown["rear.frequency1"] != "executed" {
		t.Fatalf("expected vfd1 shutdown cleared on confirmed 0Hz stopped, got %q", rt.sheds["rear"].Shutdown["rear.frequency1"])
	}

	// 4. 手动写入关闭指令成功也会直接清除 failed
	rt.sheds["rear"].Shutdown["rear.water"] = "failed"
	busCh := make(chan dualWriteOp, 1)
	rt.busWriteChs["rs485:primary"] = busCh
	go func() {
		op := <-busCh
		op.resCh <- writeOpOutcome{res: protocols.WriteResult{RegisterConfirmed: true}, err: nil}
	}()
	if _, err := rt.writeHardwareOutput("rear.water", false); err != nil {
		t.Fatal(err)
	}
	if rt.sheds["rear"].Shutdown["rear.water"] != "executed" {
		t.Fatalf("expected manual close write to clear shutdown=failed, got %q", rt.sheds["rear"].Shutdown["rear.water"])
	}

	// 5. 全部清除且空闲后，activate_configuration 正常放行生效
	var cpRaw string
	if err := rt.db.QueryRow(`SELECT data_json FROM dual_checkpoint WHERE id = 1`).Scan(&cpRaw); err != nil {
		t.Fatal(err)
	}
	var cp checkpointPayload
	_ = json.Unmarshal([]byte(cpRaw), &cp)
	if cp.Sheds["front"].Shutdown["front.valve"] != "executed" {
		t.Fatalf("expected cleared shutdown persisted to checkpoint, got %+v", cp.Sheds["front"].Shutdown)
	}

	status, res := runRearCommand(t, rt, "act-ok", "activate_configuration", map[string]any{"revision": draftRev, "expected_revision": 1})
	if status != "executed" {
		t.Fatalf("expected activate_configuration executed after clearing all blocks, got status=%s res=%+v", status, res)
	}
}
