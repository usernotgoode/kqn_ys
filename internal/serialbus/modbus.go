package serialbus

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// ModbusExceptionResponse 表示 Modbus 从站返回的异常帧（功能码 | 0x80）。
type ModbusExceptionResponse struct {
	Code byte
}

func (e *ModbusExceptionResponse) Error() string {
	return fmt.Sprintf("设备异常码 %d", e.Code)
}

type ReplyTimeoutError struct {
	Message string
	Detail  string
}

func (e *ReplyTimeoutError) Error() string {
	if e.Detail != "" {
		return e.Message + "（" + e.Detail + "）"
	}
	return e.Message
}

// CRC16 计算标准 Modbus RTU CRC-16（初值 0xFFFF，反射多项式 0xA001，2 字节小端返回）。
func CRC16(data []byte) [2]byte {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = (crc >> 1) ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return [2]byte{byte(crc & 0xFF), byte(crc >> 8)}
}

func VerifyCRC16(frame []byte) bool {
	if len(frame) < 3 {
		return false
	}
	c := CRC16(frame[:len(frame)-2])
	return frame[len(frame)-2] == c[0] && frame[len(frame)-1] == c[1]
}

// RequestFrame 构造标准 8 字节 Modbus RTU 请求帧（读寄存器/线圈或写单寄存器/线圈）。
func RequestFrame(address, function byte, register, value uint16) []byte {
	buf := make([]byte, 8)
	buf[0] = address
	buf[1] = function
	binary.BigEndian.PutUint16(buf[2:4], register)
	binary.BigEndian.PutUint16(buf[4:6], value)
	crc := CRC16(buf[:6])
	buf[6] = crc[0]
	buf[7] = crc[1]
	return buf
}

// MatchingModbusReply 在接收流 buffer 中滑动窗口匹配指定 request 的有效应答，过滤回显与总线毛刺。
func MatchingModbusReply(buffer, request []byte) []byte {
	if len(request) < 6 || len(buffer) < 5 {
		return nil
	}
	reqAddr := request[0]
	reqFunc := request[1]

	for offset := 0; offset <= len(buffer)-5; offset++ {
		frame := buffer[offset:]
		if frame[0] != reqAddr {
			continue
		}
		var size int
		if frame[1] == (reqFunc | 0x80) {
			size = 5
		} else if frame[1] == reqFunc {
			switch reqFunc {
			case 0x05, 0x06, 0x10:
				size = 8
			case 0x01, 0x02:
				qty := int(binary.BigEndian.Uint16(request[4:6]))
				count := (qty + 7) / 8
				if int(frame[2]) != count {
					continue
				}
				size = count + 5
			case 0x03, 0x04:
				qty := int(binary.BigEndian.Uint16(request[4:6]))
				count := qty * 2
				if int(frame[2]) != count {
					continue
				}
				size = count + 5
			default:
				continue
			}
		} else {
			continue
		}

		if len(frame) < size {
			continue
		}
		candidate := frame[:size]
		if !VerifyCRC16(candidate) {
			continue
		}
		// 0x05 / 0x06 正常响应必须全帧精确匹配请求（注意若总线上有物理回显，应由双工控制保证无自发自收；此处与原逻辑一致）
		if (reqFunc == 0x05 || reqFunc == 0x06) && candidate[1] == reqFunc {
			if !bytes.Equal(candidate, request) {
				continue
			}
		}
		if reqFunc == 0x10 && candidate[1] == reqFunc {
			if !bytes.Equal(candidate[:6], request[:6]) {
				continue
			}
		}
		out := make([]byte, len(candidate))
		copy(out, candidate)
		return out
	}
	return nil
}

// ReadRegisters 发送 0x03 / 0x04 读寄存器请求并校验返回 count*2 字节数据域。
func ReadRegisters(tr Transport, address, function byte, register, count uint16, opts ExchangeOptions) ([]byte, error) {
	req := RequestFrame(address, function, register, count)
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultResponseTimeout
	}
	reply, err := tr.Exchange(req, opts)
	if err != nil {
		return nil, err
	}
	if len(reply) < 5 || !VerifyCRC16(reply) || reply[0] != address {
		return nil, errors.New("设备响应校验失败")
	}
	if reply[1] == (function | 0x80) {
		if len(reply) != 5 {
			return nil, errors.New("设备异常响应长度错误")
		}
		return nil, &ModbusExceptionResponse{Code: reply[2]}
	}
	expectedBytes := int(count) * 2
	if reply[1] != function || int(reply[2]) != expectedBytes || len(reply) != expectedBytes+5 {
		return nil, errors.New("设备响应功能码或数据长度错误")
	}
	data := make([]byte, expectedBytes)
	copy(data, reply[3:len(reply)-2])
	return data, nil
}
