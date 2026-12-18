import { shallowRef } from "vue";
import type { RearDirection, RearTrackMemory } from "./state";

const storageKey = "curing-ui-rear-spray-v3";

export const rearVfdGears = [
  { key: "low", label: "低档 25Hz", frequency: 25 },
  { key: "mid", label: "中档 30Hz", frequency: 30 },
  { key: "high", label: "高档 50Hz", frequency: 50 },
] as const;

export const rearNumericFields = [
  { key: "totalMinutes", label: "总运行时长", unit: "min" },
  { key: "dwellMinutes", label: "单程间歇时长", unit: "min" },
  { key: "passTimeoutMinutes", label: "单程超时保护", unit: "min" },
] as const;

export interface RearSprayRecipe {
  totalMinutes: number | "";
  dwellMinutes: number | "";
  passTimeoutMinutes: number | "";
  frequency: number;
  ballValveOpen: boolean;
}

const initial: RearSprayRecipe = {
  totalMinutes: "",
  dwellMinutes: "",
  passTimeoutMinutes: 3,
  frequency: 30,
  ballValveOpen: false,
};

function positive(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value > 0;
}

function normalizeGear(value: unknown): number {
  if (!positive(value)) return 30;
  if (rearVfdGears.some(g => g.frequency === value)) return value;
  return value <= 27 ? 25 : value <= 42 ? 30 : 50;
}

function loadRecipe(): RearSprayRecipe {
  const recipe: RearSprayRecipe = { ...initial };
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey) ?? "null");
    if (saved && typeof saved === "object") {
      if (positive(saved.totalMinutes)) recipe.totalMinutes = saved.totalMinutes;
      if (positive(saved.dwellMinutes)) recipe.dwellMinutes = saved.dwellMinutes;
      if (positive(saved.passTimeoutMinutes)) recipe.passTimeoutMinutes = saved.passTimeoutMinutes;
      recipe.frequency = normalizeGear(saved.frequency);
      if (typeof saved.ballValveOpen === "boolean") recipe.ballValveOpen = saved.ballValveOpen;
    } else {
      const v2 = JSON.parse(localStorage.getItem("curing-ui-rear-spray-v2") ?? "null");
      if (v2 && typeof v2 === "object") {
        if (positive(v2.totalMinutes)) recipe.totalMinutes = v2.totalMinutes;
        if (positive(v2.dwellMinutes)) recipe.dwellMinutes = v2.dwellMinutes;
        recipe.frequency = normalizeGear(v2.frequency);
      }
    }
  } catch { /* 未配置时保留默认值。 */ }
  return recipe;
}

export const rearSprayRecipe = shallowRef<Readonly<RearSprayRecipe>>(loadRecipe());

export function rearRecipeError(recipe = rearSprayRecipe.value): string {
  if (!positive(recipe.totalMinutes)) return "总运行时长须大于 0。";
  if (recipe.totalMinutes > 60000) return "总运行时长不能超过 1000 小时。";
  if (!positive(recipe.dwellMinutes)) return "单程间歇时长须大于 0。";
  if (recipe.dwellMinutes > 60000) return "单程间歇时长不能超过 1000 小时。";
  if (!positive(recipe.passTimeoutMinutes) || recipe.passTimeoutMinutes * 60 < 5 || recipe.passTimeoutMinutes > 120) {
    return "单程超时保护请填写 0.1 至 120 分钟。";
  }
  if (!rearVfdGears.some(g => g.frequency === recipe.frequency)) {
    return "请选择行走速度档位。";
  }
  return "";
}

export function saveRearSprayRecipe(draft: RearSprayRecipe): string {
  const error = rearRecipeError(draft);
  if (error) return error;
  const next: RearSprayRecipe = { ...draft };
  try {
    localStorage.setItem(storageKey, JSON.stringify(next));
  } catch {
    return "本机存储不可用，喷淋工艺未保存。";
  }
  rearSprayRecipe.value = next;
  return "";
}

export interface RearStartContext {
  defaultDirection: RearDirection;
  lockedDirection: RearDirection | null;
  positionLabel: string;
  positionTone: "normal" | "overtravel" | "unknown";
  sourceHint: string;
}

