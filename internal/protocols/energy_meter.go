package protocols

import (
	"encoding/binary"
	"errors"
	"math"
	"time"

	"ihmeng.cn/linux-client/internal/serialbus"
)

// DinRailEnergyMeterDriver 单三相导轨式多功能电能表 Modbus-RTU 只读驱动 (din_rail_energy_meter_rtu)。
// 默认串口参数 2400 bps / 8E1（支持 1200/2400/4800/9600、E/N/O），超时 800ms，功能码 0x03。
// 优先读一次侧组合有功总电能 (0x0208, 4 寄存器 uint64 × 0.01 kWh) 与一次侧电参数 (0x031D, 20 寄存器)；
// 若直通表返回异常码 0x02 (非法数据地址)，回退二次侧 (0x0000 2 寄存器 uint32 × 0.01 kWh、0x0300 10 寄存器)。
// 电流和有功功率统一 × 0.01，并读取功率因数与频率 (0x0312, 5 寄存器) 及执行全字段边界校验。
type DinRailEnergyMeterDriver struct {
	tr serialbus.Transport
}

func isIllegalDataAddress(err error) bool {
	var exc *serialbus.ModbusExceptionResponse
	return errors.As(err, &exc) && exc.Code == 0x02
}

func roundDec(v float64, digits int) float64 {
	scale := math.Pow10(digits)
	return math.Round(v*scale) / scale
}

func (d *DinRailEnergyMeterDriver) readEnergyKWh(addr byte, opts serialbus.ExchangeOptions) (float64, bool, error) {
	energyRaw, err := serialbus.ReadRegisters(d.tr, addr, 0x03, 0x0208, 4, opts)
	if err == nil {
		rawVal := binary.BigEndian.Uint64(energyRaw)
		return roundDec(float64(rawVal)*0.01, 2), false, nil
	}
	if !isIllegalDataAddress(err) {
		return 0, false, err
	}
	energyRaw, err = serialbus.ReadRegisters(d.tr, addr, 0x03, 0x0000, 2, opts)
	if err != nil {
		return 0, false, err
	}
	rawVal := binary.BigEndian.Uint32(energyRaw)
	return roundDec(float64(rawVal)*0.01, 2), true, nil
}

func (d *DinRailEnergyMeterDriver) readElectrical(addr byte, useSecondary bool, opts serialbus.ExchangeOptions) (map[string]float64, error) {
	if !useSecondary {
		paramRaw, pErr := serialbus.ReadRegisters(d.tr, addr, 0x03, 0x031D, 20, opts)
		if pErr == nil {
			u32 := func(idx int) uint32 { return binary.BigEndian.Uint32(paramRaw[idx*4 : idx*4+4]) }
			i32 := func(idx int) int32 { return int32(binary.BigEndian.Uint32(paramRaw[idx*4 : idx*4+4])) }
			return map[string]float64{
				"voltage_a":    roundDec(float64(u32(0))*0.1, 1),
				"voltage_b":    roundDec(float64(u32(1))*0.1, 1),
				"voltage_c":    roundDec(float64(u32(2))*0.1, 1),
				"current_a":    roundDec(float64(u32(3))*0.01, 2),
				"current_b":    roundDec(float64(u32(4))*0.01, 2),
				"current_c":    roundDec(float64(u32(5))*0.01, 2),
				"power_a":      roundDec(float64(i32(6))*0.01, 2),
				"power_b":      roundDec(float64(i32(7))*0.01, 2),
				"power_c":      roundDec(float64(i32(8))*0.01, 2),
				"active_power": roundDec(float64(i32(9))*0.01, 2),
			}, nil
		}
		if !isIllegalDataAddress(pErr) {
			return nil, pErr
		}
	}
	paramRaw, pErr := serialbus.ReadRegisters(d.tr, addr, 0x03, 0x0300, 10, opts)
	if pErr != nil {
		return nil, pErr
	}
	u16 := func(idx int) uint16 { return binary.BigEndian.Uint16(paramRaw[idx*2 : idx*2+2]) }
	i16 := func(idx int) int16 { return int16(binary.BigEndian.Uint16(paramRaw[idx*2 : idx*2+2])) }
	return map[string]float64{
		"voltage_a":    roundDec(float64(u16(0))*0.1, 1),
		"voltage_b":    roundDec(float64(u16(1))*0.1, 1),
		"voltage_c":    roundDec(float64(u16(2))*0.1, 1),
		"current_a":    roundDec(float64(u16(3))*0.01, 2),
		"current_b":    roundDec(float64(u16(4))*0.01, 2),
		"current_c":    roundDec(float64(u16(5))*0.01, 2),
		"power_a":      roundDec(float64(i16(6))*0.01, 2),
		"power_b":      roundDec(float64(i16(7))*0.01, 2),
		"power_c":      roundDec(float64(i16(8))*0.01, 2),
		"active_power": roundDec(float64(i16(9))*0.01, 2),
	}, nil
}

