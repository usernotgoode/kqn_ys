package serialbus

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"go.bug.st/serial"
)

type PortConfig struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Baudrate int    `json:"baudrate"`
	Bytesize int    `json:"bytesize"`
	Parity   string `json:"parity"`
	Stopbits int    `json:"stopbits"`
}

var (
	AllowedBaudrates = map[int]bool{1200: true, 2400: true, 4800: true, 9600: true, 19200: true, 38400: true, 57600: true, 115200: true}
	AllowedBytesizes = map[int]bool{7: true, 8: true}
	AllowedParities  = map[string]bool{"N": true, "E": true, "O": true}
	AllowedStopbits  = map[int]bool{1: true, 2: true}

	portIDRe    = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	winPortRe   = regexp.MustCompile(`(?i)^COM[1-9][0-9]*$`)
	posixPortRe = regexp.MustCompile(`^/dev/(?:tty(?:USB|ACM|S|AMA|THS|AP|CH343USB|XRUSB)[0-9]+|curing-rs485(?:-[0-9]+)?|serial/by-(?:id|path)/[a-zA-Z0-9_:.+-]+)$`)
)

func DefaultPortFormat(p *PortConfig) {
	if p.Baudrate == 0 {
		p.Baudrate = 9600
	}
	if p.Bytesize == 0 {
		p.Bytesize = 8
	}
	if p.Parity == "" {
		p.Parity = "N"
	}
	if p.Stopbits == 0 {
		p.Stopbits = 1
	}
}

func CheckPortFormat(baudrate, bytesize int, parity string, stopbits int) error {
	if !AllowedBaudrates[baudrate] || !AllowedBytesizes[bytesize] || !AllowedParities[parity] || !AllowedStopbits[stopbits] {
		return errors.New("串口参数不正确。")
	}
	return nil
}

func IsValidSerialPath(value string) bool {
	if value == "" || len(value) > 255 {
		return false
	}
	if runtime.GOOS == "windows" {
		return winPortRe.MatchString(value)
	}
	base := filepath.Base(value)
	if base == "." || base == ".." {
		return false
	}
	return posixPortRe.MatchString(value)
}

func canonicalPortKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil && resolved != "" {
		return resolved
	}
	return path
}

func ValidatePorts(ports []PortConfig, legacy map[string]string) ([]PortConfig, error) {
	if len(ports) == 0 {
		return nil, errors.New("请至少保留一个串口。")
	}
	seenIDs := make(map[string]bool)
	seenNames := make(map[string]bool)
	seenKeys := make(map[string]bool)
	out := make([]PortConfig, 0, len(ports))

	for _, p := range ports {
		DefaultPortFormat(&p)
		if err := CheckPortFormat(p.Baudrate, p.Bytesize, p.Parity, p.Stopbits); err != nil {
			return nil, err
		}
		if !portIDRe.MatchString(p.ID) || seenIDs[p.ID] {
			return nil, errors.New("串口标识无效或重复。")
		}
		seenIDs[p.ID] = true

		trimmed := strings.TrimSpace(p.Name)
		if trimmed == "" || len([]rune(trimmed)) > 40 || p.Name != trimmed {
			return nil, errors.New("请填写不重复的串口名称，最多40个字符。")
		}
		folded := strings.ToLower(trimmed)
		if seenNames[folded] {
			return nil, errors.New("请填写不重复的串口名称，最多40个字符。")
		}
		seenNames[folded] = true

		if p.Path == "" {
			if p.ID != "primary" && p.ID != "secondary" {
				return nil, fmt.Errorf("请填写「%s」的系统端口。", p.Name)
			}
		} else {
			isLegacy := legacy != nil && legacy[p.ID] == p.Path
			if !isLegacy && !IsValidSerialPath(p.Path) {
				return nil, errors.New("请填写有效的系统端口，例如 COM3 或 /dev/ttyUSB0。")
			}
			key := canonicalPortKey(p.Path)
			if seenKeys[key] {
				return nil, errors.New("两个串口不能使用同一设备，请检查系统端口。")
			}
			seenKeys[key] = true
		}
		out = append(out, p)
	}
	return out, nil
}

func DefaultDualPorts(primaryPath, secondaryPath string) []PortConfig {
	return []PortConfig{
		{ID: "primary", Name: "串口1", Path: primaryPath, Baudrate: 9600, Bytesize: 8, Parity: "N", Stopbits: 1},
		{ID: "secondary", Name: "串口2", Path: secondaryPath, Baudrate: 9600, Bytesize: 8, Parity: "N", Stopbits: 1},
	}
}

// isCellularModemTTY 识别移远 Quectel EC20 等蜂窝 4G 模块占用的 ttyUSB 口，避免误列为 RS-485 总线端口。
func isCellularModemTTY(devPath string) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	lower := strings.ToLower(devPath)
	if strings.Contains(lower, "quectel") || strings.Contains(lower, "ec20") || strings.Contains(lower, "simcom") {
		return true
	}
	resolved, err := filepath.EvalSymlinks(devPath)
	if err != nil {
		resolved = devPath
	}
	ttyName := filepath.Base(resolved)
	if !strings.HasPrefix(ttyName, "ttyUSB") && !strings.HasPrefix(ttyName, "ttyACM") {
		return false
	}
	driverLink := filepath.Join("/sys/class/tty", ttyName, "device/driver")
	if target, err := os.Readlink(driverLink); err == nil {
		drv := strings.ToLower(filepath.Base(target))
		switch drv {
		case "option", "option1", "qcserial", "qmi_wwan", "qmi_wwan_q", "cdc_mbim":
			return true
		}
	}
	return false
}

// DetectedSystemPorts 枚举当前系统可用的串口路径列表（优先包含 /dev/serial/by-id/* 稳定软链并排除 4G 调制解调器口）。
func DetectedSystemPorts() []string {
	seen := make(map[string]bool)
	var list []string
	add := func(p string) {
		if !IsValidSerialPath(p) || seen[p] || isCellularModemTTY(p) {
			return
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(p)
			if err != nil || (info.Mode()&os.ModeCharDevice) == 0 {
				return
			}
		}
		seen[p] = true
		list = append(list, p)
	}

	if ports, err := serial.GetPortsList(); err == nil {
		for _, p := range ports {
			add(p)
		}
	}
	if runtime.GOOS != "windows" {
		for _, pattern := range []string{"/dev/curing-rs485*", "/dev/serial/by-id/*", "/dev/serial/by-path/*"} {
			if matches, err := filepath.Glob(pattern); err == nil {
				for _, m := range matches {
					add(m)
				}
			}
		}
	}
	sort.Strings(list)
	if list == nil {
		list = []string{}
	}
	return list
}
