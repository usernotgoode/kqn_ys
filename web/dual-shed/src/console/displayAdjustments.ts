import { reactive, readonly, ref } from "vue";
import type { ShedId } from "./state";

export type DisplayMetric = "temperature" | "humidity";
export interface DisplayAdjustment { mode: "factor" | "offset"; value: number }
export type DisplayAdjustments = Record<ShedId, Record<DisplayMetric, DisplayAdjustment>>;
export const displayAdjustmentsKey = "curing-display-adjustments-v1";
export const displayMetrics = ["temperature", "humidity"] as const;
export const displaySheds = ["front", "rear"] as const;

export function defaultDisplayAdjustments(): DisplayAdjustments {
  const metric = (): DisplayAdjustment => ({ mode: "factor", value: 1 });
  return { front: { temperature: metric(), humidity: metric() }, rear: { temperature: metric(), humidity: metric() } };
}
export function adjustmentError(value: unknown): string {
  const config = value as DisplayAdjustments | null;
  for (const shed of displaySheds) for (const metric of displayMetrics) {
    const rule = config?.[shed]?.[metric];
    if (!rule || !["factor", "offset"].includes(rule.mode)) return "请选择有效的调整方式";
    if (typeof rule.value !== "number" || !Number.isFinite(rule.value)) return "请输入有效数值";
    if (rule.mode === "factor" && rule.value <= 0) return "系数必须大于0";
  }
  return "";
}
export interface CabinetDisplaySettings { revision: number; sheds: DisplayAdjustments }

export function legacyAdjustments(storage?: Pick<Storage, "getItem">): DisplayAdjustments | null {
  try {
    const saved = JSON.parse((storage ?? localStorage).getItem(displayAdjustmentsKey) || "null");
    if (saved?.schema === 1 && !adjustmentError(saved.sheds)) return saved.sheds;
  } catch { /* 浏览器可能没有旧版设置。 */ }
  return null;
}
export const displayRevision = ref(0);
const applied = reactive(defaultDisplayAdjustments());
export const displayAdjustments = readonly(applied);
export function adjustmentDraft(): DisplayAdjustments {
  return Object.fromEntries(displaySheds.map(shed => [shed,
    Object.fromEntries(displayMetrics.map(metric => [metric, { ...applied[shed][metric] }]))])) as DisplayAdjustments;
}
export function applyDisplaySettings(settings: CabinetDisplaySettings) {
  if (!Number.isSafeInteger(settings.revision) || settings.revision <= displayRevision.value || adjustmentError(settings.sheds)) return;
  for (const shed of displaySheds) for (const metric of displayMetrics) {
    applied[shed][metric] = { ...settings.sheds[shed][metric] };
  }
  displayRevision.value = settings.revision;
}

export const MIN_DISPLAY_TEMPERATURE = -20;
export const MAX_DISPLAY_TEMPERATURE = 55;
export function clampDisplayMetric(metric: DisplayMetric, value: number): number {
  return metric === "humidity"
    ? Math.max(0, Math.min(100, value))
    : Math.max(MIN_DISPLAY_TEMPERATURE, Math.min(MAX_DISPLAY_TEMPERATURE, value));
}

// 只在实时呈现边界调用；不修改传入数值、采样对象或控制状态（历史入库与 MQTT 已在后端持久化时固化换算及钳制）。
export function adjustedValue(value: number | null | undefined, rule: DisplayAdjustment, metric: DisplayMetric = "temperature"): number | null {
  if (typeof value !== "number" || !Number.isFinite(value)) return null;
  if (typeof rule.value !== "number" || !Number.isFinite(rule.value) || (rule.mode === "factor" && rule.value <= 0)) return null;
  const result = rule.mode === "factor" ? value * rule.value : value + rule.value;
  return Number.isFinite(result) ? clampDisplayMetric(metric, result) : null;
}
export function displayValue(shed: ShedId, metric: DisplayMetric, value: number | null | undefined): number | null {
  return adjustedValue(value, applied[shed][metric], metric);
}
export function displaySensorValue(deviceId: string, key: string, value: number | boolean | null): number | boolean | null {
  const match = /^(front|rear)\.sensor[1-3]$/.exec(deviceId);
  return match && (key === "temperature" || key === "humidity") && typeof value !== "boolean"
    ? displayValue(match[1] as ShedId, key, value) : value;
}

export function tripleClickTrigger(windowMs = 2000) {
  let count = 0, first = -Infinity;
  return (now: number) => {
    if (now - first > windowMs || now < first) { count = 0; first = now; }
    if (++count !== 3) return false;
    count = 0; first = -Infinity;
    return true;
  };
}
