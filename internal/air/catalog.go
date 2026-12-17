package air

import (
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"ihmeng.cn/linux-client/internal/core"
	"ihmeng.cn/linux-client/internal/protocols"
	"ihmeng.cn/linux-client/internal/serialbus"
)

//go:embed assets/devices.json
var defaultDevicesJSON []byte

const (
	ProductID      = "air-energy-cabinet"
	ProductName    = "空气能控制系统"
	CatalogVersion = 7
)

type MetricSpec struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Unit  *string `json:"unit"`
}

type CatalogSlot struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Kind            string            `json:"kind"`
	ProtocolID      string            `json:"protocol_id"`
	ProtocolLabel   string            `json:"protocol_label"`
	ProtocolOptions map[string]string `json:"protocol_options,omitempty"`
	AccessMethods   []string          `json:"access_methods"`
	Metrics         []MetricSpec      `json:"metrics"`
	DefaultAddress  *int              `json:"default_address,omitempty"`
	DefaultProtocol string            `json:"default_protocol,omitempty"`
}

type DeviceAccess struct {
	Type    string `json:"type"`
	Bus     string `json:"bus,omitempty"`
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	Module  string `json:"module,omitempty"`
	Channel *int   `json:"channel,omitempty"`
}

type ConfiguredDevice struct {
	ID       string       `json:"id"`
	Name     string       `json:"name,omitempty"`
	Kind     string       `json:"kind,omitempty"`
	Enabled  bool         `json:"enabled"`
	Protocol string       `json:"protocol"`
	Address  *int         `json:"address"`
	Access   DeviceAccess `json:"access"`
}

type TankRoleMap struct {
	TankID      int
	Name        string
	LevelID     string
	TempID      string
	ValveID     string
	DeviceID    string
	DeviceKind  string
}

var Tanks = map[int]TankRoleMap{
	1: {TankID: 1, Name: "1号水箱", LevelID: "cabinet.pressure1", TempID: "cabinet.temperature1", ValveID: "cabinet.valve1", DeviceID: "cabinet.pump1", DeviceKind: "pump"},
	2: {TankID: 2, Name: "2号水箱", LevelID: "cabinet.pressure2", TempID: "cabinet.temperature2", ValveID: "cabinet.valve2", DeviceID: "cabinet.purifier1", DeviceKind: "purifier"},
	3: {TankID: 3, Name: "3号水箱", LevelID: "cabinet.pressure3", TempID: "cabinet.temperature3", ValveID: "cabinet.valve3", DeviceID: "cabinet.hotPump1", DeviceKind: "pump"},
}

var relayIDRe = regexp.MustCompile(`^(?:cabinet\.relay[1-9][0-9]*|relay\.[a-z0-9_]{1,32})$`)

func IsRelayID(id string) bool {
	return relayIDRe.MatchString(id)
}

var (
	catalogSlots   []CatalogSlot
	catalogByID    map[string]CatalogSlot
)

func init() {
	var raw struct {
		Devices []struct {
			ID            string       `json:"id"`
			Name          string       `json:"name"`
			Kind          string       `json:"kind"`
			ProtocolID    string       `json:"protocol_id"`
			AccessMethods []string     `json:"access_methods"`
			Metrics       []MetricSpec `json:"metrics"`
		} `json:"devices"`
		Defaults map[string]struct {
			Protocol string       `json:"protocol"`
			Address  *int         `json:"address"`
			Access   DeviceAccess `json:"access"`
		} `json:"defaults"`
	}
	if err := json.Unmarshal(defaultDevicesJSON, &raw); err != nil {
		panic("unmarshal air devices.json: " + err.Error())
	}
	catalogByID = make(map[string]CatalogSlot, len(raw.Devices))
	for _, d := range raw.Devices {
		defProto := d.ProtocolID
		var defAddr *int
		if defRow, okDef := raw.Defaults[d.ID]; okDef {
			defProto = defRow.Protocol
			defAddr = defRow.Address
		}
		label := ""
		if spec, ok := protocols.Catalog[protocols.CanonicalProtocol(d.ProtocolID)]; ok {
			label = spec.Label
		}
		var protoOpts map[string]string
		if d.Kind == "temperature" {
			protoOpts = map[string]string{
				"jixun_temperature":           "极讯温度传感器",
				"beijing_hongrun_temperature": "北京弘润温度传感器",
			}
		}
		slot := CatalogSlot{
			ID:              d.ID,
			Name:            d.Name,
			Kind:            d.Kind,
			ProtocolID:      d.ProtocolID,
			ProtocolLabel:   label,
			ProtocolOptions: protoOpts,
			AccessMethods:   d.AccessMethods,
			Metrics:         d.Metrics,
			DefaultAddress:  defAddr,
			DefaultProtocol: defProto,
		}
		catalogSlots = append(catalogSlots, slot)
		catalogByID[slot.ID] = slot
	}
}

