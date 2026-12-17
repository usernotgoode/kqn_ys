package protocols

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"ihmeng.cn/linux-client/internal/serialbus"
)

//go:embed assets/led-glyphs.json
var ledGlyphsJSON []byte

type glyphDef struct {
	Width int      `json:"width"`
	Rows  []uint32 `json:"rows"`
}

var (
	glyphOnce sync.Once
	glyphMap  map[string]glyphDef
)

func loadGlyphs() map[string]glyphDef {
	glyphOnce.Do(func() {
		var wrapper struct {
			Glyphs map[string]glyphDef `json:"glyphs"`
		}
		_ = json.Unmarshal(ledGlyphsJSON, &wrapper)
		glyphMap = wrapper.Glyphs
	})
	return glyphMap
}

// ============================================================================
// 11. 仰邦 BX-6E1X 6代串口 LED 显示屏 (onbon_bx6_serial)
// ============================================================================

var onbonPreamble = []byte{0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5}

const onbonDevTypeBX6E uint16 = 0x0474

// OnbonCRC16: CRC-16/ARC (初值 0x0000，反射多项式 0xA001)，与 Modbus 初值 0xFFFF 不同！
func OnbonCRC16(data []byte) uint16 {
	var crc uint16 = 0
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
	return crc
}

func onbonEscape(data []byte) []byte {
	out := make([]byte, 0, len(data)+16)
	for _, b := range data {
		switch b {
		case 0xA5:
			out = append(out, 0xA6, 0x02)
		case 0xA6:
			out = append(out, 0xA6, 0x01)
		case 0x5A:
			out = append(out, 0x5B, 0x02)
		case 0x5B:
			out = append(out, 0x5B, 0x01)
		default:
			out = append(out, b)
		}
	}
	return out
}

func onbonFrame(dst, devType uint16, data []byte) []byte {
	header := make([]byte, 16)
	binary.LittleEndian.PutUint16(header[0:2], dst)
	binary.LittleEndian.PutUint16(header[2:4], 0x8000)
	header[4] = 0xF0
	header[5] = 0x00
	binary.LittleEndian.PutUint16(header[6:8], devType)
	// header[8:12] 保留 0
	binary.LittleEndian.PutUint32(header[12:16], uint32(len(data)))

	body := make([]byte, 0, 16+len(data)+2)
	body = append(body, header...)
	body = append(body, data...)
	crc := OnbonCRC16(body)
	var crcBytes [2]byte
	binary.LittleEndian.PutUint16(crcBytes[:], crc)
	escaped := onbonEscape(append(body, crcBytes[:]...))

	pkt := make([]byte, 0, 8+len(escaped)+1)
	pkt = append(pkt, onbonPreamble...)
	pkt = append(pkt, escaped...)
	pkt = append(pkt, 0x5A)
	return pkt
}

func onbonBuildPing(dst uint16) []byte {
	return onbonFrame(dst, onbonDevTypeBX6E, []byte{0x01, 0xA2, 0x00, 0x00, 0x00})
}

func onbonBuildDeleteAll(dst uint16) []byte {
	return onbonFrame(dst, onbonDevTypeBX6E, []byte{0x01, 0xA7, 0x01, 0x01, 0x00, 0xFF})
}

func onbonBuildArea(dst uint16, x, y, w, h uint16, bitmap []byte) []byte {
	head := make([]byte, 12)
	head[0] = 0x00 // areaId
	head[1] = 0x01 // RunMode=1
	binary.LittleEndian.PutUint16(head[2:4], 60)
	head[4] = 0x01 // RelateAllPro=1
	binary.LittleEndian.PutUint16(head[5:7], 0)
	head[7] = 0x01 // ImmePlay=1

	content := make([]byte, 21)
	content[0] = 0x10 // 图文区
	binary.LittleEndian.PutUint16(content[1:3], x)
	binary.LittleEndian.PutUint16(content[3:5], y)
	binary.LittleEndian.PutUint16(content[5:7], w)
	binary.LittleEndian.PutUint16(content[7:9], h)
	content[11] = 101 // Transparency
	binary.LittleEndian.PutUint16(content[19:21], 1) // PageNum=1

	page := make([]byte, 30)
	binary.LittleEndian.PutUint32(page[0:4], 26) // PageDataLen=26
	page[5] = 0x01                               // DisplayMode=1
	page[10] = 0x01                              // RepeatTime=1
	binary.LittleEndian.PutUint16(page[11:13], w)
	binary.LittleEndian.PutUint32(page[26:30], uint32(len(bitmap)))

	area := make([]byte, 0, 63)
	area = append(area, head...)
	area = append(area, content...)
	area = append(area, page...)

	rest := make([]byte, 6+len(area)+len(bitmap))
	binary.LittleEndian.PutUint16(rest[0:2], 1)
	binary.LittleEndian.PutUint32(rest[2:6], uint32(len(area)))
	copy(rest[6:], area)
	copy(rest[6+len(area):], bitmap)

	data := make([]byte, 5+len(rest))
	data[0], data[1], data[2] = 0x01, 0xA7, 0x00
	binary.LittleEndian.PutUint16(data[3:5], uint16(len(rest)))
	copy(data[5:], rest)

	return onbonFrame(dst, onbonDevTypeBX6E, data)
}