func (d *DinRailEnergyMeterDriver) Read(address int) (serialbus.DeviceReading, error) {
	if address < 1 || address > 247 {
		return serialbus.DeviceReading{}, errors.New("导轨式智能电表站号须为 1–247 的整数。")
	}
	addr := byte(address)
	opts := serialbus.ExchangeOptions{
		Timeout:     800 * time.Millisecond,
		ProtocolTag: "din_rail_energy_meter_rtu",
	}

	// 1. 累计总电能
	totalEnergy, useSecondary, err := d.readEnergyKWh(addr, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}

	// 2. 功率因数与频率 (0x0312..0x0316，5 寄存器，失败必须报错)
	pfRaw, err := serialbus.ReadRegisters(d.tr, addr, 0x03, 0x0312, 5, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	pfa := roundDec(float64(int16(binary.BigEndian.Uint16(pfRaw[0:2])))*0.001, 3)
	pfb := roundDec(float64(int16(binary.BigEndian.Uint16(pfRaw[2:4])))*0.001, 3)
	pfc := roundDec(float64(int16(binary.BigEndian.Uint16(pfRaw[4:6])))*0.001, 3)
	powerFactor := roundDec(float64(int16(binary.BigEndian.Uint16(pfRaw[6:8])))*0.001, 3)
	frequency := roundDec(float64(binary.BigEndian.Uint16(pfRaw[8:10]))*0.01, 2)

	// 3. 三相电压 / 电流 / 有功功率
	electrical, err := d.readElectrical(addr, useSecondary, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}

	// 4. 全字段合法范围校验
	if totalEnergy < 0.0 || totalEnergy > 999_999_999.99 {
		return serialbus.DeviceReading{}, errors.New("电表累计电能超出有效范围。")
	}
	for _, pf := range []float64{pfa, pfb, pfc, powerFactor} {
		if pf < -1.0 || pf > 1.0 {
			return serialbus.DeviceReading{}, errors.New("电表功率因数超出有效范围。")
		}
	}
	if frequency < 0.0 || frequency > 100.0 {
		return serialbus.DeviceReading{}, errors.New("电表频率超出有效范围。")
	}
	for _, k := range []string{"voltage_a", "voltage_b", "voltage_c"} {
		if v := electrical[k]; v < 0.0 || v > 100_000.0 {
			return serialbus.DeviceReading{}, errors.New("电表相电压超出有效范围。")
		}
	}
	for _, k := range []string{"current_a", "current_b", "current_c"} {
		if v := electrical[k]; v < 0.0 || v > 100_000.0 {
			return serialbus.DeviceReading{}, errors.New("电表相电流超出有效范围。")
		}
	}
	for _, k := range []string{"power_a", "power_b", "power_c", "active_power"} {
		if v := electrical[k]; v < -100_000.0 || v > 100_000.0 {
			return serialbus.DeviceReading{}, errors.New("电表有功功率超出有效范围。")
		}
	}

	values := map[string]any{
		"total_energy": totalEnergy,
		"voltage_a":    electrical["voltage_a"],
		"voltage_b":    electrical["voltage_b"],
		"voltage_c":    electrical["voltage_c"],
		"current_a":    electrical["current_a"],
		"current_b":    electrical["current_b"],
		"current_c":    electrical["current_c"],
		"power_a":      electrical["power_a"],
		"power_b":      electrical["power_b"],
		"power_c":      electrical["power_c"],
		"active_power": electrical["active_power"],
		"power_factor": powerFactor,
		"frequency":    frequency,
	}

	return serialbus.DeviceReading{
		Quality:           "good",
		Values:            values,
		Feedback:          nil,
		FeedbackConfirmed: false,
		Commanded:         map[string]any{},
	}, nil
}

func (d *DinRailEnergyMeterDriver) Write(int, string, any, func() error) (WriteResult, error) {
	return WriteResult{}, errors.New("导轨式智能电表采集只允许读取。")
}
