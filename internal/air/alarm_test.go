package air

import (
	"ihmeng.cn/linux-client/internal/core"
	"path/filepath"
	"strings"
	"testing"
)

func TestTankAlarmStartupAndRecovery(t *testing.T) {
	db, err := core.OpenSQLite(filepath.Join(t.TempDir(), "air.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := InitAirDatabase(db, ""); err != nil {
		t.Fatal(err)
	}
	rt := &AirRuntime{db: db}
	c := NewTankController()
	c.Configure([]TankSettingsRow{{TankID: 1, Mode: "auto", Mid: 1, High: 1.5, DelayMinutes: 2}})
	id := Tanks[1].LevelID
	devices := []ConfiguredDevice{{ID: id, Enabled: true}}
	c.resetMonitoring(devices, false, 10)
	check := func(now float64, readings map[string]RuntimeReading, total, active int) {
		t.Helper()
		c.Step(readings, nil, now)
		rt.persistControllerEvents(c.TakeEvents(), false)
		var n, a int
		if err := db.QueryRow("SELECT count(*),count(*) FILTER(WHERE recovered_at IS NULL) FROM air_alarms").Scan(&n, &a); err != nil || n != total || a != active {
			t.Fatalf("time %.1f: total=%d active=%d err=%v", now, n, a, err)
		}
	}
	check(10, nil, 0, 0)
	check(24, nil, 0, 0)
	check(25, nil, 1, 1)
	check(26, nil, 1, 1)
	c.resetMonitoring(devices, false, 27)
	check(41, nil, 1, 1)
	check(42, nil, 1, 1)
	check(43, map[string]RuntimeReading{id: {Quality: "good", ReceivedMono: 43, Values: map[string]any{"level": 1.2}}}, 1, 0)
	check(44, nil, 2, 1)
}

func TestTankAlarmIsolatedOrDisabled(t *testing.T) {
	// 隔离运行不产生报警或恢复事件，也不关闭历史未恢复记录
	cIso := NewTankController()
	cIso.Configure([]TankSettingsRow{{TankID: 1}})
	cIso.resetMonitoring([]ConfiguredDevice{{ID: Tanks[1].LevelID, Enabled: true}}, true, 0)
	cIso.Step(nil, nil, 60)
	if events := cIso.TakeEvents(); len(events) != 0 {
		t.Fatalf("isolated=true: unexpected events %v", events)
	}

	// 非隔离运行将设备全部停用后，不产生新报警且自动关闭旧未恢复记录
	db, err := core.OpenSQLite(filepath.Join(t.TempDir(), "air-disabled.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := InitAirDatabase(db, ""); err != nil {
		t.Fatal(err)
	}
	rt := &AirRuntime{db: db}
	c := NewTankController()
	c.Configure([]TankSettingsRow{{TankID: 1, Mode: "auto", Mid: 1, High: 1.5, DelayMinutes: 2}})
	c.resetMonitoring([]ConfiguredDevice{{ID: Tanks[1].LevelID, Enabled: true}}, false, 0)
	c.Step(nil, nil, 20)
	rt.persistControllerEvents(c.TakeEvents(), false)

	// 停用 1 号水箱所有设备后，应自动关闭原未恢复报警
	c.resetMonitoring([]ConfiguredDevice{{ID: Tanks[1].LevelID, Enabled: false}}, false, 21)
	c.Step(nil, nil, 22)
	rt.persistControllerEvents(c.TakeEvents(), false)
	var total, active int
	if err := db.QueryRow("SELECT count(*),count(*) FILTER(WHERE recovered_at IS NULL) FROM air_alarms").Scan(&total, &active); err != nil || total != 1 || active != 0 {
		t.Fatalf("disabled recovery: total=%d active=%d err=%v", total, active, err)
	}
}

func TestTankAlarmAutoModeWithoutLevelSensor(t *testing.T) {
	db, err := core.OpenSQLite(filepath.Join(t.TempDir(), "air-auto-nolevel.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := InitAirDatabase(db, ""); err != nil {
		t.Fatal(err)
	}
	rt := &AirRuntime{db: db}
	c := NewTankController()
	c.Configure([]TankSettingsRow{{TankID: 1, Mode: "auto", Mid: 1, High: 1.5, DelayMinutes: 2}})
	c.resetMonitoring([]ConfiguredDevice{{ID: Tanks[1].ValveID, Enabled: true}}, false, 0)
	readings := map[string]RuntimeReading{
		Tanks[1].ValveID: {Quality: "good", ReceivedMono: 20, Values: map[string]any{"enabled": false}},
	}
	c.Step(readings, map[string]bool{Tanks[1].ValveID: true}, 20)
	rt.persistControllerEvents(c.TakeEvents(), true)
	var msg string
	if err := db.QueryRow("SELECT message FROM air_alarms ORDER BY id DESC LIMIT 1").Scan(&msg); err != nil || !strings.Contains(msg, "自动模式需要液位传感器") {
		t.Fatalf("unexpected message=%q err=%v", msg, err)
	}
}
