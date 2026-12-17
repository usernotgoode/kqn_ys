package protocols

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"ihmeng.cn/linux-client/internal/serialbus"
)

type mockTransport struct {
	handler func(req []byte) ([]byte, error)
}

func (m *mockTransport) Exchange(req []byte, _ serialbus.ExchangeOptions) ([]byte, error) {
	return m.handler(req)
}
func (m *mockTransport) SupportsMinGap() bool { return true }
func (m *mockTransport) Baudrate() int        { return 9600 }
func (m *mockTransport) FrameBits() int       { return 10 }
func (m *mockTransport) Close() error         { return nil }

func appendModbusCRC(body []byte) []byte {
	c := serialbus.CRC16(body)
	return append(body, c[0], c[1])
}

func TestWideLCDFlowFloat32CDAB(t *testing.T) {
	// 2.625 -> IEEE754 BE: 0x40280000 -> AB=0x4028, CD=0x0000 -> CDAB 线上顺序: 00 00 40 28
	var abcd [4]byte
	binary.BigEndian.PutUint32(abcd[:], math.Float32bits(2.625))
	tr := &mockTransport{
		handler: func(req []byte) ([]byte, error) {
			if req[0] != 10 || req[1] != 0x03 {
				t.Fatalf("unexpected req: %x", req)
			}
			body := []byte{10, 0x03, 0x04, abcd[2], abcd[3], abcd[0], abcd[1]}
			return appendModbusCRC(body), nil
		},
	}
	drv := &WideLCDFlowDriver{tr: tr}
	res, err := drv.Read(10)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if res.Values["flow"] != 2.625 {
		t.Fatalf("expected 2.625, got %v", res.Values["flow"])
	}
}

func TestZXQValveRemoteSwitchAndWrite(t *testing.T) {
	mode := uint16(0) // 初始本地模式
	setpoint := uint16(1999)
	tr := &mockTransport{
		handler: func(req []byte) ([]byte, error) {
			fn := req[1]
			reg := binary.BigEndian.Uint16(req[2:4])
			val := binary.BigEndian.Uint16(req[4:6])
			if fn == 0x03 && reg == 0x0000 {
				return appendModbusCRC([]byte{7, 0x03, 0x02, byte(mode >> 8), byte(mode)}), nil
			}
			if fn == 0x06 && reg == 0x0000 {
				mode = val
				return req, nil
			}
			if fn == 0x06 && reg == 0x0002 {
				setpoint = val
				return req, nil
			}
			if fn == 0x03 && reg == 0x0001 {
				return appendModbusCRC([]byte{7, 0x03, 0x02, byte(setpoint >> 8), byte(setpoint)}), nil
			}
			t.Fatalf("unexpected frame: %x", req)
			return nil, nil
		},
	}
	drv := &ZXQValveDriver{tr: tr}
	wr, err := drv.Write(7, "opening", 35.5, nil)
	if err != nil || !wr.RegisterConfirmed {
		t.Fatalf("write failed: %v", err)
	}
	if mode != 1 || setpoint != 1999+355 {
		t.Fatalf("unexpected mode=%d setpoint=%d", mode, setpoint)
	}
	rd, err := drv.Read(7)
	if err != nil || rd.Values["opening"] != 35.5 {
		t.Fatalf("readback mismatch: %v %v", rd, err)
	}
}

func TestOnbonFrameEncodeDecodeAndGlyphs(t *testing.T) {
	pkt := onbonBuildPing(1)
	dst, src, card, data, err := onbonDecodeFrame(pkt)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if dst != 1 || src != 0x8000 || card != onbonDevTypeBX6E || !bytes.Equal(data, []byte{0x01, 0xA2, 0x00, 0x00, 0x00}) {
		t.Fatalf("header mismatch: dst=%d src=%x card=%x data=%x", dst, src, card, data)
	}
	bmp, err := onbonScreenBitmap([]string{"高温棚:50.2℃ 92%", "低温棚:26.3℃ 84%", "进棚:12-12 09:00", "预计出棚:17:00"})
	if err != nil || len(bmp) != 1280 {
		t.Fatalf("bitmap render failed: len=%d err=%v", len(bmp), err)
	}
}

