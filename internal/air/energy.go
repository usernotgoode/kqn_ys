package air

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"
)

const MaxCarryoverDeltaKWh = 500.0

var (
	energyMonthRe = regexp.MustCompile(`^(\d{4})-(\d{2})$`)
	energyYearRe  = regexp.MustCompile(`^(\d{4})$`)
)

type EnergySummaryStats struct {
	TodayKwh        *float64 `json:"today_kwh"`
	CurrentMonthKwh *float64 `json:"current_month_kwh"`
	PeriodKwh       float64  `json:"period_kwh"`
	RecordedCount   int      `json:"recorded_count"`
	PeakPowerKw     *float64 `json:"peak_power_kw"`
}

type EnergySeriesPoint struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Title       string   `json:"title"`
	ConsumedKwh *float64 `json:"consumed_kwh"`
	PeakPowerKw *float64 `json:"peak_power_kw"`
	HasData     bool     `json:"has_data"`
}

type EnergyDetailItem struct {
	Period       string   `json:"period"`
	Label        string   `json:"label"`
	StartEnergy  float64  `json:"start_energy"`
	EndEnergy    float64  `json:"end_energy"`
	ConsumedKwh  float64  `json:"consumed_kwh"`
	PeakPowerKw  *float64 `json:"peak_power_kw"`
	SampleCount  *int     `json:"sample_count,omitempty"`
	RecordedDays *int     `json:"recorded_days,omitempty"`
	UpdatedAt    string   `json:"updated_at"`
}

type EnergyStatsResponse struct {
	Granularity string              `json:"granularity"`
	Period      string              `json:"period"`
	Summary     EnergySummaryStats  `json:"summary"`
	Series      []EnergySeriesPoint `json:"series"`
	Items       []EnergyDetailItem  `json:"items"`
}

func roundKwh(v float64) float64 {
	return math.Round(v*100.0) / 100.0
}

