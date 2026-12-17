package protocols

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"ihmeng.cn/linux-client/internal/serialbus"
)

// RelayDriver 统一承载品全微 8DO、中盛 4DI4DO 与中盛 8DI8DO 继电器协议。
type RelayDriver struct {
	tr           serialbus.Transport
	protocolTag  string
	outputCount  int
	inputCount   int
	modeBase     uint16
	packedInputs bool
	scope        string
}

// 7. 品全微8路输出继电器 (pqw_8do_rtu)
func NewPqwRelayDriver(tr serialbus.Transport) *RelayDriver {
	return &RelayDriver{
		tr:          tr,
		protocolTag: "pqw_8do_rtu",
		outputCount: 8,
		inputCount:  0,
		modeBase:    0x0000,
		scope:       "relay_coil",
	}
}

// 8. 中盛4路输入4路输出继电器 (zhongsheng_4di4do_rtu)
func NewZhongsheng4DI4DODriver(tr serialbus.Transport) *RelayDriver {
	return &RelayDriver{
		tr:          tr,
		protocolTag: "zhongsheng_4di4do_rtu",
		outputCount: 4,
		inputCount:  4,
		modeBase:    0x0096,
		scope:       "io_module",
	}
}

// 9. 中盛8路输入8路输出继电器 (zhongsheng_8di8do_rtu)
func NewZhongsheng8DI8DODriver(tr serialbus.Transport, packedInputs bool) *RelayDriver {
	return &RelayDriver{
		tr:           tr,
		protocolTag:  "zhongsheng_8di8do_rtu",
		outputCount:  8,
		inputCount:   8,
		modeBase:     0x0096,
		packedInputs: packedInputs,
		scope:        "io_module",
	}
}

func (d *RelayDriver) readCoils(address int) (map[string]any, error) {
	req := serialbus.RequestFrame(byte(address), 0x01, 0x0000, uint16(d.outputCount))
	reply, err := d.tr.Exchange(req, serialbus.ExchangeOptions{ProtocolTag: d.protocolTag})
	if err != nil {
		return nil, err
	}
	if len(reply) == 5 && reply[0] == byte(address) && reply[1] == 0x81 && serialbus.VerifyCRC16(reply) {
		return nil, fmt.Errorf("继电器异常码 %d", reply[2])
	}
	if len(reply) != 6 || reply[0] != byte(address) || reply[1] != 0x01 || reply[2] != 0x01 || !serialbus.VerifyCRC16(reply) {
		return nil, errors.New("继电器线圈响应校验失败")
	}
	vals := make(map[string]any, d.outputCount+d.inputCount)
	bits := reply[3]
	for i := 1; i <= d.outputCount; i++ {
		vals[fmt.Sprintf("output:%d", i)] = (bits & (1 << (i - 1))) != 0
	}
	return vals, nil
}

func (d *RelayDriver) readDiscreteInputRegs(address int, vals map[string]any) error {
	data, err := serialbus.ReadRegisters(d.tr, byte(address), 0x04, 0x0000, uint16(d.inputCount), serialbus.ExchangeOptions{ProtocolTag: d.protocolTag})
	if err != nil {
		return err
	}
	for i := 0; i < d.inputCount; i++ {
		v := binary.BigEndian.Uint16(data[i*2 : i*2+2])
		if v != 0 && v != 1 {
			return errors.New("继电器输入状态值不正确")
		}
		vals[fmt.Sprintf("input:%d", i+1)] = (v == 1)
	}
	return nil
}

func (d *RelayDriver) Read(address int) (serialbus.DeviceReading, error) {
	if address < 1 || address > 247 {
		return serialbus.DeviceReading{}, errors.New("继电器站号无效")
	}

	// 中盛 8DI8DO 优先尝试 0x0032 打包输入寄存器 + 0x03 保持寄存器输出；异常码 1/2 自动回退标准线圈+离散寄存器
	if d.inputCount == 8 && d.outputCount == 8 && d.packedInputs {
		inData, err := serialbus.ReadRegisters(d.tr, byte(address), 0x04, 0x0032, 1, serialbus.ExchangeOptions{ProtocolTag: d.protocolTag})
		if err != nil {
			var mex *serialbus.ModbusExceptionResponse
			if errors.As(err, &mex) && (mex.Code == 1 || mex.Code == 2) {
				goto fallbackStandard
			}
			return serialbus.DeviceReading{}, err
		}
		outData, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, 0x0000, 8, serialbus.ExchangeOptions{ProtocolTag: d.protocolTag})
		if err != nil {
			return serialbus.DeviceReading{}, err
		}
		vals := make(map[string]any, 16)
		inBits := binary.BigEndian.Uint16(inData)
		for i := 0; i < 8; i++ {
			ov := binary.BigEndian.Uint16(outData[i*2 : i*2+2])
			if ov != 0 && ov != 1 {
				return serialbus.DeviceReading{}, errors.New("继电器输出状态值不正确")
			}
			vals[fmt.Sprintf("output:%d", i+1)] = (ov == 1)
			vals[fmt.Sprintf("input:%d", i+1)] = (inBits & (1 << i)) != 0
		}
		return serialbus.DeviceReading{
			Quality:           "good",
			Values:            vals,
			FeedbackConfirmed: true,
			FeedbackScope:     d.scope,
		}, nil
	}

fallbackStandard:
	vals, err := d.readCoils(address)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	if d.inputCount > 0 {
		if err := d.readDiscreteInputRegs(address, vals); err != nil {
			return serialbus.DeviceReading{}, err
		}
	}
	return serialbus.DeviceReading{
		Quality:           "good",
		Values:            vals,
		FeedbackConfirmed: true,
		FeedbackScope:     d.scope,
	}, nil
}

func (d *RelayDriver) Write(address int, capability string, value any, guard func() error) (WriteResult, error) {
	bVal, isBool := value.(bool)
	if !isBool || !strings.HasPrefix(capability, "output:") {
		return WriteResult{}, errors.New("继电器输出通道或开关值不正确")
	}
	chNum, err := strconv.Atoi(strings.TrimPrefix(capability, "output:"))
	if err != nil || chNum < 1 || chNum > d.outputCount {
		return WriteResult{}, errors.New("继电器输出通道或开关值不正确")
	}
	ch := uint16(chNum - 1)

	// 前置检查通道必须处于普通模式(0)，严禁在延时/闪烁模式下误动作或静默改写模块模式
	modeBytes, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, d.modeBase+ch, 1, serialbus.ExchangeOptions{
		BeforeSend:  guard,
		ProtocolTag: d.protocolTag,
	})
	if err != nil {
		return WriteResult{}, err
	}
	if binary.BigEndian.Uint16(modeBytes) != 0 {
		return WriteResult{}, errors.New("继电器通道不是普通模式，请核对模块设置")
	}

	var coilVal uint16 = 0x0000
	if bVal {
		coilVal = 0xFF00
	}
	req := serialbus.RequestFrame(byte(address), 0x05, ch, coilVal)
	reply, err := d.tr.Exchange(req, serialbus.ExchangeOptions{
		BeforeSend:  guard,
		ProtocolTag: d.protocolTag,
	})
	if err != nil {
		return WriteResult{}, err
	}
	if !bytes.Equal(reply, req) {
		return WriteResult{}, errors.New("继电器未确认写入，请查看输出反馈后再操作")
	}
	return WriteResult{
		Message:           "继电器已接收指令",
		RegisterConfirmed: true,
		FeedbackConfirmed: false,
		Commanded:         bVal,
		Simulation:        false,
	}, nil
}
