package serialbus

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"go.bug.st/serial"
)

const (
	DefaultFrameGap        = 55 * time.Millisecond
	TimeoutDrainGap        = 180 * time.Millisecond
	DefaultResponseTimeout = 350 * time.Millisecond
)

type ReplyMatcher func(buffer, request []byte) []byte

type ExchangeOptions struct {
	Timeout            time.Duration
	MinGap             time.Duration
	CrossStationMinGap time.Duration
	BufferLimit        int
	Matcher            ReplyMatcher
	BeforeSend         func() error
	ProtocolTag        string
}

type Transport interface {
	Exchange(request []byte, opts ExchangeOptions) ([]byte, error)
	SupportsMinGap() bool
	Baudrate() int
	FrameBits() int
	Close() error
}

// SerialTransport 管理单个物理串口句柄、帧间静默时序、超时排空与实时报文抓包。
type SerialTransport struct {
	mu             sync.Mutex
	cfg            PortConfig
	wireTap        *WireTap
	isolated       bool
	port           serial.Port
	lastExchange   time.Time
	lastStation    byte
	hasLastStation bool
}

// HoldSilence 在当前物理串口上追加一段总线静默窗口（例如变频器发车消隐 180ms、开阀后 100ms）。
func (t *SerialTransport) HoldSilence(d time.Duration) {
	if d <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	until := time.Now().Add(d)
	if until.After(t.lastExchange) {
		t.lastExchange = until
	}
}

func NewSerialTransport(cfg PortConfig, wireTap *WireTap, isolated bool) *SerialTransport {
	DefaultPortFormat(&cfg)
	return &SerialTransport{
		cfg:      cfg,
		wireTap:  wireTap,
		isolated: isolated,
	}
}

func (t *SerialTransport) SupportsMinGap() bool { return true }
func (t *SerialTransport) Baudrate() int        { return t.cfg.Baudrate }

func (t *SerialTransport) FrameBits() int {
	bits := 1 + t.cfg.Bytesize + t.cfg.Stopbits
	if t.cfg.Parity != "N" {
		bits++
	}
	return bits
}

func (t *SerialTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.hasLastStation = false
	if t.port != nil {
		err := t.port.Close()
		t.port = nil
		return err
	}
	return nil
}

func (t *SerialTransport) openLocked() error {
	if t.isolated {
		return errors.New("本地隔离模式未连接物理串口")
	}
	if t.cfg.Path == "" {
		return errors.New("未配置系统串口路径")
	}
	if t.port != nil {
		return nil
	}
	parity := serial.NoParity
	switch t.cfg.Parity {
	case "E":
		parity = serial.EvenParity
	case "O":
		parity = serial.OddParity
	}
	stop := serial.OneStopBit
	if t.cfg.Stopbits == 2 {
		stop = serial.TwoStopBits
	}
	mode := &serial.Mode{
		BaudRate: t.cfg.Baudrate,
		DataBits: t.cfg.Bytesize,
		Parity:   parity,
		StopBits: stop,
	}
	p, err := serial.Open(t.cfg.Path, mode)
	if err != nil {
		return fmt.Errorf("打开串口 %s 失败: %w", t.cfg.Path, err)
	}
	_ = p.SetReadTimeout(40 * time.Millisecond)
	t.port = p
	now := time.Now()
	if settle := now.Add(50 * time.Millisecond); settle.After(t.lastExchange) {
		t.lastExchange = settle
	}
	return nil
}