func onbonDecodeFrame(packet []byte) (dst, src, card uint16, data []byte, err error) {
	if len(packet) < 10 || !bytes.HasPrefix(packet, onbonPreamble) || packet[len(packet)-1] != 0x5A {
		return 0, 0, 0, nil, errors.New("LED应答帧不完整")
	}
	encoded := packet[8 : len(packet)-1]
	raw := make([]byte, 0, len(encoded))
	for i := 0; i < len(encoded); {
		b := encoded[i]
		if b == 0xA6 || b == 0x5B {
			if i+1 >= len(encoded) {
				return 0, 0, 0, nil, errors.New("LED应答转义无效")
			}
			n := encoded[i+1]
			if b == 0xA6 && n == 1 {
				raw = append(raw, 0xA6)
			} else if b == 0xA6 && n == 2 {
				raw = append(raw, 0xA5)
			} else if b == 0x5B && n == 1 {
				raw = append(raw, 0x5B)
			} else if b == 0x5B && n == 2 {
				raw = append(raw, 0x5A)
			} else {
				return 0, 0, 0, nil, errors.New("LED应答转义无效")
			}
			i += 2
		} else {
			if b == 0xA5 || b == 0x5A {
				return 0, 0, 0, nil, errors.New("LED应答含未转义数据")
			}
			raw = append(raw, b)
			i++
		}
	}
	if len(raw) < 18 {
		return 0, 0, 0, nil, errors.New("LED应答长度不足")
	}
	gotCRC := binary.LittleEndian.Uint16(raw[len(raw)-2:])
	if OnbonCRC16(raw[:len(raw)-2]) != gotCRC {
		return 0, 0, 0, nil, errors.New("LED应答校验失败")
	}
	dst = binary.LittleEndian.Uint16(raw[0:2])
	src = binary.LittleEndian.Uint16(raw[2:4])
	ver := raw[4]
	resv := raw[5]
	card = binary.LittleEndian.Uint16(raw[6:8])
	size := int(binary.LittleEndian.Uint32(raw[12:16]))
	if ver != 0xF0 || resv != 0 || size != len(raw)-18 {
		return 0, 0, 0, nil, errors.New("LED应答头或长度无效")
	}
	return dst, src, card, raw[16 : len(raw)-2], nil
}

func matchingOnbonReply(buffer, request []byte) []byte {
	reqAddr, _, reqCard, reqCmd, err := onbonDecodeFrame(request)
	if err != nil || len(reqCmd) < 3 {
		return nil
	}
	start := 0
	for start < len(buffer) {
		idx := bytes.Index(buffer[start:], onbonPreamble)
		if idx < 0 {
			return nil
		}
		pStart := start + idx
		endIdx := bytes.IndexByte(buffer[pStart+8:], 0x5A)
		if endIdx < 0 {
			return nil
		}
		pkt := buffer[pStart : pStart+8+endIdx+1]
		dst, src, rCard, data, dErr := onbonDecodeFrame(pkt)
		if dErr == nil && dst == 0x8000 && src == reqAddr && rCard == reqCard && len(data) >= 9 && data[0] == 0 {
			cmdPair := data[1:3]
			validAck := bytes.Equal(cmdPair, []byte{0xA0, 0x00}) ||
				bytes.Equal(cmdPair, []byte{0xA0, 0x01}) ||
				bytes.Equal(cmdPair, []byte{0xA0, 0x80}) ||
				bytes.Equal(cmdPair, []byte{0xA0, 0x81}) ||
				bytes.Equal(cmdPair, []byte{reqCmd[1], reqCmd[2] | 0x80})
			tailLen := int(binary.LittleEndian.Uint16(data[7:9]))
			if validAck && tailLen == len(data)-9 {
				out := make([]byte, len(pkt))
				copy(out, pkt)
				return out
			}
		}
		start = pStart + 1
	}
	return nil
}

