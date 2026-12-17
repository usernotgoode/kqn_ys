package protocols

import (
	"errors"
	"fmt"

	"ihmeng.cn/linux-client/internal/serialbus"
)

type ProtocolSpec struct {
	ID                  string   `json:"id"`
	Label               string   `json:"label"`
	Kinds               []string `json:"kinds"`
	Profiles            []string `json:"profiles,omitempty"`
	InputChans          []int    `json:"input_channels,omitempty"`
	OutputChans         []int    `json:"output_channels,omitempty"`
	DisplayZones        bool     `json:"display_zones,omitempty"`
	TemperatureRegister bool     `json:"temperature_register,omitempty"`
	Baudrate            int      `json:"baudrate,omitempty"`
	Baudrates           []int    `json:"baudrates,omitempty"`
	Bytesize            int      `json:"bytesize,omitempty"`
	Parity              string   `json:"parity,omitempty"`
	Parities            []string `json:"parities,omitempty"`
	Stopbits            int      `json:"stopbits,omitempty"`
	Pending             bool     `json:"pending,omitempty"`
}

var ProtocolAliases = map[string]string{
	"pinquan_8do": "pqw_8do_rtu",
}

func CanonicalProtocol(id string) string {
	if target, ok := ProtocolAliases[id]; ok {
		return target
	}
	return id
}

var Catalog = map[string]ProtocolSpec{
	"jixun_liquid_pressure": {
		ID: "jixun_liquid_pressure", Label: "极讯液位压力传感器", Kinds: []string{"pressure"},
	},
	"jixun_temperature": {
		ID: "jixun_temperature", Label: "极讯温度传感器", Kinds: []string{"temperature"},
	},
	"reference_th_rtu": {
		ID: "reference_th_rtu", Label: "兆泰盛温湿度传感器", Kinds: []string{"temperature"},
	},
	"yaocheng_valve_rtu": {
		ID: "yaocheng_valve_rtu", Label: "耀成电动球阀", Kinds: []string{"valve"},
	},
	"zxq_valve_rtu": {
		ID: "zxq_valve_rtu", Label: "ZXQ电动球阀", Kinds: []string{"valve"},
	},
	"wide_lcd_flow_rtu": {
		ID: "wide_lcd_flow_rtu", Label: "鑫华流量计", Kinds: []string{"flow"},
	},
	"din_rail_energy_meter_rtu": {
		ID: "din_rail_energy_meter_rtu", Label: "导轨式智能电表", Kinds: []string{"energy_meter"},
		Baudrate: 2400, Baudrates: []int{1200, 2400, 4800, 9600},
		Bytesize: 8, Parity: "E", Parities: []string{"E", "N", "O"}, Stopbits: 1,
	},
	"pqw_8do_rtu": {
		ID: "pqw_8do_rtu", Label: "品全微8路输出继电器", Kinds: []string{"relay"},
		Profiles: []string{"8do"}, InputChans: []int{}, OutputChans: []int{1, 2, 3, 4, 5, 6, 7, 8},
	},
	"zhongsheng_4di4do_rtu": {
		ID: "zhongsheng_4di4do_rtu", Label: "中盛4路输入4路输出继电器", Kinds: []string{"relay"},
		Profiles: []string{"4di4do"}, InputChans: []int{1, 2, 3, 4}, OutputChans: []int{1, 2, 3, 4},
	},
	"zhongsheng_8di8do_rtu": {
		ID: "zhongsheng_8di8do_rtu", Label: "中盛8路输入8路输出继电器", Kinds: []string{"relay"},
		Profiles: []string{"8di8do"}, InputChans: []int{1, 2, 3, 4, 5, 6, 7, 8}, OutputChans: []int{1, 2, 3, 4, 5, 6, 7, 8},
	},
	"yufeng_yf810_rtu": {
		ID: "yufeng_yf810_rtu", Label: "誉峰变频器", Kinds: []string{"vfd"},
	},
	"onbon_bx6_serial": {
		ID: "onbon_bx6_serial", Label: "仰邦LED显示屏", Kinds: []string{"display"},
	},
	"zhongliang_font_serial": {
		ID: "zhongliang_font_serial", Label: "中量科技LED显示屏（字库协议）", Kinds: []string{"display"}, DisplayZones: true, Bytesize: 8,
	},
	"zhongliang_float_rtu": {
		ID: "zhongliang_float_rtu", Label: "中量科技LED显示屏（数字协议）", Kinds: []string{"display"}, TemperatureRegister: true,
	},
	"beijing_hongrun_temperature": {
		ID: "beijing_hongrun_temperature", Label: "北京弘润温度传感器", Kinds: []string{"temperature"}, Pending: true,
	},
}

