package serialbus

import (
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

// WireFrame 记录单笔 RS-485 / TCP 透传原始报文收发轨迹，用于本地或远程实时抓包诊断。
type WireFrame struct {
	Seq        int64   `json:"seq"`
	At         string  `json:"at"`
	Port       string  `json:"port"`
	Protocol   string  `json:"protocol,omitempty"`
	TxHex      string  `json:"tx_hex"`
	RxHex      string  `json:"rx_hex"`
	DurationMs float64 `json:"duration_ms"`
	Error      string  `json:"error,omitempty"`
}

// WireTap 零分配/有界环形缓冲抓包器，默认保留最近 256 笔原始帧。
type WireTap struct {
	mu       sync.RWMutex
	capacity int
	seq      int64
	items    []WireFrame
}

func NewWireTap(capacity int) *WireTap {
	if capacity <= 0 {
		capacity = 256
	}
	return &WireTap{
		capacity: capacity,
		items:    make([]WireFrame, 0, capacity),
	}
}

func FormatHex(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	raw := strings.ToUpper(hex.EncodeToString(b))
	var sb strings.Builder
	sb.Grow(len(b)*3 - 1)
	for i := 0; i < len(raw); i += 2 {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(raw[i : i+2])
	}
	return sb.String()
}

func (w *WireTap) Record(port, protocol string, tx, rx []byte, elapsed time.Duration, err error) {
	if w == nil {
		return
	}
	errStr := ""
	if err != nil {
		errStr = err.Error()
	}
	w.mu.Lock()
	w.seq++
	frame := WireFrame{
		Seq:        w.seq,
		At:         time.Now().Format("2006-01-02 15:04:05.000"),
		Port:       port,
		Protocol:   protocol,
		TxHex:      FormatHex(tx),
		RxHex:      FormatHex(rx),
		DurationMs: float64(elapsed.Microseconds()) / 1000.0,
		Error:      errStr,
	}
	if len(w.items) >= w.capacity {
		copy(w.items, w.items[1:])
		w.items[len(w.items)-1] = frame
	} else {
		w.items = append(w.items, frame)
	}
	w.mu.Unlock()
}

func (w *WireTap) Recent(sinceSeq int64, limit int) ([]WireFrame, int64) {
	if w == nil {
		return []WireFrame{}, 0
	}
	if limit <= 0 || limit > w.capacity {
		limit = 100
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	latest := w.seq
	var out []WireFrame
	for i := len(w.items) - 1; i >= 0 && len(out) < limit; i-- {
		if w.items[i].Seq <= sinceSeq {
			break
		}
		out = append(out, w.items[i])
	}
	// 按时间正序或倒序：诊断流保持最新在前便于界面直接查看
	if out == nil {
		out = []WireFrame{}
	}
	return out, latest
}