func onbonScreenBitmap(lines []string) ([]byte, error) {
	if len(lines) != 4 {
		return nil, errors.New("LED内容必须为四行")
	}
	canvas := bytes.Repeat([]byte{0xFF}, 1280)
	letters := loadGlyphs()
	for lineNo, line := range lines {
		width := 0
		for _, ch := range line {
			g, ok := letters[string(ch)]
			if !ok {
				return nil, fmt.Errorf("LED字库缺少字符: %c", ch)
			}
			width += g.Width
		}
		if width > 160 {
			return nil, errors.New("LED内容超出屏宽")
		}
		x := (160 - width) / 2
		for _, ch := range line {
			g := letters[string(ch)]
			for y, row := range g.Rows {
				for dx := 0; dx < g.Width; dx++ {
					if (row & (1 << (g.Width - 1 - dx))) != 0 {
						byteIdx := (lineNo*16+y)*20 + (x+dx)/8
						bitMask := byte(0x80 >> ((x + dx) % 8))
						canvas[byteIdx] &^= bitMask
					}
				}
			}
			x += g.Width
		}
	}
	// 每 4 字节反序
	out := make([]byte, 1280)
	for i := 0; i < 1280; i += 4 {
		out[i] = canvas[i+3]
		out[i+1] = canvas[i+2]
		out[i+2] = canvas[i+1]
		out[i+3] = canvas[i]
	}
	return out, nil
}

type OnbonDisplayDriver struct {
	tr          serialbus.Transport
	initialized bool
	nextAttempt float64
	lastContent []string
	lastFull    float64
	lastComm    float64
	cached      serialbus.DeviceReading
}

func NewOnbonDisplayDriver(tr serialbus.Transport) *OnbonDisplayDriver {
	return &OnbonDisplayDriver{
		tr:       tr,
		lastFull: math.Inf(-1),
		lastComm: math.Inf(-1),
		cached:   serialbus.DeviceReading{Quality: "unavailable", Values: map[string]any{}},
	}
}

func sameLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (d *OnbonDisplayDriver) Read(int) (serialbus.DeviceReading, error) {
	return d.cached.Clone(), nil
}

func (d *OnbonDisplayDriver) ReadDisplay(address int, nowMono float64, lines []string, _ map[string]*float64, deferHeavy bool) (serialbus.DeviceReading, bool, error) {
	if nowMono < d.nextAttempt {
		return d.cached.Clone(), false, nil
	}
	full := d.lastContent == nil || !sameLines(lines, d.lastContent) || (nowMono-d.lastFull >= 300.0)
	if deferHeavy && d.initialized && full {
		if nowMono-d.lastComm < 30.0 {
			d.nextAttempt = nowMono + 1.0
			return d.cached.Clone(), false, nil
		}
		full = false
	}
	d.nextAttempt = nowMono + 30.0

	var req []byte
	if !d.initialized {
		req = onbonBuildDeleteAll(uint16(address))
	} else if full {
		bmp, err := onbonScreenBitmap(lines)
		if err != nil {
			d.nextAttempt = nowMono + 5.0
			return serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}, false, err
		}
		req = onbonBuildArea(uint16(address), 0, 0, 160, 64, bmp)
	} else {
		req = onbonBuildPing(uint16(address))
	}

	reply, err := d.tr.Exchange(req, serialbus.ExchangeOptions{
		Timeout:     800 * time.Millisecond,
		BufferLimit: 4096,
		Matcher:     matchingOnbonReply,
		ProtocolTag: "onbon_bx6_serial",
	})
	if err != nil {
		d.nextAttempt = nowMono + 5.0
		d.lastContent = nil
		d.cached = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
		return d.cached.Clone(), true, err
	}
	_, _, _, data, dErr := onbonDecodeFrame(reply)
	if dErr != nil {
		d.nextAttempt = nowMono + 5.0
		d.lastContent = nil
		d.cached = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
		return d.cached.Clone(), true, dErr
	}
	status := binary.LittleEndian.Uint16(data[3:5])
	errCode := binary.LittleEndian.Uint16(data[5:7])
	if bytes.Equal(data[1:3], []byte{0xA0, 0x01}) || bytes.Equal(data[1:3], []byte{0xA0, 0x81}) || (status&1) != 0 || errCode != 0 {
		d.nextAttempt = nowMono + 5.0
		d.lastContent = nil
		d.cached = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
		return d.cached.Clone(), true, fmt.Errorf("LED拒绝显示指令（%04X/%04X）", status, errCode)
	}

	d.lastComm = nowMono
	var quality string
	if !d.initialized {
		d.initialized = true
		d.nextAttempt = nowMono
		quality = "unavailable"
	} else {
		quality = "good"
		if full {
			cp := make([]string, len(lines))
			copy(cp, lines)
			d.lastContent = cp
			d.lastFull = nowMono
		}
	}
	d.cached = serialbus.DeviceReading{
		Quality:       quality,
		Values:        map[string]any{},
		FeedbackScope: "display_ack",
	}
	return d.cached.Clone(), true, nil
}

