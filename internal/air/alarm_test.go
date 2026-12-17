package air

import (
	"ihmeng.cn/linux-client/internal/core"
	"path/filepath"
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
	check(15, nil, 1, 1)
	check(16, nil, 1, 1)
	c.resetMonitoring(devices, false, 17)
	check(23, nil, 1, 1)
	check(24, map[string]RuntimeReading{id: {Quality: "good", ReceivedMono: 24, Values: map[string]any{"level": 1.2}}}, 1, 0)
	check(25, nil, 2, 1)
}

func TestTankAlarmIsolatedOrDisabled(t *testing.T) {
	for _, isolated := range []bool{false, true} {
		c := NewTankController()
		c.Configure([]TankSettingsRow{{TankID: 1}})
		c.resetMonitoring([]ConfiguredDevice{{ID: Tanks[1].LevelID, Enabled: isolated}}, isolated, 0)
		c.Step(nil, nil, 60)
		if events := c.TakeEvents(); len(events) != 0 {
			t.Fatalf("isolated=%t: unexpected events %v", isolated, events)
		}
	}
}