export function resolveRearStartContext(
  frontTriggered: boolean,
  rearTriggered: boolean,
  memory: RearTrackMemory | null,
): RearStartContext {
  if (rearTriggered && !frontTriggered) {
    return {
      defaultDirection: "forward",
      lockedDirection: "forward",
      positionLabel: "后行程开关有车（后越位区）",
      positionTone: "overtravel",
      sourceHint: "当前已触发后行程开关，启动后将向前行走",
    };
  }
  if (frontTriggered && !rearTriggered) {
    return {
      defaultDirection: "backward",
      lockedDirection: "backward",
      positionLabel: "前行程开关有车（前越位区）",
      positionTone: "overtravel",
      sourceHint: "当前已触发前行程开关，启动后将向后行走",
    };
  }
  if (memory?.zone === "rear_overtravel") {
    return {
      defaultDirection: "forward",
      lockedDirection: null,
      positionLabel: "上次停在后越位区",
      positionTone: "overtravel",
      sourceHint: "根据上次记录默认向前行走，可按现场位置手动改向",
    };
  }
  if (memory?.zone === "front_overtravel") {
    return {
      defaultDirection: "backward",
      lockedDirection: null,
      positionLabel: "上次停在前越位区",
      positionTone: "overtravel",
      sourceHint: "根据上次记录默认向后行走，可按现场位置手动改向",
    };
  }
  const recordedDir: RearDirection | null =
    memory?.next_direction === "forward" || memory?.next_direction === "backward"
      ? memory.next_direction
      : memory?.last_direction === "forward" || memory?.last_direction === "backward"
        ? memory.last_direction
        : null;
  if (recordedDir) {
    const dirWord = recordedDir === "forward" ? "向前" : "向后";
    const lastWord = memory?.last_direction === "forward" ? "向前" : memory?.last_direction === "backward" ? "向后" : "";
    return {
      defaultDirection: recordedDir,
      lockedDirection: null,
      positionLabel: memory?.zone === "between" ? "两行程开关之间" : `上次${lastWord || dirWord}运行`,
      positionTone: memory?.zone === "between" ? "normal" : "unknown",
      sourceHint: lastWord
        ? `上次${lastWord}运行未到行程开关，默认继续${dirWord}（可手动改向）`
        : `根据上次记录默认${dirWord}行走（可手动改向）`,
    };
  }
  return {
    defaultDirection: "backward",
    lockedDirection: null,
    positionLabel: "无上次运行记录",
    positionTone: "unknown",
    sourceHint: "默认向后行走，请确认小车实际位置后选择方向",
  };
}

export function rearRecipePayload(rearInstrumentsInstalled = false, initialDirection?: RearDirection) {
  const recipe = rearSprayRecipe.value;
  return {
    kind: "rear_spray",
    stages: [{ name: "spraying", duration_seconds: Number(recipe.totalMinutes) * 60 }],
    motion: {
      frequency: Number(recipe.frequency),
      dwell_seconds: Number(recipe.dwellMinutes) * 60,
      max_travel_seconds: Number(recipe.passTimeoutMinutes) * 60,
      ball_valve_open: Boolean(rearInstrumentsInstalled && recipe.ballValveOpen),
      ...(initialDirection ? { initial_direction: initialDirection } : {}),
    },
  };
}

export function rearStartSummary(rearInstrumentsInstalled = false) {
  const recipe = rearSprayRecipe.value;
  const gearLabel = rearVfdGears.find(g => g.frequency === recipe.frequency)?.label ?? `${recipe.frequency} Hz`;
  const items = [
    { label: "总运行时长", value: `${recipe.totalMinutes} min` },
    { label: "行走速度档位", value: gearLabel },
    { label: "单程间歇时长", value: `${recipe.dwellMinutes} min` },
    { label: "单程超时保护", value: `${recipe.passTimeoutMinutes} min` },
  ];
  if (rearInstrumentsInstalled) {
    items.push({ label: "球阀水循环", value: recipe.ballValveOpen ? "开启" : "关闭" });
  }
  return items;
}

export const RETIRED_REAR_LIMIT_IDS = new Set<string>(["rear.left.stop", "rear.right.slow", "rear.vfd2"]);

export const rearInstruments = [
  { id: "rear.valve", label: "电动球阀", role: "valve" },
  { id: "rear.flow", label: "流量计", role: "flow" },
] as const;

export const rearDevices = [
  { id: "rear.vfd1", output: "rear.frequency1", label: "变频器", role: "drive" },
  { id: "rear.water", label: "电磁阀", role: "spray" },
  { id: "rear.left.slow", label: "前行程开关", role: "limit" },
  { id: "rear.right.stop", label: "后行程开关", role: "limit" },
] as const;