func DefaultConfiguredDevices() []ConfiguredDevice {
	out := make([]ConfiguredDevice, 0, len(catalogSlots))
	for _, s := range catalogSlots {
		var acc DeviceAccess
		if len(s.AccessMethods) > 0 && s.AccessMethods[0] == "electrical" {
			acc = DeviceAccess{Type: "electrical", Module: "", Channel: nil}
		} else {
			acc = DeviceAccess{Type: "rs485", Bus: "primary"}
		}
		var addr *int
		if s.DefaultAddress != nil {
			v := *s.DefaultAddress
			addr = &v
		}
		out = append(out, ConfiguredDevice{
			ID:       s.ID,
			Name:     s.Name,
			Kind:     s.Kind,
			Enabled:  false,
			Protocol: s.DefaultProtocol,
			Address:  addr,
			Access:   acc,
		})
	}
	return out
}

func AllowedRelayDrivers() []map[string]any {
	return []map[string]any{
		{
			"id": "pqw_8do_rtu", "label": "品全微8路输出继电器", "kinds": []string{"relay"},
			"real": true, "profiles": []string{"8do"},
			"channels": map[string]any{"input": []int{}, "output": []int{1, 2, 3, 4, 5, 6, 7, 8}},
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		{
			"id": "zhongsheng_4di4do_rtu", "label": "中盛4路输入4路输出继电器", "kinds": []string{"relay"},
			"real": true, "profiles": []string{"4di4do"},
			"channels": map[string]any{"input": []int{1, 2, 3, 4}, "output": []int{1, 2, 3, 4}},
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		{
			"id": "zhongsheng_8di8do_rtu", "label": "中盛8路输入8路输出继电器", "kinds": []string{"relay"},
			"real": true, "profiles": []string{"8di8do"},
			"channels": map[string]any{"input": []int{1, 2, 3, 4, 5, 6, 7, 8}, "output": []int{1, 2, 3, 4, 5, 6, 7, 8}},
			"baudrate": 9600, "baudrates": []int{38400, 9600}, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
	}
}

func RelayMetricsAndChannels(proto string) ([]MetricSpec, map[string][]int, string) {
	canon := protocols.CanonicalProtocol(proto)
	spec, ok := protocols.Catalog[canon]
	if !ok {
		return []MetricSpec{}, map[string][]int{"input": {}, "output": {}}, ""
	}
	inCh := spec.InputChans
	if inCh == nil {
		inCh = []int{}
	}
	outCh := spec.OutputChans
	if outCh == nil {
		outCh = []int{}
	}
	var metrics []MetricSpec
	for _, ch := range inCh {
		metrics = append(metrics, MetricSpec{Key: fmt.Sprintf("input:%d", ch), Label: fmt.Sprintf("输入%d", ch), Unit: nil})
	}
	for _, ch := range outCh {
		metrics = append(metrics, MetricSpec{Key: fmt.Sprintf("output:%d", ch), Label: fmt.Sprintf("输出线圈%d", ch), Unit: nil})
	}
	return metrics, map[string][]int{"input": inCh, "output": outCh}, spec.Label
}

// ConvertPressureToLevel 依据极讯液位变送器 unit_code (1:cm, 2:mm, 3:MPa) 换算为 0..2.0m 水位。
func ConvertPressureToLevel(values map[string]any) (float64, bool) {
	if values == nil {
		return 0, false
	}
	mRaw, okM := values["measurement"]
	uRaw, okU := values["unit_code"]
	if !okM || !okU {
		return 0, false
	}
	var measurement float64
	switch v := mRaw.(type) {
	case float64:
		measurement = v
	case int:
		measurement = float64(v)
	default:
		return 0, false
	}
	var unitCode int
	switch u := uRaw.(type) {
	case int:
		unitCode = u
	case float64:
		unitCode = int(u)
	default:
		return 0, false
	}
	var mult float64
	switch unitCode {
	case 1: // cm
		mult = 0.01
	case 2: // mm
		mult = 0.001
	case 3: // MPa (1 MPa ≈ 100m 水柱)
		mult = 100.0
	default:
		return 0, false
	}
	level := math.Round(measurement*mult*1e6) / 1e6
	if math.IsNaN(level) || math.IsInf(level, 0) || level < 0.0 || level > 2.0 {
		return 0, false
	}
	return level, true
}

// ValidateConfiguration 校验串口总线存在性、串口参数匹配、RS-485 站号冲突（含未启用已填站号与 249 禁令）以及继电器输出通道冲突。
func ValidateConfiguration(devices []ConfiguredDevice, ports []serialbus.PortConfig) ([]ConfiguredDevice, error) {
	portMap := make(map[string]serialbus.PortConfig, len(ports))
	for _, p := range ports {
		serialbus.DefaultPortFormat(&p)
		portMap[p.ID] = p
	}

	byID := make(map[string]ConfiguredDevice)
	relayNames := make(map[string]bool)
	var relays []ConfiguredDevice
	for _, d := range devices {
		if IsRelayID(d.ID) {
			canon := protocols.CanonicalProtocol(d.Protocol)
			if canon != "pqw_8do_rtu" && canon != "zhongsheng_4di4do_rtu" && canon != "zhongsheng_8di8do_rtu" {
				return nil, errors.New("请选择支持的继电器设备型号。")
			}
			d.Protocol = canon
			d.Kind = "relay"
			d.Enabled = true
			d.Name = strings.TrimSpace(d.Name)
			if d.Name == "" {
				d.Name = protocols.Catalog[canon].Label
			}
			if len([]rune(d.Name)) > 40 {
				return nil, errors.New("请填写继电器名称（1–40个字符）。")
			}
			if relayNames[d.Name] {
				return nil, fmt.Errorf("继电器名称「%s」不能重复。", d.Name)
			}
			relayNames[d.Name] = true
			if d.Access.Type == "" {
				d.Access.Type = "rs485"
			}
			if d.Access.Bus == "" {
				d.Access.Bus = "primary"
			}
			port, ok := portMap[d.Access.Bus]
			if !ok {
				return nil, fmt.Errorf("继电器 %s 绑定的串口不存在。", d.Name)
			}
			if d.Address == nil || *d.Address < 1 || *d.Address > 247 {
				return nil, fmt.Errorf("继电器设备地址必须为 1–247 的整数。")
			}
			// 校验串口参数与继电器型号匹配
			allowedBauds := []int{9600}
			if canon == "zhongsheng_8di8do_rtu" {
				allowedBauds = []int{38400, 9600}
			}
			baudOK := false
			for _, b := range allowedBauds {
				if port.Baudrate == b {
					baudOK = true
					break
				}
			}
			if !baudOK {
				return nil, fmt.Errorf("串口参数与继电器型号不匹配。「%s」的波特率为 %d，「%s」不支持该波特率。", port.Name, port.Baudrate, d.Name)
			}
			if port.Bytesize != 8 || port.Parity != "N" || port.Stopbits != 1 {
				return nil, fmt.Errorf("串口参数与继电器型号不匹配。「%s」须为 8N1。", port.Name)
			}
			if _, dup := byID[d.ID]; dup {
				return nil, errors.New("继电器标识重复。")
			}
			byID[d.ID] = d
			relays = append(relays, d)
			continue
		}
		slot, ok := catalogByID[d.ID]
		if !ok {
			continue
		}
		d.Kind = slot.Kind
		if d.Name == "" {
			d.Name = slot.Name
		}
		byID[d.ID] = d
	}

	// 补齐固定 15 项设备槽位
	normalized := make([]ConfiguredDevice, 0, len(catalogSlots)+len(relays))
	for _, def := range DefaultConfiguredDevices() {
		if cur, ok := byID[def.ID]; ok {
			normalized = append(normalized, cur)
		} else {
			normalized = append(normalized, def)
		}
	}
	sort.Slice(relays, func(i, j int) bool { return relays[i].ID < relays[j].ID })
	normalized = append(normalized, relays...)

	busAddrOwner := make(map[string]string)
	busHasJixunTemp := make(map[string]bool)
	usedRelayCh := make(map[string]string)

	relayMap := make(map[string]ConfiguredDevice, len(relays))
	for _, r := range relays {
		relayMap[r.ID] = r
	}

	for _, d := range normalized {
		if d.Access.Type == "rs485" {
			// 未启用且无站号无总线跳过
			if !d.Enabled && !IsRelayID(d.ID) && d.Address == nil && d.Access.Bus == "" {
				continue
			}
			port, portOK := portMap[d.Access.Bus]
			if d.Access.Bus != "" && !portOK {
				return nil, fmt.Errorf("设备 %s 选择的串口不存在。", d.Name)
			}
			if d.Address != nil {
				maxAddr := 247
				if d.Kind == "pressure" || (d.Kind == "temperature" && d.Protocol == "jixun_temperature") {
					maxAddr = 255
				}
				if *d.Address < 1 || *d.Address > maxAddr {
					return nil, fmt.Errorf("请为 %s 填写有效的站号（1–%d）。", d.Name, maxAddr)
				}
				if d.Protocol == "jixun_temperature" {
					if *d.Address == 249 {
						return nil, errors.New("极讯温度计需要独立站号；249 为多个设备共用的响应地址。")
					}
					busHasJixunTemp[d.Access.Bus] = true
				}
				if d.Access.Bus != "" {
					key := fmt.Sprintf("%s:%d", d.Access.Bus, *d.Address)
					if prev, exists := busAddrOwner[key]; exists {
						pName := d.Access.Bus
						if portOK && port.Name != "" {
							pName = port.Name
						}
						return nil, fmt.Errorf("%s 地址 %d 重复：%s、%s。", pName, *d.Address, prev, d.Name)
					}
					busAddrOwner[key] = d.Name
				}
			}
			if d.Enabled && !IsRelayID(d.ID) {
				if d.Protocol == "" {
					return nil, fmt.Errorf("请先为 %s 选择通信协议。", d.Name)
				}
				if d.Protocol == "beijing_hongrun_temperature" {
					return nil, errors.New("北京弘润温度传感器协议尚未接入，暂不可启用。")
				}
				if !portOK || strings.TrimSpace(port.Path) == "" || d.Address == nil {
					return nil, errors.New("请先填写设备站号并配置系统串口。")
				}
				if d.Kind == "energy_meter" {
					spec := protocols.Catalog["din_rail_energy_meter_rtu"]
					baudOK := false
					for _, b := range spec.Baudrates {
						if port.Baudrate == b {
							baudOK = true
							break
						}
					}
					if !baudOK {
						return nil, fmt.Errorf("串口参数与电表不匹配。「%s」的波特率为 %d，「%s」需要 1200 / 2400 / 4800 / 9600。", port.Name, port.Baudrate, d.Name)
					}
					parityOK := false
					for _, p := range spec.Parities {
						if port.Parity == p {
							parityOK = true
							break
						}
					}
					if !parityOK {
						return nil, fmt.Errorf("串口参数与电表不匹配。「%s」的校验位为 %s，「%s」需要 E / N / O。", port.Name, port.Parity, d.Name)
					}
					if port.Bytesize != 8 || port.Stopbits != 1 {
						return nil, fmt.Errorf("串口参数与电表不匹配。「%s」的数据位须为 8、停止位须为 1。", port.Name)
					}
				}
			}
		} else if d.Access.Type == "electrical" {
			if d.Access.Module == "" {
				if d.Access.Channel != nil {
					return nil, errors.New("未选择继电器时不能设置输出通道。")
				}
				if d.Enabled {
					return nil, fmt.Errorf("启用「%s」必须先选择继电器和输出通道。", d.Name)
				}
				continue
			}
			rel, ok := relayMap[d.Access.Module]
			if !ok {
				return nil, fmt.Errorf("「%s」所选继电器不存在，请先添加或重新选择继电器。", d.Name)
			}
			if d.Access.Channel != nil {
				spec := protocols.Catalog[protocols.CanonicalProtocol(rel.Protocol)]
				ch := *d.Access.Channel
				validCh := false
				for _, allowed := range spec.OutputChans {
					if allowed == ch {
						validCh = true
						break
					}
				}
				if !validCh {
					return nil, fmt.Errorf("「%s」的型号不支持「%s」所选的 B%d 输出通道。", rel.Name, d.Name, ch)
				}
				rk := fmt.Sprintf("%s:%d", rel.ID, ch)
				if prev, exists := usedRelayCh[rk]; exists {
					return nil, fmt.Errorf("「%s」的 B%d 通道已分配给%s，请选择其他通道。", rel.Name, ch, prev)
				}
				usedRelayCh[rk] = d.Name
			}
			if d.Enabled && d.Access.Channel == nil {
				return nil, fmt.Errorf("启用「%s」必须选择输出通道。", d.Name)
			}
		}
	}

	// 检查含极讯温度计的串口是否有任何设备占用了 249 共用响应地址
	for _, d := range normalized {
		if d.Access.Type == "rs485" && d.Address != nil && *d.Address == 249 && busHasJixunTemp[d.Access.Bus] {
			return nil, errors.New("同一串口上有极讯温度计，249 为共用响应站号，请核对独立站号。")
		}
	}

	return normalized, nil
}

// DeviceFileRecord 持久化 ${DATA_DIR}/config/device.json 并以原始文件 SHA-256 作为 revision。
type DeviceFileRecord struct {
	Schema         int    `json:"schema"`
	DeviceName     string `json:"device_name"`
	DeviceCode     string `json:"device_code"`
	LockScreenName string `json:"lock_screen_name"`
}

var (
	DefaultDeviceName = "空气能控制系统"
	DefaultDeviceCode = "air1"
)

func ReadAirDeviceIdentity(dataDir string) (DeviceFileRecord, string, error) {
	p := filepath.Join(dataDir, "config", "device.json")
	def := DeviceFileRecord{
		Schema:         1,
		DeviceName:     DefaultDeviceName,
		DeviceCode:     DefaultDeviceCode,
		LockScreenName: "艾环梦空气能控制系统",
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		if wErr := core.WriteAtomicJSON(p, def); wErr != nil {
			return def, "", wErr
		}
		raw, err = os.ReadFile(p)
	}
	if err != nil {
		return def, "", err
	}
	var rec DeviceFileRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return def, "", err
	}
	if strings.TrimSpace(rec.DeviceName) == "" {
		rec.DeviceName = def.DeviceName
	}
	if strings.TrimSpace(rec.DeviceCode) == "" {
		rec.DeviceCode = def.DeviceCode
	}
	if strings.TrimSpace(rec.LockScreenName) == "" {
		rec.LockScreenName = def.LockScreenName
	}
	sum := sha256.Sum256(raw)
	return rec, hex.EncodeToString(sum[:]), nil
}

func SaveAirDeviceIdentity(dataDir, name, code, lockName, expectedRev string) (DeviceFileRecord, string, int, error) {
	validName, validCode, err := core.ValidateIdentity(name, code)
	if err != nil {
		return DeviceFileRecord{}, "", 400, err
	}
	validLock, err := core.ValidateLockName(lockName)
	if err != nil {
		return DeviceFileRecord{}, "", 400, err
	}
	_, curRev, err := ReadAirDeviceIdentity(dataDir)
	if err != nil {
		return DeviceFileRecord{}, "", 503, errors.New("读取设备身份文件失败。")
	}
	if curRev != expectedRev {
		return DeviceFileRecord{}, "", 409, errors.New("设备配置已被其他页面或维护人员修改，请重新载入后再保存。")
	}
	next := DeviceFileRecord{
		Schema:         1,
		DeviceName:     validName,
		DeviceCode:     validCode,
		LockScreenName: validLock,
	}
	p := filepath.Join(dataDir, "config", "device.json")
	if err := core.WriteAtomicJSON(p, next); err != nil {
		return DeviceFileRecord{}, "", 503, errors.New("保存设备身份文件失败。")
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return DeviceFileRecord{}, "", 503, errors.New("校验设备身份文件失败。")
	}
	sum := sha256.Sum256(raw)
	return next, hex.EncodeToString(sum[:]), 200, nil
}

type TankSettingsRow struct {
	TankID       int     `json:"tank_id"`
	Low          float64 `json:"low"`
	Mid          float64 `json:"mid"`
	High         float64 `json:"high"`
	Start        float64 `json:"start"`
	Stop         float64 `json:"stop"`
	DelayMinutes int     `json:"delay_minutes"`
	Mode         string  `json:"mode"`
	DeviceMode   string  `json:"device_mode"`
	Revision     int     `json:"revision"`
}

func InitAirDatabase(db *sql.DB, defaultPort1 string) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS air_device_config (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	revision INTEGER NOT NULL DEFAULT 1,
	serial_ports_json TEXT NOT NULL,
	devices_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS air_tank_settings (
	tank_id INTEGER PRIMARY KEY,
	low_level REAL NOT NULL DEFAULT 0.2,
	start_level REAL NOT NULL DEFAULT 1.0,
	stop_level REAL NOT NULL DEFAULT 1.5,
	delay_minutes INTEGER NOT NULL DEFAULT 2,
	valve_mode TEXT NOT NULL DEFAULT 'auto',
	revision INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS air_acquisition_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	interval_seconds INTEGER NOT NULL DEFAULT 60,
	revision INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS air_control_commands (
	id TEXT PRIMARY KEY,
	tank_id INTEGER NOT NULL,
	role TEXT NOT NULL,
	enabled INTEGER NOT NULL,
	status TEXT NOT NULL,
	message TEXT NOT NULL DEFAULT '',
	feedback_confirmed INTEGER NOT NULL DEFAULT 0,
	expires_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS air_samples (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	recorded_at TEXT NOT NULL,
	devices_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_air_samples_rec ON air_samples(recorded_at, id);
CREATE TABLE IF NOT EXISTS air_alarms (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	recorded_at TEXT NOT NULL,
	device TEXT NOT NULL,
	message TEXT NOT NULL,
	level TEXT NOT NULL DEFAULT 'warning',
	acknowledged_at TEXT,
	recovered_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_air_alarms_rec ON air_alarms(recorded_at DESC, id DESC);
CREATE TABLE IF NOT EXISTS air_energy_daily (
	day TEXT PRIMARY KEY,
	start_kwh REAL NOT NULL,
	end_kwh REAL NOT NULL,
	usage_kwh REAL NOT NULL DEFAULT 0,
	peak_power_kw REAL,
	sample_count INTEGER NOT NULL DEFAULT 1,
	last_raw_kwh REAL NOT NULL,
	updated_at TEXT NOT NULL
);
`)
	if err != nil {
		return err
	}
	// 兼容旧版数据库平滑增量补列（列已存在时忽略错误）
	_, _ = db.Exec(`ALTER TABLE air_control_commands ADD COLUMN expires_at TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE air_energy_daily ADD COLUMN peak_power_kw REAL`)
	_, _ = db.Exec(`ALTER TABLE air_energy_daily ADD COLUMN sample_count INTEGER NOT NULL DEFAULT 1`)

	var cfgCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM air_device_config`).Scan(&cfgCount)
	if cfgCount == 0 {
		portsBytes, _ := json.Marshal(serialbus.DefaultDualPorts(defaultPort1, ""))
		devsBytes, _ := json.Marshal(DefaultConfiguredDevices())
		_, err = db.Exec(`INSERT INTO air_device_config(id, revision, serial_ports_json, devices_json) VALUES(1, 1, ?, ?)`, string(portsBytes), string(devsBytes))
		if err != nil {
			return err
		}
	}

	for tid := 1; tid <= 3; tid++ {
		_, err = db.Exec(`INSERT OR IGNORE INTO air_tank_settings(tank_id, low_level, start_level, stop_level, delay_minutes, valve_mode, revision) VALUES(?, 0.2, 1.0, 1.5, 2, 'auto', 1)`, tid)
		if err != nil {
			return err
		}
	}
	_, err = db.Exec(`INSERT OR IGNORE INTO air_acquisition_settings(id, interval_seconds, revision) VALUES(1, 60, 1)`)
	return err
}
