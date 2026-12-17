package dual

import (
	"encoding/json"
	"ihmeng.cn/linux-client/internal/core"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func alarmRuntime(t *testing.T) *DualRuntime {
	t.Helper()
	db, err := core.OpenSQLite(filepath.Join(t.TempDir(), "dual.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := InitDualDatabase(db, ""); err != nil {
		t.Fatal(err)
	}
	return &DualRuntime{db: db, isolated: true, tracker: core.NewStateTracker(), startMono: time.Now().Add(-70 * time.Second),
		deviceByID: map[string]DualDeviceRow{}, readings: map[string]DualReading{},
		sheds:       map[string]*ShedState{"front": {Task: &CuringTask{ID: "task", Shed: "front", Status: "running"}, ManualDevices: map[string]bool{}}, "rear": {}},
		frontRecipe: &FrontRecipe{Stages: []StageSpec{{DurationSeconds: 3600}}}, frontAuto: NewFrontAutoEngine(),
		frontExecFaultSince: map[string]float64{}, frontExecFaultLogged: map[string]bool{}, pendingFinishedCycles: map[string]map[string]any{}}
}

func mustComplete(t *testing.T, run func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); run() }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("控制路径未返回，检查是否重复加锁")
	}
}

func TestAlarmDeviceNameUnderLock(t *testing.T) {
	for _, id := range []string{"front.water", "front.valve"} {
		t.Run(id, func(t *testing.T) {
			rt := alarmRuntime(t)
			rt.deviceByID[id] = DualDeviceRow{ID: id, Enabled: true, Name: "现场设备"}
			kind := "output_failure"
			if id == "front.water" {
				rt.frontExecFaultSince[id] = 1
			} else {
				rt.frontExecFaultLogged[id] = true
				rt.readings[id] = DualReading{Quality: "good", SampleMono: rt.Mono(), FeedbackConfirmed: true, Values: map[string]any{"opening": 0.0}}
				kind = "device_recovered"
			}
			mustComplete(t, rt.stepAutomaticControl)
			var data string
			if err := rt.db.QueryRow("SELECT data_json FROM dual_events WHERE kind=?", kind).Scan(&data); err != nil || !strings.Contains(data, "现场设备") {
				t.Fatalf("%s: %v", data, err)
			}
		})
	}
}

func TestAlarmStartWithMissingDevice(t *testing.T) {
	rt := alarmRuntime(t)
	rt.sheds["front"].Task = nil
	rt.deviceByID["front.water"] = DualDeviceRow{ID: "front.water", Enabled: true, Name: "供水阀"}
	rt.readings["front.sensor1"] = DualReading{Quality: "good", SampleMono: rt.Mono(), Values: map[string]any{"temperature": 30.0, "humidity": 70.0}}
	var recipe map[string]any
	if err := json.Unmarshal([]byte(`{"kind":"front_curing","thermal":{"maximum_temperature":50,"target_cooling_temperature":20},"humidity":{"lower":90},"atomizers":{"a":{"runMinutes":5,"stopMinutes":5},"b":{"runMinutes":5,"stopMinutes":5}},"stages":[{"name":"heating","duration_seconds":60},{"name":"holding","duration_seconds":60},{"name":"cooling","duration_seconds":60}]}`), &recipe); err != nil {
		t.Fatal(err)
	}
	cmd := CommandRecord{ID: "start", Action: "start", Payload: map[string]any{"shed": "front", "recipe": recipe}}
	rt.cmdCh = make(chan CommandRecord, 1)
	if err := rt.EnqueueCommand(cmd); err != nil {
		t.Fatal(err)
	}
	mustComplete(t, func() { rt.executeNormalCommand(<-rt.cmdCh) })
	var data string
	if err := rt.db.QueryRow("SELECT result_json FROM dual_commands WHERE id='start' AND status='rejected'").Scan(&data); err != nil || !strings.Contains(data, "供水阀") {
		t.Fatalf("%s: %v", data, err)
	}
}

func TestAlarmSensorLossAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		values  map[string]any
		missing string
	}{
		{map[string]any{"temperature": 30.0}, "湿度"}, {map[string]any{"humidity": 70.0}, "温度"}, {nil, "温度和湿度"},
	} {
		t.Run(tc.missing, func(t *testing.T) {
			rt := alarmRuntime(t)
			rt.frontSensorLossSince = 1
			rt.sheds["front"].ManualDevices["front.valve"] = true
			rt.readings["front.sensor1"] = DualReading{Quality: "good", SampleMono: rt.Mono(), Values: tc.values}
			rt.stepAutomaticControl()
			rt.stepAutomaticControl()
			var count int
			var data string
			if err := rt.db.QueryRow("SELECT count(*),data_json FROM dual_events WHERE kind='sensor_loss'").Scan(&count, &data); err != nil || count != 1 || !strings.Contains(data, "有效"+tc.missing+"读数") || strings.Contains(data, "已关闭") {
				t.Fatalf("count=%d %s: %v", count, data, err)
			}
			rt.readings["front.sensor1"] = DualReading{Quality: "good", SampleMono: rt.Mono(), Values: map[string]any{"temperature": 30.0, "humidity": 70.0}}
			rt.stepAutomaticControl()
			if err := rt.db.QueryRow("SELECT data_json FROM dual_events WHERE kind='device_recovered'").Scan(&data); err != nil || strings.Contains(data, "自动控温已恢复") {
				t.Fatalf("%s: %v", data, err)
			}
		})
	}
}