func init() {
	for id, spec := range Catalog {
		if id == "zhongliang_font_serial" || spec.Pending {
			continue
		}
		if spec.Baudrate == 0 {
			spec.Baudrate = 9600
		}
		if spec.Bytesize == 0 {
			spec.Bytesize = 8
		}
		if spec.Parity == "" {
			spec.Parity = "N"
		}
		if spec.Stopbits == 0 {
			spec.Stopbits = 1
		}
		Catalog[id] = spec
	}
}

type WriteResult struct {
	Message            string  `json:"message"`
	RegisterConfirmed  bool    `json:"register_confirmed"`
	FeedbackConfirmed  bool    `json:"feedback_confirmed"`
	Commanded          any     `json:"commanded,omitempty"`
	DeviceSetpoint     *float64 `json:"device_setpoint,omitempty"`
	Simulation         bool    `json:"simulation"`
}

type DriverOptions struct {
	PackedInputs         bool
	MonitorMotion        bool
	DisplayZones         []int
	DisplayRegister      int
	HumidityRegister     *int
	RearTempRegister     *int
	RearHumidityRegister *int
}

type Driver interface {
	Read(address int) (serialbus.DeviceReading, error)
	Write(address int, capability string, value any, guard func() error) (WriteResult, error)
}

type DisplayDriver interface {
	Driver
	ReadDisplay(address int, nowMono float64, lines []string, floatVals map[string]*float64, deferHeavy bool) (serialbus.DeviceReading, bool, error)
}

func CreateDriver(protocol string, tr serialbus.Transport, opts DriverOptions) (Driver, error) {
	canon := CanonicalProtocol(protocol)
	spec, ok := Catalog[canon]
	if !ok {
		return nil, fmt.Errorf("未知的设备协议: %s", protocol)
	}
	if spec.Pending {
		return nil, errors.New("设备协议尚未接入")
	}
	switch canon {
	case "jixun_liquid_pressure":
		return &JixunLiquidPressureDriver{tr: tr}, nil
	case "jixun_temperature":
		return &JixunTemperatureDriver{tr: tr}, nil
	case "reference_th_rtu":
		return &ReferenceTHDriver{tr: tr}, nil
	case "wide_lcd_flow_rtu":
		return &WideLCDFlowDriver{tr: tr}, nil
	case "din_rail_energy_meter_rtu":
		return &DinRailEnergyMeterDriver{tr: tr}, nil
	case "yaocheng_valve_rtu":
		return &YaochengValveDriver{tr: tr}, nil
	case "zxq_valve_rtu":
		return &ZXQValveDriver{tr: tr}, nil
	case "pqw_8do_rtu":
		return NewPqwRelayDriver(tr), nil
	case "zhongsheng_4di4do_rtu":
		return NewZhongsheng4DI4DODriver(tr), nil
	case "zhongsheng_8di8do_rtu":
		return NewZhongsheng8DI8DODriver(tr, opts.PackedInputs), nil
	case "yufeng_yf810_rtu":
		return NewYufengYF810Driver(tr, opts.MonitorMotion), nil
	case "onbon_bx6_serial":
		return NewOnbonDisplayDriver(tr), nil
	case "zhongliang_font_serial":
		return NewZhongliangFontDriver(tr, opts.DisplayZones), nil
	case "zhongliang_float_rtu":
		return NewZhongliangFloatDriverMulti(tr, opts.DisplayRegister, opts.HumidityRegister, opts.RearTempRegister, opts.RearHumidityRegister), nil
	default:
		return nil, fmt.Errorf("未实现的设备协议: %s", canon)
	}
}