func (t *SerialTransport) Exchange(request []byte, opts ExchangeOptions) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(request) == 0 {
		return nil, errors.New("发送报文不能为空")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultResponseTimeout
	}
	if opts.BufferLimit <= 0 {
		opts.BufferLimit = 256
	}
	if opts.Matcher == nil {
		opts.Matcher = MatchingModbusReply
	}

	if err := t.openLocked(); err != nil {
		return nil, err
	}

	gap := DefaultFrameGap
	if opts.MinGap > gap {
		gap = opts.MinGap
	}
	// 首帧、超时/重连后（hasLastStation==false）或跨站切换时，均按 CrossStationMinGap 执行（例如 ZXQ 280ms）
	if opts.CrossStationMinGap > gap && (!t.hasLastStation || request[0] != t.lastStation) {
		gap = opts.CrossStationMinGap
	}
	if !t.lastExchange.IsZero() {
		if wait := t.lastExchange.Add(gap).Sub(time.Now()); wait > 0 {
			time.Sleep(wait)
		}
	}

	_ = t.port.ResetInputBuffer()
	if opts.BeforeSend != nil {
		if err := opts.BeforeSend(); err != nil {
			return nil, err
		}
	}

	started := time.Now()
	defer func() {
		now := time.Now()
		if now.After(t.lastExchange) {
			t.lastExchange = now
		}
	}()

	written := 0
	for written < len(request) {
		n, err := t.port.Write(request[written:])
		if err != nil {
			t.hasLastStation = false
			_ = t.port.Close()
			t.port = nil
			t.lastExchange = time.Now().Add(80 * time.Millisecond)
			t.wireTap.Record(t.cfg.Path, opts.ProtocolTag, request, nil, time.Since(started), err)
			return nil, fmt.Errorf("串口写入失败: %w", err)
		}
		written += n
	}

	wireSeconds := float64(len(request)*t.FrameBits()) / float64(maxInt(t.cfg.Baudrate, 1200))
	wireDur := time.Duration(wireSeconds * float64(time.Second))
	baseEnd := started.Add(wireDur)
	if now := time.Now(); now.After(baseEnd) {
		baseEnd = now
	}
	deadline := baseEnd.Add(opts.Timeout)

	buf := make([]byte, 0, opts.BufferLimit)
	tmp := make([]byte, 128)

	for time.Now().Before(deadline) {
		rem := time.Until(deadline)
		readTO := 40 * time.Millisecond
		if rem < readTO {
			readTO = maxDuration(rem, 5*time.Millisecond)
		}
		_ = t.port.SetReadTimeout(readTO)

		n, err := t.port.Read(tmp)
		if err != nil {
			t.hasLastStation = false
			_ = t.port.Close()
			t.port = nil
			t.lastExchange = time.Now().Add(80 * time.Millisecond)
			t.wireTap.Record(t.cfg.Path, opts.ProtocolTag, request, buf, time.Since(started), err)
			return nil, fmt.Errorf("串口读取失败: %w", err)
		}
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			if len(buf) > opts.BufferLimit {
				t.hasLastStation = false
				_ = t.port.Close()
				t.port = nil
				t.lastExchange = time.Now().Add(80 * time.Millisecond)
				errNoise := errors.New("串口噪声过多，未取得有效响应")
				t.wireTap.Record(t.cfg.Path, opts.ProtocolTag, request, buf, time.Since(started), errNoise)
				return nil, errNoise
			}
			if matched := opts.Matcher(buf, request); matched != nil {
				t.lastStation = request[0]
				t.hasLastStation = true
				t.wireTap.Record(t.cfg.Path, opts.ProtocolTag, request, matched, time.Since(started), nil)
				return matched, nil
			}
		}
	}

	// 单站超时不关闭串口句柄，仅清零 lastStation、清空残留并预留 180ms 排空保护窗口
	t.hasLastStation = false
	if err := t.port.ResetInputBuffer(); err != nil {
		_ = t.port.Close()
		t.port = nil
	}
	t.lastExchange = time.Now().Add(TimeoutDrainGap)
	detail := "应答窗口内串口未收到字节"
	if len(buf) > 0 {
		detail = "串口收到字节，未匹配有效应答"
	}
	errTO := &ReplyTimeoutError{Message: "未收到匹配且校验有效的设备响应", Detail: detail}
	t.wireTap.Record(t.cfg.Path, opts.ProtocolTag, request, buf, time.Since(started), errTO)
	return nil, errTO
}

// RtuTcpTransport 支持通过串口服务器（Modbus RTU over TCP 透传）进行一笔一连接有界通信。
type RtuTcpTransport struct {
	addr     string
	wireTap  *WireTap
	isolated bool
}

func NewRtuTcpTransport(host string, port int, wireTap *WireTap, isolated bool) *RtuTcpTransport {
	return &RtuTcpTransport{
		addr:     net.JoinHostPort(host, fmt.Sprintf("%d", port)),
		wireTap:  wireTap,
		isolated: isolated,
	}
}

func (t *RtuTcpTransport) SupportsMinGap() bool { return false }
func (t *RtuTcpTransport) Baudrate() int        { return 9600 }
func (t *RtuTcpTransport) FrameBits() int       { return 10 }
func (t *RtuTcpTransport) Close() error         { return nil }

func (t *RtuTcpTransport) Exchange(request []byte, opts ExchangeOptions) ([]byte, error) {
	if t.isolated {
		return nil, errors.New("本地隔离模式未连接网络透传设备")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultResponseTimeout
	}
	if opts.BufferLimit <= 0 {
		opts.BufferLimit = 256
	}
	if opts.Matcher == nil {
		opts.Matcher = MatchingModbusReply
	}

	started := time.Now()
	deadline := started.Add(opts.Timeout)
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.Dial("tcp", t.addr)
	if err != nil {
		t.wireTap.Record("tcp://"+t.addr, opts.ProtocolTag, request, nil, time.Since(started), err)
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)

	if opts.BeforeSend != nil {
		if err := opts.BeforeSend(); err != nil {
			return nil, err
		}
	}
	if _, err := conn.Write(request); err != nil {
		t.wireTap.Record("tcp://"+t.addr, opts.ProtocolTag, request, nil, time.Since(started), err)
		return nil, err
	}

	buf := make([]byte, 0, opts.BufferLimit)
	tmp := make([]byte, 64)
	for {
		n, err := conn.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			if len(buf) > opts.BufferLimit {
				errNoise := errors.New("TCP 噪声过多，未取得有效响应")
				t.wireTap.Record("tcp://"+t.addr, opts.ProtocolTag, request, buf, time.Since(started), errNoise)
				return nil, errNoise
			}
			if matched := opts.Matcher(buf, request); matched != nil {
				t.wireTap.Record("tcp://"+t.addr, opts.ProtocolTag, request, matched, time.Since(started), nil)
				return matched, nil
			}
		}
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				errTO := &ReplyTimeoutError{Message: "TCP 设备响应超时"}
				t.wireTap.Record("tcp://"+t.addr, opts.ProtocolTag, request, buf, time.Since(started), errTO)
				return nil, errTO
			}
			errClosed := errors.New("TCP 设备连接已关闭")
			t.wireTap.Record("tcp://"+t.addr, opts.ProtocolTag, request, buf, time.Since(started), errClosed)
			return nil, errClosed
		}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}