func (d *OnbonDisplayDriver) Write(int, string, any, func() error) (WriteResult, error) {
	return WriteResult{}, errors.New("LED内容由系统统一更新")
}

// ============================================================================
// 12. 中量科技自定义字库串口字幕 (zhongliang_font_serial)
// ============================================================================

type zhongliangSent struct {
	text string
	at   float64
}

type ZhongliangFontDriver struct {
	tr         serialbus.Transport
	zones      []int
	nextZone   int
	retryAfter float64
	lastAck    float64
	sent       map[int]zhongliangSent
	cached     serialbus.DeviceReading
}

func NewZhongliangFontDriver(tr serialbus.Transport, zones []int) *ZhongliangFontDriver {
	if len(zones) == 0 {
		zones = []int{1, 2, 3, 4}
	}
	cp := make([]int, len(zones))
	copy(cp, zones)
	return &ZhongliangFontDriver{
		tr:      tr,
		zones:   cp,
		lastAck: math.Inf(-1),
		sent:    make(map[int]zhongliangSent),
		cached:  serialbus.DeviceReading{Quality: "unavailable", Values: map[string]any{}},
	}
}

func buildZhongliangTextFrame(address, zone int, text string) ([]byte, error) {
	if address < 1 || address > 247 {
		return nil, errors.New("LED设备地址或报文长度超限")
	}
	clean := strings.ReplaceAll(text, "—", "-")
	gbBytes, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(clean))
	if err != nil {
		return nil, fmt.Errorf("LED文字GB2312编码失败: %w", err)
	}
	payload := append([]byte{byte(zone), 16, 1, 0, 0, 1, 0}, gbBytes...)
	if len(payload) > 255 {
		return nil, errors.New("LED设备地址或报文长度超限")
	}
	frame := make([]byte, 0, 5+len(payload)+1)
	frame = append(frame, 0xF0, byte(address), 0xD1, 0x01, byte(len(payload)))
	frame = append(frame, payload...)
	var sum byte
	for _, b := range frame {
		sum += b
	}
	frame = append(frame, sum)
	return frame, nil
}

func matchingZhongliangOK(buffer, _ []byte) []byte {
	trimmed := bytes.Trim(buffer, "\r\n")
	if bytes.Equal(trimmed, []byte("OK")) {
		return []byte("OK")
	}
	return nil
}

func (d *ZhongliangFontDriver) Read(int) (serialbus.DeviceReading, error) {
	return d.cached.Clone(), nil
}

