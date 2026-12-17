import { devices, type Device } from "./equipment";
import { liveSamples, numeric, type Sample } from "./backend";

export interface Metric {
  key: string;
  label: string;
  type: "number" | "boolean";
  unit: string;
  trueLabel?: string;
  falseLabel?: string;
}
export interface HistoryPoint {
  at: number;
  value: number | boolean | null;
}
const numberMetric = (key: string, label: string, unit: string): Metric => ({
  key,
  label,
  unit,
  type: "number",
});
const boolMetric = (
  key: string,
  label: string,
  trueLabel: string,
  falseLabel: string,
): Metric => ({ key, label, trueLabel, falseLabel, unit: "", type: "boolean" });
export function metricsFor(d: Device): Metric[] {
  const communication = boolMetric("connected", "通信连接", "在线", "离线");
  const metrics: Record<Device["kind"], Metric[]> = {
    temperature: [
      numberMetric("temperature", "温度", "°C"),
      numberMetric("humidity", "湿度", "%RH"),
    ],
    valve: [numberMetric("opening", "阀门开度", "%")],
    flow: [numberMetric("flow", "瞬时流量", "m³/h")],
    relay: [],
    display: [],
    atomizer: [boolMetric("enabled", "启停输出", "开", "关")],
    solenoid: [boolMetric("enabled", "启停输出", "开", "关")],
    vfd: [numberMetric("frequency", "输出频率", "Hz")],
    motor: [boolMetric("running", "运行指令", "开", "关")],
    switch: [boolMetric("triggered", "触发状态", "有车", "无车")],
  };
  return d.access.type !== "electrical"
    ? [...metrics[d.kind], communication]
    : metrics[d.kind];
}
export function historyFor(deviceId: string, metricKey: string): HistoryPoint[] {
  const d = devices.find(d => d.id === deviceId);
  if (!d || !metricsFor(d).some(m => m.key === metricKey)) return [];
  return liveSamples.map(s => {
    const r = s.devices[deviceId];
    const valid = !!r && !r.stale && r.quality === "good";
    let value: HistoryPoint["value"] = null;
    if (metricKey === "connected") value = !r || r.quality === "disabled" ? null : valid;
    else if (valid) { const v = r.values[metricKey]; if (typeof v === "boolean" || (typeof v === "number" && Number.isFinite(v))) value = v; }
    return { at: Date.parse(s.recorded_at), value };
  });
}
export function formatHistoryValue(
  value: HistoryPoint["value"],
  metric: Metric,
) {
  if (value === null || (typeof value === "number" && !Number.isFinite(value)))
    return "—";
  if (metric.type === "boolean")
    return typeof value === "boolean"
      ? value
        ? metric.trueLabel!
        : metric.falseLabel!
      : "—";
  return typeof value === "number"
    ? `${value.toFixed(1)}${metric.unit ? " " + metric.unit : ""}`
    : "—";
}

export interface SensorSample {
  at: number;
  sensors: { temperature: number | null; humidity: number | null }[];
}
// 同棚三组传感器按相同采样时刻对齐；历史入库已固化显示调整与钳制值，前端不再二次乘系数。
export function shedSensorHistory(shed: "front" | "rear", samples: Sample[] = liveSamples): SensorSample[] {
  return samples.map(s => ({ at: Date.parse(s.recorded_at), sensors: [1, 2, 3].map(n => ({
    temperature: numeric(s.devices[`${shed}.sensor${n}`], "temperature"),
    humidity: numeric(s.devices[`${shed}.sensor${n}`], "humidity"),
  })) }));
}

export function sampleMetric(sample: Sample, deviceId: string, key: string): number | boolean | null {
  const reading = sample.telemetry ? sample.telemetry.devices[deviceId] : sample.devices[deviceId];
  if (!reading || reading.stale || reading.quality !== "good") return null;
  const value = reading.values[key];
  return typeof value === "boolean" || (typeof value === "number" && Number.isFinite(value)) ? value : null;
}
