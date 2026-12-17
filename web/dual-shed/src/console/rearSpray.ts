import { shallowRef } from "vue";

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

export function rearRecipePayload(rearInstrumentsInstalled = false) {
  const recipe = rearSprayRecipe.value;
  return {
    kind: "rear_spray",
    stages: [{ name: "spraying", duration_seconds: Number(recipe.totalMinutes) * 60 }],
    motion: {
      frequency: Number(recipe.frequency),
      dwell_seconds: Number(recipe.dwellMinutes) * 60,
      max_travel_seconds: Number(recipe.passTimeoutMinutes) * 60,
      ball_valve_open: Boolean(rearInstrumentsInstalled && recipe.ballValveOpen),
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