func (d *ZhongliangFontDriver) ReadDisplay(address int, nowMono float64, lines []string, _ map[string]*float64, _ bool) (serialbus.DeviceReading, bool, error) {
	if nowMono < d.retryAfter || len(d.zones) == 0 || len(lines) < len(d.zones) {
		return d.cached.Clone(), false, nil
	}
	chosen := -1
	for off := 0; off < len(d.zones); off++ {
		idx := (d.nextZone + off) % len(d.zones)
		prev, ok := d.sent[idx]
		if !ok || (prev.text != lines[idx] && nowMono-prev.at >= 30.0) || (nowMono-prev.at >= 300.0) {
			chosen = idx
			break
		}
	}
	if chosen < 0 {
		if nowMono-d.lastAck < 30.0 {
			return d.cached.Clone(), false, nil
		}
		chosen = d.nextZone
	}
	d.nextZone = (chosen + 1) % len(d.zones)

	req, err := buildZhongliangTextFrame(address, d.zones[chosen], lines[chosen])
	if err != nil {
		d.retryAfter = nowMono + 5.0
		d.cached = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
		return d.cached.Clone(), false, err
	}
	reply, err := d.tr.Exchange(req, serialbus.ExchangeOptions{
		Timeout:     800 * time.Millisecond,
		BufferLimit: 64,
		Matcher:     matchingZhongliangOK,
		ProtocolTag: "zhongliang_font_serial",
	})
	if err != nil || !bytes.Equal(reply, []byte("OK")) {
		d.retryAfter = nowMono + 5.0
		d.cached = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
		if err == nil {
			err = errors.New("LED未确认文字指令")
		}
		return d.cached.Clone(), true, err
	}
	d.lastAck = nowMono
	d.sent[chosen] = zhongliangSent{text: lines[chosen], at: nowMono}
	d.cached = serialbus.DeviceReading{
		Quality:       "good",
		Values:        map[string]any{},
		FeedbackScope: "display_ack",
	}
	return d.cached.Clone(), true, nil
}

func (d *ZhongliangFontDriver) Write(int, string, any, func() error) (WriteResult, error) {
	return WriteResult{}, errors.New("LED内容由系统统一更新")
}

// ============================================================================
// 13. 中量科技数字区 Modbus Float32/CDAB (zhongliang_float_rtu)
// ============================================================================

type zhongliangFloatChannel struct {
	key         string
	register    uint16
	retryAfter  float64
	lastWritten *[4]byte
}

type ZhongliangFloatDriver struct {
	tr         serialbus.Transport
	channels   []*zhongliangFloatChannel
	cursor     int
	lastGoodAt float64
	cached     serialbus.DeviceReading
}

func NewZhongliangFloatDriver(tr serialbus.Transport, register int) *ZhongliangFloatDriver {
	return NewZhongliangFloatDriverMulti(tr, register, nil, nil, nil)
}

func NewZhongliangFloatDriverMulti(tr serialbus.Transport, tempReg int, humReg, rearTempReg, rearHumReg *int) *ZhongliangFloatDriver {
	var chs []*zhongliangFloatChannel
	add := func(key string, reg int) {
		if reg >= 0 && reg <= 65534 {
			chs = append(chs, &zhongliangFloatChannel{key: key, register: uint16(reg)})
		}
	}
	if tempReg >= 0 && tempReg <= 65534 {
		add("temperature", tempReg)
	}
	if humReg != nil {
		add("humidity", *humReg)
	}
	if rearTempReg != nil {
		add("rear_temperature", *rearTempReg)
	}
	if rearHumReg != nil {
		add("rear_humidity", *rearHumReg)
	}
	if len(chs) == 0 {
		add("temperature", 14)
	}
	return &ZhongliangFloatDriver{
		tr:       tr,
		channels: chs,
		cached:   serialbus.DeviceReading{Quality: "unavailable", Values: map[string]any{}},
	}
}

func encodeFloat32BE(v float64) [4]byte {
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], math.Float32bits(float32(v)))
	return raw
}

func (d *ZhongliangFloatDriver) readFloatCDAB(address int, reg uint16) ([4]byte, float64, error) {
	data, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, reg, 2, serialbus.ExchangeOptions{
		Timeout:     800 * time.Millisecond,
		ProtocolTag: "zhongliang_float_rtu",
	})
	if err != nil {
		return [4]byte{}, 0, err
	}
	var abcd [4]byte
	abcd[0], abcd[1] = data[2], data[3]
	abcd[2], abcd[3] = data[0], data[1]
	val := float64(math.Float32frombits(binary.BigEndian.Uint32(abcd[:])))
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return [4]byte{}, 0, errors.New("LED温度读回无效")
	}
	return abcd, val, nil
}

func (d *ZhongliangFloatDriver) Read(int) (serialbus.DeviceReading, error) {
	return d.cached.Clone(), nil
}