// RecordDailyEnergyReading 严格对齐 api/apps/cabinet/energy.py:record_energy_reading：
// - 东八区自然日归账，在数据库事务内执行；
// - 跨零点结转仅追溯前一天 (day - 1)，且仅当 0 <= energy - prev.end <= 500.0 kWh 时结转；
// - 换表或清零防负值回退，保留当日已累计用电量并重置表底；
// - 同步记录当日峰值功率 peak_power_kw 与 sample_count。
func RecordDailyEnergyReading(db *sql.DB, totalEnergy float64, activePower *float64, recordedAt time.Time) error {
	if db == nil || math.IsNaN(totalEnergy) || math.IsInf(totalEnergy, 0) || totalEnergy < 0 {
		return nil
	}
	loc := time.FixedZone("CST", 8*3600)
	localAt := recordedAt.In(loc)
	day := localAt.Format("2006-01-02")
	prevDay := localAt.AddDate(0, 0, -1).Format("2006-01-02")
	nowISO := recordedAt.UTC().Format(time.RFC3339Nano)
	energyVal := roundKwh(totalEnergy)

	var powerVal *float64
	if activePower != nil && !math.IsNaN(*activePower) && !math.IsInf(*activePower, 0) {
		p := roundKwh(*activePower)
		powerVal = &p
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var endEnergy, consumed float64
	var peakNull sql.NullFloat64
	var sampleCount int
	err = tx.QueryRow(`SELECT end_kwh, usage_kwh, peak_power_kw, sample_count FROM air_energy_daily WHERE day = ?`, day).
		Scan(&endEnergy, &consumed, &peakNull, &sampleCount)
	if err == sql.ErrNoRows {
		startVal := energyVal
		initConsumed := 0.0
		var prevEnd float64
		if pErr := tx.QueryRow(`SELECT end_kwh FROM air_energy_daily WHERE day = ?`, prevDay).Scan(&prevEnd); pErr == nil {
			delta := energyVal - prevEnd
			if delta >= 0.0 && delta <= MaxCarryoverDeltaKWh {
				startVal = roundKwh(prevEnd)
				initConsumed = roundKwh(math.Max(0.0, energyVal-startVal))
			}
		}
		var pArg any
		if powerVal != nil {
			pArg = *powerVal
		}
		_, err = tx.Exec(
			`INSERT INTO air_energy_daily(day, start_kwh, end_kwh, usage_kwh, peak_power_kw, sample_count, last_raw_kwh, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			day, startVal, energyVal, initConsumed, pArg, 1, energyVal, nowISO,
		)
		if err != nil {
			return err
		}
		err = tx.Commit()
		return err
	}
	if err != nil {
		return err
	}

	nextConsumed := roundKwh(consumed)
	if energyVal >= endEnergy {
		nextConsumed = roundKwh(consumed + (energyVal - endEnergy))
	}
	var nextPeak any
	if peakNull.Valid {
		pk := peakNull.Float64
		if powerVal != nil && *powerVal > pk {
			pk = *powerVal
		}
		nextPeak = roundKwh(pk)
	} else if powerVal != nil {
		nextPeak = *powerVal
	}
	_, err = tx.Exec(
		`UPDATE air_energy_daily SET end_kwh=?, usage_kwh=?, peak_power_kw=?, sample_count=?, last_raw_kwh=?, updated_at=? WHERE day=?`,
		energyVal, nextConsumed, nextPeak, sampleCount+1, energyVal, nowISO, day,
	)
	if err != nil {
		return err
	}
	err = tx.Commit()
	return err
}

type dailyLedgerRow struct {
	day         string
	year        int
	month       int
	dayNum      int
	startEnergy float64
	endEnergy   float64
	consumed    float64
	peakPower   *float64
	sampleCount int
	updatedAt   string
}

func scanDailyRows(rows *sql.Rows) []dailyLedgerRow {
	var list []dailyLedgerRow
	for rows.Next() {
		var r dailyLedgerRow
		var pk sql.NullFloat64
		if rows.Scan(&r.day, &r.startEnergy, &r.endEnergy, &r.consumed, &pk, &r.sampleCount, &r.updatedAt) == nil {
			if t, err := time.Parse("2006-01-02", r.day); err == nil {
				r.year, r.month, r.dayNum = t.Year(), int(t.Month()), t.Day()
			}
			if pk.Valid {
				v := roundKwh(pk.Float64)
				r.peakPower = &v
			}
			list = append(list, r)
		}
	}
	return list
}

func daysInMonth(year, month int) int {
	return time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// QueryEnergyStats 严格对齐 api/apps/cabinet/energy.py:EnergyStatsView。
func QueryEnergyStats(db *sql.DB, granularity, monthParam, yearParam string, now time.Time) (EnergyStatsResponse, int, error) {
	if granularity == "" {
		granularity = "day"
	}
	if granularity != "day" && granularity != "month" {
		return EnergyStatsResponse{}, 400, errors.New("请选择按日或按月统计方式。")
	}

	loc := time.FixedZone("CST", 8*3600)
	localNow := now.In(loc)
	todayStr := localNow.Format("2006-01-02")
	currMonthPrefix := localNow.Format("2006-01") + "-%"

	var todayKwh *float64
	var tVal float64
	if err := db.QueryRow(`SELECT usage_kwh FROM air_energy_daily WHERE day = ?`, todayStr).Scan(&tVal); err == nil {
		v := roundKwh(tVal)
		todayKwh = &v
	}
	var currentMonthKwh *float64
	var cmSum sql.NullFloat64
	var cmCnt int
	if err := db.QueryRow(`SELECT COUNT(*), SUM(usage_kwh) FROM air_energy_daily WHERE day LIKE ?`, currMonthPrefix).Scan(&cmCnt, &cmSum); err == nil && cmCnt > 0 && cmSum.Valid {
		v := roundKwh(cmSum.Float64)
		currentMonthKwh = &v
	}

	if granularity == "day" {
		rawMonth := monthParam
		if rawMonth == "" {
			rawMonth = fmt.Sprintf("%04d-%02d", localNow.Year(), int(localNow.Month()))
		}
		m := energyMonthRe.FindStringSubmatch(rawMonth)
		if m == nil {
			return EnergyStatsResponse{}, 400, errors.New("请选择有效的统计月份。")
		}
		year, _ := strconv.Atoi(m[1])
		month, _ := strconv.Atoi(m[2])
		if year < 2000 || year > 2100 || month < 1 || month > 12 {
			return EnergyStatsResponse{}, 400, errors.New("统计月份超出有效范围。")
		}

		prefix := fmt.Sprintf("%04d-%02d-%%", year, month)
		qRows, err := db.Query(`SELECT day, start_kwh, end_kwh, usage_kwh, peak_power_kw, sample_count, updated_at FROM air_energy_daily WHERE day LIKE ? ORDER BY day ASC`, prefix)
		if err != nil {
			return EnergyStatsResponse{}, 500, errors.New("读取能耗台账失败。")
		}
		defer qRows.Close()
		rows := scanDailyRows(qRows)
		byDay := make(map[int]dailyLedgerRow, len(rows))
		var periodSum float64
		var peakMax *float64
		for _, r := range rows {
			byDay[r.dayNum] = r
			periodSum += r.consumed
			if r.peakPower != nil && (peakMax == nil || *r.peakPower > *peakMax) {
				v := *r.peakPower
				peakMax = &v
			}
		}

		dim := daysInMonth(year, month)
		series := make([]EnergySeriesPoint, 0, dim)
		for d := 1; d <= dim; d++ {
			key := fmt.Sprintf("%04d-%02d-%02d", year, month, d)
			pt := EnergySeriesPoint{
				Key:   key,
				Label: fmt.Sprintf("%d", d),
				Title: fmt.Sprintf("%02d月%02d日", month, d),
			}
			if rec, ok := byDay[d]; ok {
				c := roundKwh(rec.consumed)
				pt.ConsumedKwh = &c
				pt.PeakPowerKw = rec.peakPower
				pt.HasData = true
			}
			series = append(series, pt)
		}

		items := make([]EnergyDetailItem, 0, len(rows))
		for i := len(rows) - 1; i >= 0; i-- {
			r := rows[i]
			sc := r.sampleCount
			items = append(items, EnergyDetailItem{
				Period:      r.day,
				Label:       fmt.Sprintf("%02d月%02d日", r.month, r.dayNum),
				StartEnergy: roundKwh(r.startEnergy),
				EndEnergy:   roundKwh(r.endEnergy),
				ConsumedKwh: roundKwh(r.consumed),
				PeakPowerKw: r.peakPower,
				SampleCount: &sc,
				UpdatedAt:   r.updatedAt,
			})
		}

		return EnergyStatsResponse{
			Granularity: "day",
			Period:      fmt.Sprintf("%04d-%02d", year, month),
			Summary: EnergySummaryStats{
				TodayKwh:        todayKwh,
				CurrentMonthKwh: currentMonthKwh,
				PeriodKwh:       roundKwh(periodSum),
				RecordedCount:   len(rows),
				PeakPowerKw:     peakMax,
			},
			Series: series,
			Items:  items,
		}, 200, nil
	}

	rawYear := yearParam
	if rawYear == "" {
		rawYear = fmt.Sprintf("%04d", localNow.Year())
	}
	ym := energyYearRe.FindStringSubmatch(rawYear)
	if ym == nil {
		return EnergyStatsResponse{}, 400, errors.New("请选择有效的统计年份。")
	}
	year, _ := strconv.Atoi(ym[1])
	if year < 2000 || year > 2100 {
		return EnergyStatsResponse{}, 400, errors.New("统计年份超出有效范围。")
	}

	prefix := fmt.Sprintf("%04d-%%", year)
	qRows, err := db.Query(`SELECT day, start_kwh, end_kwh, usage_kwh, peak_power_kw, sample_count, updated_at FROM air_energy_daily WHERE day LIKE ? ORDER BY day ASC`, prefix)
	if err != nil {
		return EnergyStatsResponse{}, 500, errors.New("读取能耗台账失败。")
	}
	defer qRows.Close()
	rows := scanDailyRows(qRows)
	byMonth := make(map[int][]dailyLedgerRow)
	var periodSum float64
	var peakMax *float64
	for _, r := range rows {
		byMonth[r.month] = append(byMonth[r.month], r)
		periodSum += r.consumed
		if r.peakPower != nil && (peakMax == nil || *r.peakPower > *peakMax) {
			v := *r.peakPower
			peakMax = &v
		}
	}

	series := make([]EnergySeriesPoint, 0, 12)
	var itemsAsc []EnergyDetailItem
	for m := 1; m <= 12; m++ {
		mRows := byMonth[m]
		key := fmt.Sprintf("%04d-%02d", year, m)
		pt := EnergySeriesPoint{
			Key:   key,
			Label: fmt.Sprintf("%d月", m),
			Title: fmt.Sprintf("%04d年%02d月", year, m),
		}
		if len(mRows) > 0 {
			var mSum float64
			var mPeak *float64
			for _, mr := range mRows {
				mSum += mr.consumed
				if mr.peakPower != nil && (mPeak == nil || *mr.peakPower > *mPeak) {
					v := *mr.peakPower
					mPeak = &v
				}
			}
			ms := roundKwh(mSum)
			pt.ConsumedKwh = &ms
			pt.PeakPowerKw = mPeak
			pt.HasData = true
			rdCnt := len(mRows)
			itemsAsc = append(itemsAsc, EnergyDetailItem{
				Period:       key,
				Label:        fmt.Sprintf("%04d年%02d月", year, m),
				StartEnergy:  roundKwh(mRows[0].startEnergy),
				EndEnergy:    roundKwh(mRows[len(mRows)-1].endEnergy),
				ConsumedKwh:  ms,
				PeakPowerKw:  mPeak,
				RecordedDays: &rdCnt,
				UpdatedAt:    mRows[len(mRows)-1].updatedAt,
			})
		}
		series = append(series, pt)
	}

	items := make([]EnergyDetailItem, 0, len(itemsAsc))
	for i := len(itemsAsc) - 1; i >= 0; i-- {
		items = append(items, itemsAsc[i])
	}

	return EnergyStatsResponse{
		Granularity: "month",
		Period:      fmt.Sprintf("%04d", year),
		Summary: EnergySummaryStats{
			TodayKwh:        todayKwh,
			CurrentMonthKwh: currentMonthKwh,
			PeriodKwh:       roundKwh(periodSum),
			RecordedCount:   len(items),
			PeakPowerKw:     peakMax,
		},
		Series: series,
		Items:  items,
	}, 200, nil
}
