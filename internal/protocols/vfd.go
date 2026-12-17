package protocols

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"sync"
	"time"

	"ihmeng.cn/linux-client/internal/serialbus"
)

// 10. 誉峰变频器 (yufeng_yf810_rtu)
type YufengYF810Driver struct {
	tr            serialbus.Transport
	monitorMotion bool
	mu            sync.Mutex
	stopWatch     map[int]bool
}

func NewYufengYF810Driver(tr serialbus.Transport, monitorMotion bool) *YufengYF810Driver {
	return &YufengYF810Driver{
		tr:            tr,
		monitorMotion: monitorMotion,
		stopWatch:     make(map[int]bool),
	}
}

func (d *YufengYF810Driver) isWatched(address int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.monitorMotion || d.stopWatch[address]
}

func (d *YufengYF810Driver) Read(address int) (serialbus.DeviceReading, error) {
	opts := serialbus.ExchangeOptions{
		Timeout:     800 * time.Millisecond,
		ProtocolTag: "yufeng_yf810_rtu",
	}
	fBytes, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, 0x0002, 1, opts)
	if err != nil {
		return serialbus.DeviceReading{}, err
	}
	freq := float64(binary.BigEndian.Uint16(fBytes)) / 10.0
	vals := map[string]any{"frequency": freq}

	if d.isWatched(address) {
		sBytes, err := serialbus.ReadRegisters(d.tr, byte(address), 0x03, 0x001C, 1, opts)
		if err != nil {
			return serialbus.DeviceReading{}, err
		}
		status := binary.BigEndian.Uint16(sBytes)
		vals["running"] = (status & 0x0002) != 0
	}
	return serialbus.DeviceReading{
		Quality:           "good",
		Values:            vals,
		FeedbackConfirmed: true,
	}, nil
}

func (d *YufengYF810Driver) Stop(address int, guard func() error) (WriteResult, error) {
	d.mu.Lock()
	d.stopWatch[address] = true
	d.mu.Unlock()

	req := serialbus.RequestFrame(byte(address), 0x06, 0x2000, 0x0001)
	reply, err := d.tr.Exchange(req, serialbus.ExchangeOptions{
		Timeout:     800 * time.Millisecond,
		BeforeSend:  guard,
		ProtocolTag: "yufeng_yf810_rtu",
	})
	if err != nil {
		return WriteResult{}, err
	}
	if !bytes.Equal(reply, req) {
		return WriteResult{}, errors.New("变频器未确认停止指令")
	}
	return WriteResult{
		Message:           "停止指令已接收",
		RegisterConfirmed: true,
		FeedbackConfirmed: false,
	}, nil
}

func (d *YufengYF810Driver) Write(address int, capability string, value any, guard func() error) (WriteResult, error) {
	if capability != "frequency" {
		return WriteResult{}, errors.New("变频器仅支持频率给定")
	}
	speed, ok := toFloat64RejectBool(value)
	if !ok || math.Abs(speed) > 400.0 {
		return WriteResult{}, errors.New("频率超出协议范围0~400.0Hz")
	}
	if speed == 0 {
		return d.Stop(address, guard)
	}

	d.mu.Lock()
	delete(d.stopWatch, address)
	d.mu.Unlock()

	freqRaw := uint16(math.Round(math.Abs(speed) * 10.0))
	freqReq := serialbus.RequestFrame(byte(address), 0x06, 0x2001, freqRaw)
	freqReply, err := d.tr.Exchange(freqReq, serialbus.ExchangeOptions{
		Timeout:     800 * time.Millisecond,
		BeforeSend:  guard,
		ProtocolTag: "yufeng_yf810_rtu",
	})
	if err != nil {
		return WriteResult{}, err
	}
	if !bytes.Equal(freqReply, freqReq) {
		return WriteResult{}, errors.New("变频器未确认指令：频率给定已接收")
	}

	var cmdWord uint16 = 0x0006 // START_FORWARD
	if speed < 0 {
		cmdWord = 0x000A // START_REVERSE
	}
	runReq := serialbus.RequestFrame(byte(address), 0x06, 0x2000, cmdWord)
	runReply, err := d.tr.Exchange(runReq, serialbus.ExchangeOptions{
		Timeout:     800 * time.Millisecond,
		BeforeSend:  guard,
		ProtocolTag: "yufeng_yf810_rtu",
	})
	if err != nil {
		return WriteResult{}, err
	}
	if !bytes.Equal(runReply, runReq) {
		return WriteResult{}, errors.New("变频器未确认指令：运行指令已接收")
	}

	return WriteResult{
		Message:           "运行指令已接收",
		RegisterConfirmed: true,
		FeedbackConfirmed: false,
		Commanded:         speed,
	}, nil
}