func TestZhongshengRelayModeGuard(t *testing.T) {
	// 若 0x0096 模式寄存器非 0，必须拒绝写线圈
	tr := &mockTransport{
		handler: func(req []byte) ([]byte, error) {
			reg := binary.BigEndian.Uint16(req[2:4])
			if req[1] == 0x03 && reg == 0x0096 {
				return appendModbusCRC([]byte{2, 0x03, 0x02, 0x00, 0x01}), nil // 模式1
			}
			t.Fatalf("unexpected write when mode!=0: %x", req)
			return nil, nil
		},
	}
	drv := NewZhongsheng4DI4DODriver(tr)
	if _, err := drv.Write(2, "output:1", true, nil); err == nil {
		t.Fatal("expected mode!=0 rejection")
	}
}

func TestReferenceTHNegativeTempAndCondensationClamp(t *testing.T) {
	var rawH, rawT uint16
	tr := &mockTransport{
		handler: func(req []byte) ([]byte, error) {
			reg := binary.BigEndian.Uint16(req[2:4])
			val := rawH
			if reg == 0x0001 {
				val = rawT
			}
			return appendModbusCRC([]byte{req[0], 0x03, 0x02, byte(val >> 8), byte(val)}), nil
		},
	}
	drv := &ReferenceTHDriver{tr: tr}

	// 零下 -0.1°C (0xFFFF) + 凝露 103.5% -> 温度 -0.1，湿度钳位 100.0
	rawH = 1035
	rawT = 0xFFFF
	rd, err := drv.Read(1)
	if err != nil {
		t.Fatalf("expected valid negative temp & condensation clamp, err=%v", err)
	}
	if rd.Values["temperature"] != -0.1 || rd.Values["humidity"] != 100.0 {
		t.Fatalf("unexpected values: %+v", rd.Values)
	}

	// 温度低于 -20.0°C (-20.5°C -> -205) 报错
	rawH = 500
	neg := int16(-205)
	rawT = uint16(neg)
	if _, err := drv.Read(1); err == nil {
		t.Fatal("expected out-of-range temperature error below -20C")
	}

	// 湿度高于 105.0% 报错
	rawH = 1055
	rawT = 250
	if _, err := drv.Read(1); err == nil {
		t.Fatal("expected out-of-range humidity error above 105%")
	}
}

func TestZXQValveMicroNegativeZeroClamp(t *testing.T) {
	rawVal := uint16(1998) // -0.1% -> 0.0%
	tr := &mockTransport{
		handler: func(req []byte) ([]byte, error) {
			return appendModbusCRC([]byte{7, 0x03, 0x02, byte(rawVal >> 8), byte(rawVal & 0xFF)}), nil
		},
	}
	drv := &ZXQValveDriver{tr: tr}
	rd, err := drv.Read(7)
	if err != nil || rd.Values["opening"] != 0.0 {
		t.Fatalf("expected opening clamped to 0.0, got %+v err=%v", rd, err)
	}
	// raw=1978 -> -2.1% -> 必须判越界报错
	rawVal = 1978
	if _, err := drv.Read(7); err == nil {
		t.Fatal("expected out-of-range error for opening < -2.0%")
	}
}

