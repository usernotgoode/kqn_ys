package protocols

import (
	"encoding/binary"
	"errors"
	"math"
	"time"

	"ihmeng.cn/linux-client/internal/serialbus"
)

const (
	SlowMCUMinGap          = 120 * time.Millisecond
	SlowMCUCrossStationGap = 280 * time.Millisecond
)

// 1. 极讯液位压力传感器 (jixun_liquid_pressure)
type JixunLiquidPressureDriver struct {
	tr serialbus.Transport
}

func (d *JixunLiquidPressureDriver) Read(address int) (serialbus.DeviceReading, error) {
	if address < 1 || address > 255 {
		return serialbus.DeviceReading{}, errors.New("液位压力传感器需要独立站号。")
	}
	opts := serialbus.ExchangeOptions{ProtocolTag: "jixun_liquid_pressure"}
	addr := byte(address)

	uBytes, err := serialbus.ReadRegisters(d.tr, addr, 0x03, 0x0002, 1, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	dBytes, err := serialbus.ReadRegisters(d.tr, addr, 0x03, 0x0003, 1, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	unit := binary.BigEndian.Uint16(uBytes)
	decimals := binary.BigEndian.Uint16(dBytes)
	if unit > 6 || decimals > 3 {
		return serialbus.DeviceReading{}, errors.New("液位压力传感器的单位或小数位无效。")
	}

	mBytes, err := serialbus.ReadRegisters(d.tr, addr, 0x03, 0x0004, 1, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	raw := int16(binary.BigEndian.Uint16(mBytes))
	measurement := float64(raw) / math.Pow10(int(decimals))

	return serialbus.DeviceReading{
		Quality: "good",
		Values: map[string]any{
			"measurement": measurement,
			"unit_code":   int(unit),
			"decimals":    int(decimals),
		},
		Feedback:          nil,
		FeedbackConfirmed: false,
		Commanded:         map[string]any{},
	}, nil
}

func (d *JixunLiquidPressureDriver) Write(int, string, any, func() error) (WriteResult, error) {
	return WriteResult{}, errors.New("液位压力传感器采集只允许读取。")
}

// 2. 极讯温度传感器 (jixun_temperature)
type JixunTemperatureDriver struct {
	tr serialbus.Transport
}

func (d *JixunTemperatureDriver) Read(address int) (serialbus.DeviceReading, error) {
	if address < 1 || address > 255 || address == 249 {
		return serialbus.DeviceReading{}, errors.New("极讯温度计需要独立站号；249 为多个设备共用的响应地址。")
	}
	opts := serialbus.ExchangeOptions{ProtocolTag: "jixun_temperature"}
	data, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, 0x0002, 1, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	raw := int16(binary.BigEndian.Uint16(data))
	temp := float64(raw) / 100.0
	return serialbus.DeviceReading{
		Quality:           "good",
		Values:            map[string]any{"temperature": temp},
		Feedback:          nil,
		FeedbackConfirmed: false,
		Commanded:         map[string]any{},
	}, nil
}

func (d *JixunTemperatureDriver) Write(int, string, any, func() error) (WriteResult, error) {
	return WriteResult{}, errors.New("水箱温度计采集只允许读取。")
}

// 3. 兆泰盛温湿度传感器 (reference_th_rtu)
type ReferenceTHDriver struct {
	tr serialbus.Transport
}

func (d *ReferenceTHDriver) Read(address int) (serialbus.DeviceReading, error) {
	if address < 1 || address > 247 {
		return serialbus.DeviceReading{}, errors.New("温湿度传感器站号无效")
	}
	opts := serialbus.ExchangeOptions{ProtocolTag: "reference_th_rtu"}
	hBytes, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, 0x0000, 1, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	tBytes, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, 0x0001, 1, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	humidity := float64(binary.BigEndian.Uint16(hBytes)) / 10.0
	temperature := float64(int16(binary.BigEndian.Uint16(tBytes))) / 10.0
	if humidity < 0.0 || humidity > 105.0 {
		return serialbus.DeviceReading{}, errors.New("湿度数据超出有效范围")
	}
	if humidity > 100.0 {
		humidity = 100.0
	}
	if temperature < -20.0 || temperature > 100.0 {
		return serialbus.DeviceReading{}, errors.New("温度数据超出有效范围")
	}
	return serialbus.DeviceReading{
		Quality: "good",
		Values: map[string]any{
			"humidity":    humidity,
			"temperature": temperature,
		},
		Feedback:          nil,
		FeedbackConfirmed: false,
		Commanded:         map[string]any{},
	}, nil
}

func (d *ReferenceTHDriver) Write(int, string, any, func() error) (WriteResult, error) {
	return WriteResult{}, errors.New("温湿度协议只允许读取")
}

// 6. 鑫华流量计 (wide_lcd_flow_rtu) - Float32 CDAB + 120ms 慢速 MCU 静默
type WideLCDFlowDriver struct {
	tr serialbus.Transport
}

func (d *WideLCDFlowDriver) Read(address int) (serialbus.DeviceReading, error) {
	if address < 1 || address > 247 {
		return serialbus.DeviceReading{}, errors.New("流量计站号无效")
	}
	opts := serialbus.ExchangeOptions{
		Timeout:     800 * time.Millisecond,
		MinGap:      SlowMCUMinGap,
		ProtocolTag: "wide_lcd_flow_rtu",
	}
	data, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, 0x0000, 2, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	// CDAB (3412 word-swapped Big-Endian): data[2:4] 为高字 AB，data[0:2] 为低字 CD
	var abcd [4]byte
	abcd[0], abcd[1] = data[2], data[3]
	abcd[2], abcd[3] = data[0], data[1]
	bits := binary.BigEndian.Uint32(abcd[:])
	rate := float64(math.Float32frombits(bits))
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 {
		return serialbus.DeviceReading{}, errors.New("流量读数无效")
	}
	flow := math.Round(rate*1000.0) / 1000.0
	return serialbus.DeviceReading{
		Quality:           "good",
		Values:            map[string]any{"flow": flow},
		FeedbackConfirmed: true,
	}, nil
}

func (d *WideLCDFlowDriver) Write(int, string, any, func() error) (WriteResult, error) {
	return WriteResult{}, errors.New("流量计只允许读取")
}