func (d *ZhongliangFloatDriver) ReadDisplay(address int, nowMono float64, _ []string, floatVals map[string]*float64, deferHeavy bool) (serialbus.DeviceReading, bool, error) {
	if deferHeavy && d.cached.Quality == "good" && d.lastGoodAt > 0 && (nowMono-d.lastGoodAt) < 15.0 {
		return d.cached.Clone(), false, nil
	}
	hasAny := false
	for _, ch := range d.channels {
		if vp := floatVals[ch.key]; vp != nil && !math.IsNaN(*vp) && !math.IsInf(*vp, 0) && math.Abs(*vp) <= math.MaxFloat32 {
			hasAny = true
			break
		}
	}
	if !hasAny {
		d.cached = serialbus.DeviceReading{Quality: "unavailable", Values: map[string]any{}}
		return d.cached.Clone(), false, nil
	}

	count := len(d.channels)
	start := d.cursor
	for offset := 0; offset < count; offset++ {
		idx := (start + offset) % count
		ch := d.channels[idx]
		vp := floatVals[ch.key]
		if vp == nil || math.IsNaN(*vp) || math.IsInf(*vp, 0) || math.Abs(*vp) > math.MaxFloat32 || nowMono < ch.retryAfter {
			continue
		}
		d.cursor = (idx + 1) % count
		ch.retryAfter = nowMono + 30.0
		encoded := encodeFloat32BE(*vp)

		if ch.lastWritten != nil && *ch.lastWritten == encoded {
			rbBits, rbVal, err := d.readFloatCDAB(address, ch.register)
			if err == nil && rbBits == encoded {
				d.lastGoodAt = nowMono
				if d.cached.Values == nil {
					d.cached.Values = map[string]any{}
				}
				d.cached.Quality = "good"
				d.cached.FeedbackScope = "display_register"
				d.cached.Values[ch.key] = rbVal
				return d.cached.Clone(), true, nil
			}
		}

		// 0x10 写双保持寄存器（CDAB 字交换：raw[2:4] 在前，raw[0:2] 在后）
		body := make([]byte, 11)
		body[0] = byte(address)
		body[1] = 0x10
		binary.BigEndian.PutUint16(body[2:4], ch.register)
		binary.BigEndian.PutUint16(body[4:6], 2)
		body[6] = 4
		body[7], body[8] = encoded[2], encoded[3]
		body[9], body[10] = encoded[0], encoded[1]
		crc := serialbus.CRC16(body)
		req := append(body, crc[0], crc[1])

		reply, err := d.tr.Exchange(req, serialbus.ExchangeOptions{
			Timeout:     800 * time.Millisecond,
			ProtocolTag: "zhongliang_float_rtu",
		})
		if err != nil {
			backoff := 5.0
			if deferHeavy {
				backoff = 20.0
			}
			ch.retryAfter = nowMono + backoff
			ch.lastWritten = nil
			d.cached = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
			return d.cached.Clone(), true, err
		}
		if len(reply) != 8 || !bytes.Equal(reply[:6], req[:6]) || !serialbus.VerifyCRC16(reply) {
			backoff := 5.0
			if deferHeavy {
				backoff = 20.0
			}
			ch.retryAfter = nowMono + backoff
			ch.lastWritten = nil
			d.cached = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
			return d.cached.Clone(), true, errors.New("LED写入寄存器应答不匹配")
		}

		rbBits, rbVal, err := d.readFloatCDAB(address, ch.register)
		if err != nil || rbBits != encoded {
			backoff := 5.0
			if deferHeavy {
				backoff = 20.0
			}
			ch.retryAfter = nowMono + backoff
			ch.lastWritten = nil
			d.cached = serialbus.DeviceReading{Quality: "offline", Values: map[string]any{}}
			if err == nil {
				err = errors.New("LED温度读回与写入不一致")
			}
			return d.cached.Clone(), true, err
		}
		cp := encoded
		ch.lastWritten = &cp
		d.lastGoodAt = nowMono
		if d.cached.Values == nil {
			d.cached.Values = map[string]any{}
		}
		d.cached.Quality = "good"
		d.cached.FeedbackScope = "display_register"
		d.cached.Values[ch.key] = rbVal
		return d.cached.Clone(), true, nil
	}

	return d.cached.Clone(), false, nil
}

func (d *ZhongliangFloatDriver) Write(int, string, any, func() error) (WriteResult, error) {
	return WriteResult{}, errors.New("LED内容由系统统一更新")
}