func TestDinRailEnergyMeterPrimaryAndSecondaryFallback(t *testing.T) {
	// 1. 一次侧读取（电流/功率统一 × 0.01，13 项标准键名，FeedbackConfirmed=false）
	trPrimary := &mockTransport{
		handler: func(req []byte) ([]byte, error) {
			reg := binary.BigEndian.Uint16(req[2:4])
			cnt := binary.BigEndian.Uint16(req[4:6])
			if reg == 0x0208 && cnt == 4 {
				buf := make([]byte, 8)
				binary.BigEndian.PutUint64(buf, 123456) // 1234.56 kWh
				return appendModbusCRC(append([]byte{1, 0x03, 8}, buf...)), nil
			}
			if reg == 0x031D && cnt == 20 {
				buf := make([]byte, 40)
				binary.BigEndian.PutUint32(buf[0:4], 2205)  // Ua 220.5V
				binary.BigEndian.PutUint32(buf[4:8], 2210)  // Ub 221.0V
				binary.BigEndian.PutUint32(buf[8:12], 2198) // Uc 219.8V
				binary.BigEndian.PutUint32(buf[12:16], 1250) // Ia 12.50A (×0.01)
				binary.BigEndian.PutUint32(buf[36:40], 845)  // P_total 8.45kW (×0.01)
				return appendModbusCRC(append([]byte{1, 0x03, 40}, buf...)), nil
			}
			if reg == 0x0312 && cnt == 5 {
				buf := make([]byte, 10)
				binary.BigEndian.PutUint16(buf[6:8], 985)  // PF 0.985
				binary.BigEndian.PutUint16(buf[8:10], 5000) // 50.00 Hz
				return appendModbusCRC(append([]byte{1, 0x03, 10}, buf...)), nil
			}
			t.Fatalf("unexpected primary req reg=%#x cnt=%d", reg, cnt)
			return nil, nil
		},
	}
	drvP := &DinRailEnergyMeterDriver{tr: trPrimary}
	rdP, err := drvP.Read(1)
	if err != nil {
		t.Fatalf("primary read err=%v", err)
	}
	if rdP.FeedbackConfirmed {
		t.Fatalf("expected FeedbackConfirmed=false")
	}
	if rdP.Values["total_energy"] != 1234.56 || rdP.Values["current_a"] != 12.5 || rdP.Values["active_power"] != 8.45 || rdP.Values["frequency"] != 50.0 {
		t.Fatalf("primary mismatch: %+v", rdP.Values)
	}

	// 2. 直通表一次侧返回 0x02 异常码 -> 自动回退二次侧（0x0000 读 2 寄存器 uint32）
	trSec := &mockTransport{
		handler: func(req []byte) ([]byte, error) {
			reg := binary.BigEndian.Uint16(req[2:4])
			cnt := binary.BigEndian.Uint16(req[4:6])
			if reg == 0x0208 {
				return appendModbusCRC([]byte{1, 0x83, 0x02}), nil
			}
			if reg == 0x0000 && cnt == 2 {
				buf := make([]byte, 4)
				binary.BigEndian.PutUint32(buf, 0x0012D687) // 12345.67 kWh
				return appendModbusCRC(append([]byte{1, 0x03, 4}, buf...)), nil
			}
			if reg == 0x0300 && cnt == 10 {
				buf := make([]byte, 20)
				binary.BigEndian.PutUint16(buf[0:2], 2220) // Ua 222.0V
				binary.BigEndian.PutUint16(buf[6:8], 150)  // Ia 1.50A (×0.01)
				binary.BigEndian.PutUint16(buf[18:20], 32) // P_total 0.32kW (×0.01)
				return appendModbusCRC(append([]byte{1, 0x03, 20}, buf...)), nil
			}
			if reg == 0x0312 && cnt == 5 {
				buf := make([]byte, 10)
				binary.BigEndian.PutUint16(buf[6:8], 990)
				binary.BigEndian.PutUint16(buf[8:10], 5001)
				return appendModbusCRC(append([]byte{1, 0x03, 10}, buf...)), nil
			}
			t.Fatalf("unexpected secondary req reg=%#x cnt=%d", reg, cnt)
			return nil, nil
		},
	}
	drvS := &DinRailEnergyMeterDriver{tr: trSec}
	rdS, err := drvS.Read(1)
	if err != nil {
		t.Fatalf("secondary fallback err=%v", err)
	}
	if rdS.Values["total_energy"] != 12345.67 || rdS.Values["current_a"] != 1.5 || rdS.Values["active_power"] != 0.32 {
		t.Fatalf("secondary mismatch: %+v", rdS.Values)
	}
}
