import { computed } from "vue";
import { backend, devices, isDeviceConnected, type Device, type Metric } from "./backend";
export { controlDrafts, refillThresholds } from "./tankState";

export const tanks = [
  {
    name: "1号水箱", temperature: "cabinet.temperature1", pressure: "cabinet.pressure1", valve: "cabinet.valve1",
    device: { id: "cabinet.pump1", name: "热源循环泵", label: "热源循环泵" },
  },
  {
    name: "2号水箱", temperature: "cabinet.temperature2", pressure: "cabinet.pressure2", valve: "cabinet.valve2",
    device: { id: "cabinet.purifier1", name: "净水器", label: "净水器" },
  },
  {
    name: "3号水箱", temperature: "cabinet.temperature3", pressure: "cabinet.pressure3", valve: "cabinet.valve3",
    device: { id: "cabinet.hotPump1", name: "热水循环泵", label: "热水循环泵" },
  },
] as const;

export const pumpGroups: { name: string; outputs: { id: string; name: string; label: string }[] }[] = [
  { name: "热源循环泵", outputs: [
    { id: "cabinet.pump1", name: "热源循环泵（主）", label: "主泵" },
    { id: "cabinet.pump2", name: "热源循环泵（备）", label: "备用泵" },
  ] },
  { name: "热水循环泵", outputs: [
    { id: "cabinet.hotPump1", name: "热水循环泵（主）", label: "主泵" },
    { id: "cabinet.hotPump2", name: "热水循环泵（备）", label: "备用泵" },
  ] },
];
export const waterValves = tanks.map(tank => ({ id: tank.valve, name: `${tank.name}补水阀`, label: tank.name }));
export const purifier = { id: "cabinet.purifier1", name: "净水器", label: "净水器" };
export const energyMeter = { id: "cabinet.meter1", name: "导轨式智能电表", protocol_id: "din_rail_energy_meter_rtu" };
const outputs = [...pumpGroups.flatMap(group => group.outputs), ...waterValves, purifier];

export interface RefillSettings {
  low: number | "";
  mid: number | "";
  high: number | "";
  delay_minutes: number | "";
}
export function validateRefillSettings(settings: RefillSettings) {
  if (settings.low === "" || settings.mid === "" || settings.high === "") return "请填写低、中、高三个水位";
  if (![settings.low, settings.mid, settings.high].every(value => typeof value === "number" && Number.isFinite(value) && value >= 0 && value <= 2)) {
    return "水位须在0–2米之间";
  }
  if (!(settings.low < settings.mid && settings.mid < settings.high)) return "请满足 低水位 < 中水位 < 高水位";
  if (!Number.isInteger(settings.delay_minutes) || Number(settings.delay_minutes) < 1 || Number(settings.delay_minutes) > 1440) return "延迟时间须为1–1440之间的整数分钟";
  return "";
}

const temperatureMetric: Metric = { key: "temperature", label: "温度", unit: "°C" };
const pressureMetric: Metric = { key: "level", label: "液位水位", unit: null };
const definitions = [
  ...tanks.flatMap(tank => [
    { id: tank.temperature, name: `${tank.name}温度计`, kind: "temperature", metrics: [temperatureMetric] },
    { id: tank.pressure, name: `${tank.name}液位压力传感器`, kind: "pressure", metrics: [pressureMetric] },
  ]),
  ...outputs.map(output => ({ id: output.id, name: output.name,
    kind: waterValves.some(valve => valve.id === output.id) ? "solenoid" : output.id === purifier.id ? "purifier" : "pump",
    metrics: [{ key: waterValves.some(valve => valve.id === output.id) ? "enabled" : "running", label: "实际反馈", unit: null }],
  })),
  {
    id: energyMeter.id,
    name: energyMeter.name,
    kind: "energy_meter",
    protocol_id: energyMeter.protocol_id,
    metrics: [
      { key: "total_energy", label: "总电能", unit: "kWh" },
      { key: "active_power", label: "总功率", unit: "kW" },
    ],
  },
];

// 固定业务设备清单 ＋ 用户动态添加的继电器实例。
export const displayDevices = computed<Device[]>(() => {
  const fixed = definitions.map(definition => {
    const source = devices.find(device => device.id === definition.id);
    const isElectrical = ["pump", "solenoid", "purifier"].includes(definition.kind);
    return {
      ...definition,
      protocol_label: "",
      enabled: false,
      address: null,
      access: isElectrical ? { type: "electrical", module: "", channel: null } : { type: "rs485", bus: "primary" },
      ...source,
      name: definition.name,
    };
  });
  const relays = devices.filter(device => device.kind === "relay");
  return [...fixed, ...relays];
});

export function sensorNumber(id: string, key: string): number | null {
  const reading = backend.values[id];
  const value = reading?.values[key];
  return isDeviceConnected(id) && typeof value === "number" && Number.isFinite(value) ? value : null;
}
const transmitterUnits = ["无单位", "cm", "mm", "MPa", "Pa", "kPa", "mA"];

function transmitterSample(id: string) {
  const value = sensorNumber(id, "measurement");
  const unit = sensorNumber(id, "unit_code");
  const decimals = sensorNumber(id, "decimals");
  if (value === null || unit === null || !Number.isInteger(unit) || !transmitterUnits[unit]
      || decimals === null || !Number.isInteger(decimals) || decimals < 0 || decimals > 3) return null;
  return { value, unit: transmitterUnits[unit], decimals };
}

export function transmitterReading(id: string) {
  const sample = transmitterSample(id);
  return sample ? sample.value.toFixed(sample.decimals) + " " + sample.unit : null;
}

export function waterLevel(id: string) {
  let metres = sensorNumber(id, "level");
  if (metres === null) {
    const sample = transmitterSample(id);
    if (sample?.unit !== "MPa") return null;
    metres = sample.value * 100;
  }
  return metres >= 0 && metres <= 2 ? metres : null;
}
export function waterLevelState(value: number | null, lowLevel = 0.2, midLevel = 1.0, highLevel = 1.5) {
  if (value === null || !Number.isFinite(value) || value < 0 || value > 2) return "";
  if (value < lowLevel) return "低水位";
  if (value < midLevel) return "水位偏低";
  if (value < highLevel) return "中水位";
  return "高水位";
}

export function outputFeedback(id: string) {
  if (!isDeviceConnected(id)) return "—";
  const reading = backend.values[id];
  const value = reading?.values.running ?? reading?.values.enabled;
  return typeof value === "boolean" ? value ? "开" : "关" : "—";
}

export function meterMetricText(key: string, decimals = 2) {
  const val = sensorNumber(energyMeter.id, key);
  return val === null ? "—" : val.toFixed(decimals);
}
