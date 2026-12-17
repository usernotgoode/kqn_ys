package air

import (
	"path/filepath"
	"testing"
	"time"

	"ihmeng.cn/linux-client/internal/core"
)

func TestAirDailyEnergyLedgerCrossMidnightCarryoverCapAndResetGuard(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "air.sqlite3")
	db, err := core.OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite err=%v", err)
	}
	defer db.Close()
	if err := InitAirDatabase(db, ""); err != nil {
		t.Fatalf("InitAirDatabase err=%v", err)
	}

	loc := time.FixedZone("CST", 8*3600)
	day1A := time.Date(2026, 12, 16, 10, 0, 0, 0, loc)
	day1B := time.Date(2026, 12, 16, 23, 55, 0, 0, loc)
	day2A := time.Date(2026, 12, 17, 0, 5, 0, 0, loc)
	day2B := time.Date(2026, 12, 17, 12, 0, 0, 0, loc)
	day2C := time.Date(2026, 12, 17, 13, 0, 0, 0, loc)
	day5A := time.Date(2026, 12, 20, 9, 0, 0, 0, loc) // 跨多天断档（不应结转）

	p1, p2, p3 := 4.2, 6.8, 5.1

	// 第 1 天累计用电 12.5 kWh，峰值 6.8 kW
	_ = RecordDailyEnergyReading(db, 100.0, &p1, day1A)
	_ = RecordDailyEnergyReading(db, 112.5, &p2, day1B)

	// 跨零点（仅前一天且 delta=1.5 <= 500 kWh）：结转 1.5 kWh 至第 2 天
	_ = RecordDailyEnergyReading(db, 114.0, &p3, day2A)
	// 换表清零（读数回落到 2.0）：不产生负值，保留已累计 1.5 kWh
	_ = RecordDailyEnergyReading(db, 2.0, &p1, day2B)
	// 新表继续走字 2.0 -> 5.25：增量 +3.25 -> 当日合计 4.75 kWh
	_ = RecordDailyEnergyReading(db, 5.25, &p3, day2C)

	resDay, status, err := QueryEnergyStats(db, "day", "2026-12", "", day2C)
	if err != nil || status != 200 {
		t.Fatalf("QueryEnergyStats day failed status=%d err=%v", status, err)
	}
	if resDay.Summary.TodayKwh == nil || *resDay.Summary.TodayKwh != 4.75 {
		t.Fatalf("期望今日用电 4.75 kWh，实际 %+v", resDay.Summary.TodayKwh)
	}
	if resDay.Summary.CurrentMonthKwh == nil || *resDay.Summary.CurrentMonthKwh != 17.25 {
		t.Fatalf("期望本月用电 17.25 kWh，实际 %+v", resDay.Summary.CurrentMonthKwh)
	}
	if resDay.Summary.PeakPowerKw == nil || *resDay.Summary.PeakPowerKw != 6.8 {
		t.Fatalf("期望当月峰值功率 6.8 kW，实际 %+v", resDay.Summary.PeakPowerKw)
	}
	if len(resDay.Series) != 31 || len(resDay.Items) != 2 {
		t.Fatalf("期望 12 月 31 天序列 + 2 条明细，实际 series=%d items=%d", len(resDay.Series), len(resDay.Items))
	}

	// 跨多日断档（12-17 -> 12-20）绝不把历史增量结转进 12-20
	_ = RecordDailyEnergyReading(db, 80.0, &p1, day5A)
	resDay5, _, err := QueryEnergyStats(db, "day", "2026-12", "", day5A)
	if err != nil || resDay5.Summary.TodayKwh == nil || *resDay5.Summary.TodayKwh != 0.0 {
		t.Fatalf("跨多日断档应记 0.0 kWh，实际 %+v err=%v", resDay5.Summary.TodayKwh, err)
	}

	// 按月统计返回 12 个月完整序列
	resMonth, status, err := QueryEnergyStats(db, "month", "", "2026", day5A)
	if err != nil || status != 200 || len(resMonth.Series) != 12 {
		t.Fatalf("QueryEnergyStats month failed status=%d len=%d err=%v", status, len(resMonth.Series), err)
	}
}

func TestAirCatalogDefaultsParsing(t *testing.T) {
	devs := DefaultConfiguredDevices()
	byID := make(map[string]ConfiguredDevice, len(devs))
	for _, d := range devs {
		byID[d.ID] = d
	}
	if p1 := byID["cabinet.pressure1"]; p1.Address == nil || *p1.Address != 1 {
		t.Fatalf("expected pressure1 default address=1, got %+v", p1)
	}
	if t3 := byID["cabinet.temperature3"]; t3.Protocol != "" || t3.Address != nil {
		t.Fatalf("expected temperature3 empty protocol & nil address, got %+v", t3)
	}
	if m1 := byID["cabinet.meter1"]; m1.Name != "导轨式智能电表" || m1.Protocol != "din_rail_energy_meter_rtu" || m1.Address != nil || m1.Access.Bus != "primary" {
		t.Fatalf("expected meter1 defaults aligned, got %+v", m1)
	}
}
