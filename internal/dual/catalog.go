package dual

import (
	"crypto/sha256"
	"database/sql"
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

const CatalogVersion = 7

type DualCatalogSlot struct {
	ID                 string           `json:"id"`
	Name               string           `json:"name"`
	Kind               string           `json:"kind"`
	Shed               string           `json:"shed"`
	ProtocolHint       string           `json:"protocol_hint"`
	Shared             bool             `json:"shared"`
	AccessMethods      []string         `json:"access_methods"`
	IOProfile          any              `json:"io_profile"`
	ModuleTag          any              `json:"module_tag"`
	Brand              string           `json:"brand"`
	Signal             *string          `json:"signal"`
	IOChannels         any              `json:"io_channels"`
	Drivers            []map[string]any `json:"drivers"`
	AvailableProtocols []map[string]any `json:"available_protocols"`
}

type DualAccess struct {
	Type     string `json:"type"`
	Bus      string `json:"bus,omitempty"`
	Baudrate int    `json:"baudrate,omitempty"`
	Bytesize int    `json:"bytesize,omitempty"`
	Parity   string `json:"parity,omitempty"`
	Stopbits int    `json:"stopbits,omitempty"`
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Module   string `json:"module,omitempty"`
	Channel  *int   `json:"channel"`
	// LED 扩展可选字段
	Zones            []int `json:"zones,omitempty"`
	Register         *int  `json:"register,omitempty"`
	HumidityRegister *int  `json:"humidity_register,omitempty"`
}

type DualDeviceRow struct {
	ID       string         `json:"id"`
	Name     string         `json:"name,omitempty"`
	Enabled  bool           `json:"enabled"`
	Protocol string         `json:"protocol"`
	Address  *int           `json:"address"`
	Access   map[string]any `json:"access"`
}

var legacyRelayDefaults = map[string][2]string{
	"front.relay":  {"485继电器8路输出", "pqw_8do_rtu"},
	"rear.relay":   {"485继电器4路输入4路输出", "zhongsheng_4di4do_rtu"},
	"front.relay3": {"485继电器8路输入8路输出", "zhongsheng_8di8do_rtu"},
}

var dualRelayIDRe = regexp.MustCompile(`^relay\.[a-z0-9_]{1,32}$`)

func IsDualRelayID(id string) bool {
	if _, ok := legacyRelayDefaults[id]; ok {
		return true
	}
	return dualRelayIDRe.MatchString(id)
}

func IsRearInstrumentID(id string) bool {
	return id == "rear.valve" || id == "rear.flow"
}

func strPtr(s string) *string { return &s }
func intPtr(v int) *int       { return &v }

func buildDualDriverMetadata() map[string]map[string]any {
	m := map[string]map[string]any{
		"reference_th_rtu": {
			"label": "兆泰盛温湿度传感器", "kinds": []string{"temperature"}, "real": true,
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		"yaocheng_valve_rtu": {
			"label": "耀成电动球阀", "kinds": []string{"valve"}, "real": true,
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		"zxq_valve_rtu": {
			"label": "ZXQ电动球阀", "kinds": []string{"valve"}, "real": true,
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		"wide_lcd_flow_rtu": {
			"label": "鑫华流量计", "kinds": []string{"flow"}, "real": true,
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		"pqw_8do_rtu": {
			"label": "品全微8路输出继电器", "kinds": []string{"relay"}, "real": true,
			"profiles": []string{"8do"},
			"channels": map[string][]int{"input": {}, "output": {1, 2, 3, 4, 5, 6, 7, 8}},
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		"zhongsheng_4di4do_rtu": {
			"label": "中盛4路输入4路输出继电器", "kinds": []string{"relay"}, "real": true,
			"profiles": []string{"4di4do"},
			"channels": map[string][]int{"input": {1, 2, 3, 4}, "output": {1, 2, 3, 4}},
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		"zhongsheng_8di8do_rtu": {
			"label": "中盛8路输入8路输出继电器", "kinds": []string{"relay"}, "real": true,
			"profiles": []string{"8di8do"},
			"channels": map[string][]int{"input": {1, 2, 3, 4, 5, 6, 7, 8}, "output": {1, 2, 3, 4, 5, 6, 7, 8}},
			"baudrate": 38400, "baudrates": []int{38400, 9600}, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		"yufeng_yf810_rtu": {
			"label": "誉峰变频器", "kinds": []string{"vfd"}, "real": true,
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		"onbon_bx6_serial": {
			"label": "仰邦LED显示屏", "kinds": []string{"display"}, "real": true,
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "access": "rs485",
		},
		"zhongliang_font_serial": {
			"label": "中量科技LED显示屏", "kinds": []string{"display"}, "real": true,
			"bytesize": 8, "display_zones": true, "access": "rs485",
		},
		"zhongliang_float_rtu": {
			"label": "中量科技LED显示屏", "kinds": []string{"display"}, "real": true,
			"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1, "humidity_register": true, "access": "rs485",
		},
	}
	for _, baseKey := range []string{"reference_th_rtu", "yaocheng_valve_rtu", "zxq_valve_rtu", "wide_lcd_flow_rtu", "yufeng_yf810_rtu"} {
		base := m[baseKey]
		m[baseKey+"_tcp"] = map[string]any{
			"label":  fmt.Sprintf("%s（RTU透传）", base["label"]),
			"kinds":  base["kinds"],
			"real":   true,
			"access": "tcp",
			"base":   baseKey,
		}
	}
	return m
}

var dualDriversMeta = buildDualDriverMetadata()

func AllowedDualRelayDrivers() []map[string]any {
	order := []string{"pqw_8do_rtu", "zhongsheng_4di4do_rtu", "zhongsheng_8di8do_rtu"}
	out := make([]map[string]any, 0, len(order))
	for _, k := range order {
		meta := dualDriversMeta[k]
		cp := make(map[string]any, len(meta)+1)
		cp["id"] = k
		for mk, mv := range meta {
			cp[mk] = mv
		}
		out = append(out, cp)
	}
	return out
}

func AllowedDriversForKind(kind string) []map[string]any {
	if kind == "relay" {
		return AllowedDualRelayDrivers()
	}
	var keys []string
	for k := range dualDriversMeta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []map[string]any
	for _, k := range keys {
		meta := dualDriversMeta[k]
		kinds, _ := meta["kinds"].([]string)
		matched := false
		for _, kd := range kinds {
			if kd == kind {
				matched = true
				break
			}
		}
		if matched {
			cp := make(map[string]any, len(meta)+1)
			cp["id"] = k
			for mk, mv := range meta {
				cp[mk] = mv
			}
			out = append(out, cp)
		}
	}
	if out == nil {
		out = []map[string]any{}
	}
	return out
}

func makeFixedSlot(id, name, kind, protoHint string) DualCatalogSlot {
	shed := strings.Split(id, ".")[0]
	elec := kind == "switch" || kind == "solenoid" || kind == "atomizer"
	var methods []string
	var sig *string
	if elec {
		methods = []string{"electrical"}
		if kind == "switch" {
			sig = strPtr("input")
		} else {
			sig = strPtr("output")
		}
	} else {
		methods = []string{"rs485", "tcp"}
	}
	drvs := AllowedDriversForKind(kind)
	return DualCatalogSlot{
		ID:                 id,
		Name:               name,
		Kind:               kind,
		Shed:               shed,
		ProtocolHint:       protoHint,
		Shared:             false,
		AccessMethods:      methods,
		Signal:             sig,
		Drivers:            drvs,
		AvailableProtocols: drvs,
	}
}

func BaseDualCatalog(rearInstruments bool) []DualCatalogSlot {
	slots := []DualCatalogSlot{
		makeFixedSlot("front.sensor1", "温湿度传感器组一", "temperature", "兆泰盛温湿度传感器"),
		makeFixedSlot("front.sensor2", "温湿度传感器组二", "temperature", "兆泰盛温湿度传感器"),
		makeFixedSlot("front.sensor3", "温湿度传感器组三", "temperature", "兆泰盛温湿度传感器"),
		makeFixedSlot("rear.sensor1", "温湿度传感器组一", "temperature", "兆泰盛温湿度传感器"),
		makeFixedSlot("rear.sensor2", "温湿度传感器组二", "temperature", "兆泰盛温湿度传感器"),
		makeFixedSlot("rear.sensor3", "温湿度传感器组三", "temperature", "兆泰盛温湿度传感器"),
		makeFixedSlot("front.valve", "电动球阀", "valve", "ZXQ电动球阀"),
		makeFixedSlot("front.flow", "流量计", "flow", "鑫华流量计"),
		makeFixedSlot("front.water", "雾化供水电磁阀", "solenoid", ""),
		makeFixedSlot("rear.water", "电磁阀2", "solenoid", ""),
		makeFixedSlot("front.spray", "喷淋电磁阀", "solenoid", ""),
		makeFixedSlot("front.atomizer1", "超声波雾化器1", "atomizer", ""),
		makeFixedSlot("front.atomizer2", "超声波雾化器2", "atomizer", ""),
		makeFixedSlot("front.display", "LED屏", "display", "仰邦LED显示屏"),
		makeFixedSlot("rear.left.slow", "前行程开关", "switch", ""),
		makeFixedSlot("rear.left.stop", "行程开关2", "switch", ""),
		makeFixedSlot("rear.right.slow", "行程开关3", "switch", ""),
		makeFixedSlot("rear.right.stop", "后行程开关", "switch", ""),
		makeFixedSlot("rear.vfd1", "变频器", "vfd", "誉峰变频器"),
		makeFixedSlot("rear.vfd2", "变频器2", "vfd", "誉峰变频器"),
	}
	if rearInstruments {
		slots = append(slots,
			makeFixedSlot("rear.valve", "电动球阀", "valve", ""),
			makeFixedSlot("rear.flow", "流量计", "flow", ""),
		)
	}
	return slots
}

func BuildRelayCatalogSlot(row DualDeviceRow) DualCatalogSlot {
	relayDrivers := AllowedDualRelayDrivers()
	ch := map[string][]int{"input": {}, "output": {}}
	if meta, ok := dualDriversMeta[protocols.CanonicalProtocol(row.Protocol)]; ok {
		if c, ok2 := meta["channels"].(map[string][]int); ok2 {
			ch = c
		}
	}
	name := strings.TrimSpace(row.Name)
	if name == "" {
		if def, ok := legacyRelayDefaults[row.ID]; ok {
			name = def[0]
		} else {
			name = "继电器"
		}
	}
	return DualCatalogSlot{
		ID:                 row.ID,
		Name:               name,
		Kind:               "relay",
		Shed:               "front",
		Shared:             true,
		AccessMethods:      []string{"rs485"},
		IOChannels:         ch,
		Drivers:            relayDrivers,
		AvailableProtocols: relayDrivers,
	}
}

var defaultDualEndpoints = map[string]struct {
	Proto string
	Addr  *int
}{
	"front.sensor1": {"reference_th_rtu", intPtr(50)},
	"front.sensor2": {"reference_th_rtu", intPtr(51)},
	"front.sensor3": {"reference_th_rtu", intPtr(52)},
	"rear.sensor1":  {"reference_th_rtu", intPtr(53)},
	"rear.sensor2":  {"reference_th_rtu", intPtr(54)},
	"rear.sensor3":  {"reference_th_rtu", intPtr(55)},
	"front.valve":   {"zxq_valve_rtu", intPtr(7)},
	"front.flow":    {"wide_lcd_flow_rtu", intPtr(10)},
	"front.display": {"onbon_bx6_serial", intPtr(13)},
	"rear.vfd1":     {"yufeng_yf810_rtu", intPtr(3)},
	"rear.vfd2":     {"yufeng_yf810_rtu", intPtr(4)},
}

func DefaultDualDevices() []DualDeviceRow {
	slots := BaseDualCatalog(false)
	out := make([]DualDeviceRow, 0, len(slots))
	for _, s := range slots {
		if s.Signal != nil {
			out = append(out, DualDeviceRow{
				ID:       s.ID,
				Enabled:  false,
				Protocol: "",
				Address:  nil,
				Access:   map[string]any{"type": "electrical", "module": "", "channel": nil},
			})
			continue
		}
		ep := defaultDualEndpoints[s.ID]
		var addr *int
		if ep.Addr != nil {
			v := *ep.Addr
			addr = &v
		}
		out = append(out, DualDeviceRow{
			ID:       s.ID,
			Enabled:  false,
			Protocol: ep.Proto,
			Address:  addr,
			Access: map[string]any{
				"type": "rs485", "bus": "primary",
				"baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1,
			},
		})
	}
	return out
}

func ValidateDualConfiguration(rows []DualDeviceRow, ports []serialbus.PortConfig) ([]DualDeviceRow, bool, error) {
	portMap := make(map[string]serialbus.PortConfig, len(ports))
	for _, p := range ports {
		portMap[p.ID] = p
	}

	fixedByID := make(map[string]DualDeviceRow)
	relayByID := make(map[string]DualDeviceRow)
	var relayOrder []string
	relayNames := make(map[string]bool)
	hasRearInst := false

	for _, r := range rows {
		if IsRearInstrumentID(r.ID) {
			hasRearInst = true
		}
		if IsDualRelayID(r.ID) {
			if _, dup := relayByID[r.ID]; dup {
				return nil, false, errors.New("继电器标识重复。")
			}
			canon := protocols.CanonicalProtocol(r.Protocol)
			if canon != "pqw_8do_rtu" && canon != "zhongsheng_4di4do_rtu" && canon != "zhongsheng_8di8do_rtu" {
				return nil, false, errors.New("不支持的继电器协议型号。")
			}
			r.Protocol = canon
			name := strings.TrimSpace(r.Name)
			if name == "" {
				if def, ok := legacyRelayDefaults[r.ID]; ok && def[0] != "" {
					name = def[0]
				} else {
					name = protocols.Catalog[canon].Label
				}
			}
			if len([]rune(name)) > 40 {
				return nil, false, errors.New("请填写继电器名称（1–40个字符）。")
			}
			if relayNames[name] {
				return nil, false, fmt.Errorf("继电器名称「%s」不能重复。", name)
			}
			if !r.Enabled {
				return nil, false, errors.New("已添加的继电器直接生效；若不使用请删除该继电器。")
			}
			r.Name = name
			relayNames[name] = true
			relayByID[r.ID] = r
			relayOrder = append(relayOrder, r.ID)
		} else {
			fixedByID[r.ID] = r
		}
	}

	slots := BaseDualCatalog(hasRearInst)
	if len(fixedByID) != len(slots) {
		return nil, false, errors.New("固定设备编号或棚位不匹配。")
	}
	for _, s := range slots {
		if _, ok := fixedByID[s.ID]; !ok {
			return nil, false, errors.New("固定设备编号或棚位不匹配。")
		}
	}

	busAddrs := make(map[string]string)
	usedRelayCh := make(map[string]string)

	validateBusDevice := func(id, name string, row *DualDeviceRow) error {
		if row.Access == nil {
			return fmt.Errorf("「%s」缺少接入配置。", name)
		}
		accType, _ := row.Access["type"].(string)
		if accType == "rs485" {
			bus, _ := row.Access["bus"].(string)
			pCfg, ok := portMap[bus]
			if !ok {
				return fmt.Errorf("「%s」选择的串口不存在。", name)
			}
			row.Access["baudrate"] = pCfg.Baudrate
			row.Access["bytesize"] = pCfg.Bytesize
			row.Access["parity"] = pCfg.Parity
			row.Access["stopbits"] = pCfg.Stopbits
			if row.Enabled {
				if row.Protocol == "" || strings.HasSuffix(row.Protocol, "_tcp") {
					return fmt.Errorf("请为「%s」选择有效的串口协议。", name)
				}
				if row.Address == nil || *row.Address < 1 || *row.Address > 247 {
					return fmt.Errorf("「%s」的站号须为 1–247。", name)
				}
				key := fmt.Sprintf("%s:%d", bus, *row.Address)
				if prev, dup := busAddrs[key]; dup {
					return fmt.Errorf("同一串口上「%s」与「%s」站号 %d 冲突。", prev, name, *row.Address)
				}
				busAddrs[key] = name
			}
		} else if accType == "tcp" {
			host, _ := row.Access["host"].(string)
			portVal := toIntDefault(row.Access["port"], 0)
			if row.Enabled {
				if strings.TrimSpace(host) == "" || portVal < 1 || portVal > 65535 {
					return fmt.Errorf("请为「%s」填写有效的 TCP 地址与端口。", name)
				}
				if row.Address == nil || *row.Address < 1 || *row.Address > 247 {
					return fmt.Errorf("「%s」的从站地址须为 1–247。", name)
				}
			}
		} else {
			return fmt.Errorf("「%s」不支持该接入方式。", name)
		}
		return nil
	}

	for _, rid := range relayOrder {
		rr := relayByID[rid]
		if err := validateBusDevice(rid, rr.Name, &rr); err != nil {
			return nil, false, err
		}
		relayByID[rid] = rr
	}

	out := make([]DualDeviceRow, 0, len(slots)+len(relayOrder))
	for _, s := range slots {
		row := fixedByID[s.ID]
		if s.Signal != nil {
			accType, _ := row.Access["type"].(string)
			if accType != "electrical" {
				return nil, false, fmt.Errorf("「%s」仅支持电控接入。", s.Name)
			}
			mod, _ := row.Access["module"].(string)
			chPtr := toOptionalInt(row.Access["channel"])
			if mod == "" {
				if chPtr != nil {
					return nil, false, errors.New("未选择继电器时不能设置通道。")
				}
				if row.Enabled {
					return nil, false, fmt.Errorf("启用「%s」必须选择继电器和通道。", s.Name)
				}
				row.Access = map[string]any{"type": "electrical", "module": "", "channel": nil}
				out = append(out, row)
				continue
			}
			rel, ok := relayByID[mod]
			if !ok {
				return nil, false, fmt.Errorf("「%s」所选继电器不存在，请重新选择。", s.Name)
			}
			spec := protocols.Catalog[protocols.CanonicalProtocol(rel.Protocol)]
			avail := spec.OutputChans
			prefix := "B"
			if *s.Signal == "input" {
				avail = spec.InputChans
				prefix = "A"
			}
			if chPtr != nil {
				valid := false
				for _, a := range avail {
					if a == *chPtr {
						valid = true
						break
					}
				}
				if !valid {
					return nil, false, fmt.Errorf("「%s」的型号不支持「%s」绑定的%s%d通道。", rel.Name, s.Name, prefix, *chPtr)
				}
				ck := fmt.Sprintf("%s:%s:%d", mod, *s.Signal, *chPtr)
				if prev, dup := usedRelayCh[ck]; dup {
					return nil, false, fmt.Errorf("%s的%s%d通道已分配给%s，请选择其他通道。", rel.Name, prefix, *chPtr, prev)
				}
				usedRelayCh[ck] = s.Name
			}
			if row.Enabled && chPtr == nil {
				return nil, false, fmt.Errorf("启用「%s」必须选择通道。", s.Name)
			}
			var chVal any
			if chPtr != nil {
				chVal = *chPtr
			}
			row.Access = map[string]any{"type": "electrical", "module": mod, "channel": chVal}
			out = append(out, row)
			continue
		}

		if err := validateBusDevice(s.ID, s.Name, &row); err != nil {
			return nil, false, err
		}
		out = append(out, row)
	}
	for _, rid := range relayOrder {
		out = append(out, relayByID[rid])
	}
	return out, hasRearInst, nil
}

func ApplyRearInstrumentsSwitch(rows, saved []DualDeviceRow, installed bool, ports []serialbus.PortConfig) ([]DualDeviceRow, []DualDeviceRow) {
	var curInst []DualDeviceRow
	var without []DualDeviceRow
	for _, r := range rows {
		if IsRearInstrumentID(r.ID) {
			curInst = append(curInst, r)
		} else {
			without = append(without, r)
		}
	}
	if installed == (len(curInst) > 0) {
		return rows, saved
	}
	if !installed {
		savedNext := make([]DualDeviceRow, 0, len(curInst))
		for _, r := range curInst {
			r.Enabled = false
			savedNext = append(savedNext, r)
		}
		return without, savedNext
	}
	restored := saved
	if len(restored) == 0 {
		restored = []DualDeviceRow{
			{ID: "rear.valve", Enabled: false, Protocol: "", Address: nil, Access: map[string]any{"type": "rs485", "bus": "primary", "baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1}},
			{ID: "rear.flow", Enabled: false, Protocol: "", Address: nil, Access: map[string]any{"type": "rs485", "bus": "primary", "baudrate": 9600, "bytesize": 8, "parity": "N", "stopbits": 1}},
		}
	}
	portIDs := make(map[string]bool, len(ports))
	for _, p := range ports {
		portIDs[p.ID] = true
	}
	firstBus := "primary"
	if len(ports) > 0 {
		firstBus = ports[0].ID
	}
	for i := range restored {
		if accType, _ := restored[i].Access["type"].(string); accType == "rs485" {
			if bus, _ := restored[i].Access["bus"].(string); !portIDs[bus] {
				restored[i].Access["bus"] = firstBus
			}
		}
	}
	return append(without, restored...), saved
}

// 温湿度显示调整与设备身份 device.json
type MetricAdjustment struct {
	Mode  string  `json:"mode"`
	Value float64 `json:"value"`
}

type ShedAdjustment struct {
	Temperature MetricAdjustment `json:"temperature"`
	Humidity    MetricAdjustment `json:"humidity"`
}

type DisplayAdjustments struct {
	Revision int                       `json:"revision"`
	Sheds    map[string]ShedAdjustment `json:"sheds"`
}

type DualDeviceFile struct {
	Schema             int                `json:"schema"`
	DeviceName         string             `json:"device_name"`
	DeviceCode         string             `json:"device_code"`
	LockScreenName     string             `json:"lock_screen_name"`
	DisplayAdjustments DisplayAdjustments `json:"display_adjustments"`
}

func DefaultDisplayAdjustments() DisplayAdjustments {
	def := ShedAdjustment{
		Temperature: MetricAdjustment{Mode: "factor", Value: 1},
		Humidity:    MetricAdjustment{Mode: "factor", Value: 1},
	}
	return DisplayAdjustments{
		Revision: 0,
		Sheds:    map[string]ShedAdjustment{"front": def, "rear": def},
	}
}

func ApplyAdjustment(val *float64, adj MetricAdjustment, isHumidity bool) *float64 {
	return ApplyAdjustmentDigits(val, adj, isHumidity, 1)
}

// ApplyAdjustmentDigits 严格按参考实现顺序执行：
// ① 过滤原始合法范围（温度 -20..100°C / 湿度 0..100%RH，超界返回 nil 不伪造）；
// ② 乘系数或加偏移；
// ③ 钳制显示上限（温度 -20..55°C / 湿度 0..100%RH）；
// ④ 按指定小数位舍入（LED 1 位，历史与 MQTT 3 位）。
func ApplyAdjustmentDigits(val *float64, adj MetricAdjustment, isHumidity bool, digits int) *float64 {
	if val == nil || math.IsNaN(*val) || math.IsInf(*val, 0) {
		return nil
	}
	if isHumidity {
		if *val < 0.0 || *val > 100.0 {
			return nil
		}
	} else {
		if *val < -20.0 || *val > 100.0 {
			return nil
		}
	}
	var res float64
	if adj.Mode == "offset" {
		res = *val + adj.Value
	} else {
		f := adj.Value
		if f <= 0 {
			f = 1
		}
		res = *val * f
	}
	if math.IsNaN(res) || math.IsInf(res, 0) {
		return nil
	}
	if isHumidity {
		if res < 0 {
			res = 0
		} else if res > 100 {
			res = 100
		}
	} else {
		if res < -20 {
			res = -20
		} else if res > 55 {
			res = 55
		}
	}
	scale := math.Pow10(digits)
	res = math.Round(res*scale) / scale
	return &res
}

var (
	DefaultDeviceName = "一号养生棚"
	DefaultDeviceCode = "curing-001"
)

func ReadDualDeviceFile(dataDir string) (DualDeviceFile, string, error) {
	p := filepath.Join(dataDir, "config", "device.json")
	def := DualDeviceFile{
		Schema:             1,
		DeviceName:         DefaultDeviceName,
		DeviceCode:         DefaultDeviceCode,
		LockScreenName:     "艾环梦",
		DisplayAdjustments: DefaultDisplayAdjustments(),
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
	var rec DualDeviceFile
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
	if len(rec.DisplayAdjustments.Sheds) == 0 {
		rec.DisplayAdjustments = DefaultDisplayAdjustments()
	}
	sum := sha256.Sum256(raw)
	return rec, hex.EncodeToString(sum[:]), nil
}

func SaveDualIdentity(dataDir, name, code string, lockName *string, expectedRev string) (DualDeviceFile, string, int, error) {
	validName, validCode, err := core.ValidateIdentity(name, code)
	if err != nil {
		return DualDeviceFile{}, "", 400, err
	}
	cur, curRev, err := ReadDualDeviceFile(dataDir)
	if err != nil {
		return DualDeviceFile{}, "", 503, errors.New("读取设备身份配置失败。")
	}
	if curRev != expectedRev {
		return DualDeviceFile{}, "", 409, errors.New("设备配置已被其他页面或维护人员修改，请重新载入后再保存。")
	}
	nextLock := cur.LockScreenName
	if lockName != nil {
		vl, lErr := core.ValidateLockName(*lockName)
		if lErr != nil {
			return DualDeviceFile{}, "", 400, lErr
		}
		nextLock = vl
	}
	cur.DeviceName = validName
	cur.DeviceCode = validCode
	cur.LockScreenName = nextLock
	p := filepath.Join(dataDir, "config", "device.json")
	if err := core.WriteAtomicJSON(p, cur); err != nil {
		return DualDeviceFile{}, "", 503, errors.New("写入设备身份配置失败。")
	}
	raw, _ := os.ReadFile(p)
	sum := sha256.Sum256(raw)
	return cur, hex.EncodeToString(sum[:]), 200, nil
}

func SaveDualDisplayAdjustments(dataDir string, sheds map[string]ShedAdjustment, expectedRev int) (DisplayAdjustments, int, error) {
	for _, sKey := range []string{"front", "rear"} {
		sh, ok := sheds[sKey]
		if !ok {
			return DisplayAdjustments{}, 400, errors.New("请同时提交高温前棚和低温后棚的显示设置。")
		}
		for _, m := range []MetricAdjustment{sh.Temperature, sh.Humidity} {
			if math.IsNaN(m.Value) || math.IsInf(m.Value, 0) {
				return DisplayAdjustments{}, 400, errors.New("显示调整数值无效。")
			}
			if m.Mode == "factor" {
				if m.Value <= 0 {
					return DisplayAdjustments{}, 400, errors.New("显示系数必须大于 0。")
				}
			} else if m.Mode != "offset" {
				return DisplayAdjustments{}, 400, errors.New("显示调整模式仅支持系数或偏移。")
			}
		}
	}
	cur, _, err := ReadDualDeviceFile(dataDir)
	if err != nil {
		return DisplayAdjustments{}, 503, errors.New("读取显示设置失败。")
	}
	if cur.DisplayAdjustments.Revision != expectedRev {
		return DisplayAdjustments{}, 409, errors.New("显示设置已被修改，请重新载入。")
	}
	cur.DisplayAdjustments = DisplayAdjustments{
		Revision: expectedRev + 1,
		Sheds:    map[string]ShedAdjustment{"front": sheds["front"], "rear": sheds["rear"]},
	}
	p := filepath.Join(dataDir, "config", "device.json")
	if err := core.WriteAtomicJSON(p, cur); err != nil {
		return DisplayAdjustments{}, 503, errors.New("保存显示设置失败。")
	}
	return cur.DisplayAdjustments, 200, nil
}

func DualHistoryColumns(rearInstalled bool) []map[string]any {
	metricsDef := map[string][]map[string]string{
		"temperature": {
			{"key": "temperature", "label": "温度", "unit": "°C", "type": "number"},
			{"key": "humidity", "label": "湿度", "unit": "%RH", "type": "number"},
		},
		"valve":    {{"key": "opening", "label": "实际开度", "unit": "%", "type": "number"}},
		"flow":     {{"key": "flow", "label": "瞬时流量", "unit": "m³/h", "type": "number"}},
		"switch":   {{"key": "triggered", "label": "触发反馈", "unit": "", "type": "boolean"}},
		"vfd":      {{"key": "frequency", "label": "频率反馈", "unit": "Hz", "type": "number"}},
		"solenoid": {{"key": "enabled", "label": "启停反馈", "unit": "", "type": "boolean"}},
		"atomizer": {{"key": "enabled", "label": "启停反馈", "unit": "", "type": "boolean"}},
	}
	order := map[string]int{
		"temperature": 0, "valve": 1, "flow": 2, "switch": 3, "vfd": 4, "solenoid": 5, "atomizer": 6,
	}
	slots := BaseDualCatalog(rearInstalled)
	var filtered []DualCatalogSlot
	for _, s := range slots {
		if _, ok := metricsDef[s.Kind]; ok {
			filtered = append(filtered, s)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		keyOf := func(d DualCatalogSlot) (int, string, int) {
			if d.Kind == "valve" || d.Kind == "flow" {
				return order["valve"], d.Shed, order[d.Kind]
			}
			return order[d.Kind], "", 0
		}
		ka1, ka2, ka3 := keyOf(a)
		kb1, kb2, kb3 := keyOf(b)
		if ka1 != kb1 {
			return ka1 < kb1
		}
		if ka2 != kb2 {
			return ka2 < kb2
		}
		return ka3 < kb3
	})

	out := make([]map[string]any, 0, len(filtered))
	for _, d := range filtered {
		out = append(out, map[string]any{
			"id":      d.ID,
			"name":    d.Name,
			"shed":    d.Shed,
			"kind":    d.Kind,
			"metrics": metricsDef[d.Kind],
		})
	}
	return out
}

func InitDualDatabase(db *sql.DB, defaultPort1 string) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS dual_config_revisions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	base_revision INTEGER,
	catalog_version INTEGER NOT NULL DEFAULT 7,
	serial_ports_json TEXT NOT NULL,
	devices_json TEXT NOT NULL,
	inactive_rear_json TEXT NOT NULL DEFAULT '[]',
	created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS dual_config_head (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	active_id INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS dual_acq_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	interval_seconds INTEGER NOT NULL DEFAULT 60,
	revision INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS dual_beams (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	bridge TEXT NOT NULL,
	beam_type TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS dual_commands (
	id TEXT PRIMARY KEY,
	action TEXT NOT NULL,
	payload_json TEXT NOT NULL,
	source TEXT NOT NULL DEFAULT 'local',
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL,
	status TEXT NOT NULL,
	result_json TEXT NOT NULL DEFAULT '{}',
	finished_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_dual_cmd_created ON dual_commands(created_at DESC);
CREATE TABLE IF NOT EXISTS dual_tasks (
	id TEXT PRIMARY KEY,
	shed TEXT NOT NULL,
	status TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	data_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_dual_tasks_upd ON dual_tasks(updated_at DESC);
CREATE TABLE IF NOT EXISTS dual_checkpoint (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	data_json TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS dual_samples (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	recorded_at TEXT NOT NULL,
	devices_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_dual_samples_rec ON dual_samples(recorded_at, id);
CREATE TABLE IF NOT EXISTS dual_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	recorded_at TEXT NOT NULL,
	kind TEXT NOT NULL,
	data_json TEXT NOT NULL,
	acknowledged_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_dual_events_id ON dual_events(id DESC);
CREATE TABLE IF NOT EXISTS dual_script_runs (
	id TEXT PRIMARY KEY,
	script_id TEXT NOT NULL,
	version TEXT NOT NULL,
	request_id TEXT NOT NULL UNIQUE,
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL,
	status TEXT NOT NULL,
	result_json TEXT NOT NULL,
	message TEXT NOT NULL
);
`)
	if err != nil {
		return err
	}

	var headCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM dual_config_head`).Scan(&headCount)
	if headCount == 0 {
		portsJSON, _ := json.Marshal(serialbus.DefaultDualPorts(defaultPort1, ""))
		devsJSON, _ := json.Marshal(DefaultDualDevices())
		res, err := db.Exec(`INSERT INTO dual_config_revisions(base_revision, catalog_version, serial_ports_json, devices_json, inactive_rear_json, created_at) VALUES(NULL, 7, ?, ?, '[]', datetime('now'))`,
			string(portsJSON), string(devsJSON))
		if err != nil {
			return err
		}
		firstID, _ := res.LastInsertId()
		_, err = db.Exec(`INSERT INTO dual_config_head(id, active_id) VALUES(1, ?)`, firstID)
		if err != nil {
			return err
		}
	}
	_, err = db.Exec(`INSERT OR IGNORE INTO dual_acq_settings(id, interval_seconds, revision) VALUES(1, 60, 1)`)
	return err
}

func toIntDefault(v any, def int) int {
	switch val := v.(type) {
	case int:
		return val
	case float64:
		return int(val)
	default:
		return def
	}
}

func toOptionalInt(v any) *int {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case int:
		cp := val
		return &cp
	case float64:
		cp := int(val)
		return &cp
	default:
		return nil
	}
}
