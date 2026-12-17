package protocols

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"ihmeng.cn/linux-client/internal/serialbus"
)

func toFloat64RejectBool(v any) (float64, bool) {
	switch val := v.(type) {
	case int:
		return float64(val), true
	case int64:
		return float64(val), true
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return 0, false
		}
		return val, true
	case float32:
		f := float64(val)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// 4. 耀成电动球阀 (yaocheng_valve_rtu)
type YaochengValveDriver struct {
	tr serialbus.Transport
}

func (d *YaochengValveDriver) Read(address int) (serialbus.DeviceReading, error) {
	opts := serialbus.ExchangeOptions{ProtocolTag: "yaocheng_valve_rtu"}
	data, err := serialbus.ReadRegisters(d.tr, byte(address), 0x04, 0x0001, 1, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	opening := int(binary.BigEndian.Uint16(data))
	if opening < 0 || opening > 100 {
		return serialbus.DeviceReading{}, errors.New("阀门反馈开度超出 0–100%")
	}
	return serialbus.DeviceReading{
		Quality:           "good",
		Values:            map[string]any{"opening": opening},
		FeedbackConfirmed: true,
	}, nil
}

func (d *YaochengValveDriver) Write(address int, capability string, value any, guard func() error) (WriteResult, error) {
	f, ok := toFloat64RejectBool(value)
	if capability != "opening" || !ok || f < 0 || f > 100 || f != math.Trunc(f) {
		return WriteResult{}, errors.New("耀成阀门开度需为 0–100 的整数百分比")
	}
	intVal := int(f)
	req := serialbus.RequestFrame(byte(address), 0x06, 0x0001, uint16(intVal))
	reply, err := d.tr.Exchange(req, serialbus.ExchangeOptions{
		BeforeSend:  guard,
		ProtocolTag: "yaocheng_valve_rtu",
	})
	if err != nil {
		return WriteResult{}, err
	}
	if !bytes.Equal(reply, req) {
		return WriteResult{}, errors.New("阀门未确认写入，请查看实际反馈后再操作")
	}
	return WriteResult{
		Message:           "阀门已接收设定，请查看实际开度反馈",
		RegisterConfirmed: true,
		FeedbackConfirmed: false,
		Commanded:         intVal,
		Simulation:        false,
	}, nil
}

// 5. ZXQ电动球阀 (zxq_valve_rtu) - 同站 120ms / 跨站 280ms 慢速 MCU 静默、800ms 超时、微负漂移归零与超时回读确认
type ZXQValveDriver struct {
	tr serialbus.Transport
}

func (d *ZXQValveDriver) Read(address int) (serialbus.DeviceReading, error) {
	opts := serialbus.ExchangeOptions{
		Timeout:            800 * time.Millisecond,
		MinGap:             SlowMCUMinGap,
		CrossStationMinGap: SlowMCUCrossStationGap,
		ProtocolTag:        "zxq_valve_rtu",
	}
	data, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, 0x0001, 1, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	raw := int(binary.BigEndian.Uint16(data))
	opening := math.Round(float64(raw-1999)*1.0) / 10.0
	if opening < -2.0 || opening > 100.0 {
		return serialbus.DeviceReading{}, errors.New("阀门反馈开度超出有效范围")
	}
	if opening < 0.0 {
		opening = 0.0
	}
	return serialbus.DeviceReading{
		Quality:           "good",
		Values:            map[string]any{"opening": opening},
		FeedbackConfirmed: true,
	}, nil
}

func (d *ZXQValveDriver) readRegU16(address int, reg uint16) (uint16, error) {
	data, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, reg, 1, serialbus.ExchangeOptions{
		Timeout:            800 * time.Millisecond,
		MinGap:             SlowMCUMinGap,
		CrossStationMinGap: SlowMCUCrossStationGap,
		ProtocolTag:        "zxq_valve_rtu",
	})
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(data), nil
}

func (d *ZXQValveDriver) Write(address int, capability string, value any, guard func() error) (WriteResult, error) {
	f, ok := toFloat64RejectBool(value)
	if capability != "opening" || !ok || f < 0.0 || f > 100.0 {
		return WriteResult{}, errors.New("ZXQ 阀门开度需为 0–100 的百分比")
	}
	steps := int(math.Round(f * 10.0))
	target := float64(steps) / 10.0
	targetRaw := uint16(steps + 1999)

	// 步骤 A：读取当前远程/本地模式 (0x0000)
	var mode uint16
	var err error
	if guard == nil {
		mode, err = d.readRegU16(address, 0x0000)
		if err != nil {
			return WriteResult{}, err
		}
	} else {
		for attempt := 0; attempt < 2; attempt++ {
			if gErr := guard(); gErr != nil {
				return WriteResult{}, gErr
			}
			mode, err = d.readRegU16(address, 0x0000)
			if err == nil {
				break
			}
			var rto *serialbus.ReplyTimeoutError
			if errors.As(err, &rto) {
				if attempt == 0 {
					continue
				}
				return WriteResult{}, errors.New("阀门控制模式未读到，开度未发送")
			}
			return WriteResult{}, fmt.Errorf("读取阀门控制模式失败，开度未发送（%v）", err)
		}
	}

	// 步骤 B：若当前为本地模式(0)，先写入远程模式(1)
	if mode == 0 {
		modeReq := serialbus.RequestFrame(byte(address), 0x06, 0x0000, 0x0001)
		reply, err := d.tr.Exchange(modeReq, serialbus.ExchangeOptions{
			Timeout:            800 * time.Millisecond,
			MinGap:             SlowMCUMinGap,
			CrossStationMinGap: SlowMCUCrossStationGap,
			BeforeSend:         guard,
			ProtocolTag:        "zxq_valve_rtu",
		})
		if err != nil {
			var rto *serialbus.ReplyTimeoutError
			if errors.As(err, &rto) && guard != nil {
				if gErr := guard(); gErr != nil {
					return WriteResult{}, gErr
				}
				rbMode, rbErr := d.readRegU16(address, 0x0000)
				if rbErr != nil {
					return WriteResult{}, fmt.Errorf("远程模式未确认，开度未发送（%v）", rbErr)
				}
				if rbMode == 0 {
					return WriteResult{}, errors.New("阀门仍为本地模式，开度未发送")
				}
			} else {
				return WriteResult{}, fmt.Errorf("阀门切换远程模式失败，开度未发送（%v）", err)
			}
		} else if len(reply) == 5 && reply[1] == 0x86 {
			return WriteResult{}, fmt.Errorf("阀门切换远程模式失败，开度未发送（设备异常码 %d）", reply[2])
		} else if !bytes.Equal(reply, modeReq) {
			return WriteResult{}, errors.New("阀门切换远程模式失败，开度未发送（写入回执与请求不符）")
		}
	}

	// 步骤 C：写入目标开度 (0x0002 = steps + 1999)
	setReq := serialbus.RequestFrame(byte(address), 0x06, 0x0002, targetRaw)
	reply, err := d.tr.Exchange(setReq, serialbus.ExchangeOptions{
		Timeout:            800 * time.Millisecond,
		MinGap:             SlowMCUMinGap,
		CrossStationMinGap: SlowMCUCrossStationGap,
		BeforeSend:         guard,
		ProtocolTag:        "zxq_valve_rtu",
	})
	if err != nil {
		var rto *serialbus.ReplyTimeoutError
		if errors.As(err, &rto) && guard != nil {
			if gErr := guard(); gErr != nil {
				return WriteResult{}, gErr
			}
			rbRaw, rbErr := d.readRegU16(address, 0x0002)
			if rbErr != nil {
				return WriteResult{}, errors.New("开度已发送，设备未确认")
			}
			observed := math.Round(float64(int(rbRaw)-1999)) / 10.0
			if observed < -2.0 || observed > 100.0 {
				return WriteResult{}, errors.New("开度已发送，设备返回的设定值超出有效范围")
			}
			if rbRaw != targetRaw {
				return WriteResult{}, fmt.Errorf("设备设定读回 %g%%，与本次目标不一致", observed)
			}
			return WriteResult{
				Message:           fmt.Sprintf("设备设定读回 %g%%，与本次目标一致", observed),
				RegisterConfirmed: false,
				FeedbackConfirmed: false,
				Commanded:         target,
				DeviceSetpoint:    &observed,
				Simulation:        false,
			}, nil
		}
		var exc *serialbus.ModbusExceptionResponse
		if errors.As(err, &exc) {
			return WriteResult{}, fmt.Errorf("阀门拒绝开度设定（%v）", err)
		}
		return WriteResult{}, fmt.Errorf("开度设定未确认（%v）", err)
	}
	if len(reply) == 5 && reply[1] == 0x86 {
		return WriteResult{}, fmt.Errorf("阀门拒绝开度设定（设备异常码 %d）", reply[2])
	}
	if !bytes.Equal(reply, setReq) {
		return WriteResult{}, errors.New("开度设定未确认（写入回执与请求不符）")
	}
	return WriteResult{
		Message:           fmt.Sprintf("设备已应答开度设定 %g%%", target),
		RegisterConfirmed: true,
		FeedbackConfirmed: false,
		Commanded:         target,
		Simulation:        false,
	}, nil
}
