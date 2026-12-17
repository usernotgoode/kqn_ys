import type { ShedId } from "./state";

type Metric = "temperature" | "humidity";
type SensorReading = { quality: string; stale?: boolean; values: Record<string, unknown> };

export const MIN_SENSOR_TEMPERATURE = -20;
export const MAX_SENSOR_TEMPERATURE = 100;

// 实时温湿度显示：温度取 -20–100°C、湿度取 0–100%RH 范围内的有效真实读数。
// 每个指标分别过滤，不修改源读数、历史、上传或后台控制平均值。
export function sensorAverage(readings: Record<string, SensorReading>, shed: ShedId, metric: Metric): number | null {
  const min = metric === "temperature" ? MIN_SENSOR_TEMPERATURE : 0;
  const max = metric === "temperature" ? MAX_SENSOR_TEMPERATURE : 100;
  const values = [1, 2, 3].flatMap(number => {
    const reading = readings[`${shed}.sensor${number}`];
    const value = reading?.values?.[metric];
    return reading?.quality === "good" && !reading.stale
      && typeof value === "number" && Number.isFinite(value) && value >= min && value <= max ? [value] : [];
  });
  return values.length ? values.reduce((sum, value) => sum + value, 0) / values.length : null;
}
