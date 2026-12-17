import { reactive } from "vue";
import { sheds } from "./state";

export const phaseNames = ["升温段", "恒温段", "降温段"] as const;
export interface PhaseSetting { hours: number | ""; temperature: number | "" }
export interface HumiditySetting { lower: number | "" }
export interface AtomizerTiming { runMinutes: number | ""; stopMinutes: number | "" }
export type AtomizerTimings = { a: AtomizerTiming; b: AtomizerTiming; spray: AtomizerTiming };
export type AtomizerSide = keyof AtomizerTimings;
const timingLabels: Record<AtomizerSide, string> = {
  a: "A侧雾化器",
  b: "B侧雾化器",
  spray: "喷淋电磁阀",
};
const defaultAtomizerTiming = () => ({ runMinutes: 5, stopMinutes: 5 });
function validMinutes(value: number | "" | undefined): value is number {
  return typeof value === "number" && Number.isFinite(value) && value > 0;
}
function loadAtomizerTimings(value?: Partial<AtomizerTimings> | null): AtomizerTimings {
  const loadSide = (timing?: AtomizerTiming) =>
    validMinutes(timing?.runMinutes) && validMinutes(timing?.stopMinutes) ? { ...timing } : defaultAtomizerTiming();
  return { a: loadSide(value?.a), b: loadSide(value?.b), spray: loadSide(value?.spray) };
}
const storageKey = "curing-ui-front-recipe-v3";
// 默认工艺：总24h，升温4h、恒温16h、降温4h，最高50°C，目标降温20°C，目标湿度90%RH。
const defaults = { hours: [4, 16, 4], maximumTemperature: 50, targetCoolingTemperature: 20, humidityLower: 90, atomizers: loadAtomizerTimings() };
export const emptyRecipe = (): PhaseSetting[] => phaseNames.map(() => ({ hours: "", temperature: "" }));
export function recipeError(recipe: PhaseSetting[]) {
  if (recipe.length !== 3) return "请设置完整的三个阶段";
  for (const [i, phase] of recipe.entries()) {
    if (typeof phase.hours !== "number" || !Number.isFinite(phase.hours) || phase.hours < 0 || phase.hours > 1000)
      return `${phaseNames[i]}时长应为 0–1000 小时`;
    if (typeof phase.temperature !== "number" || !Number.isFinite(phase.temperature)) return "请输入最高目标温度";
  }
  return "";
}
export function humidityError(value: HumiditySetting) {
  return typeof value.lower === "number" && Number.isFinite(value.lower) && value.lower >= 0 && value.lower <= 100
    ? "" : "目标湿度应为 0–100%RH";
}
export function coolingError(targetCooling: number | "", maxTemperature?: number | "") {
  if (typeof targetCooling !== "number" || !Number.isFinite(targetCooling) || targetCooling < 0)
    return "目标降温温度不能小于0°C";
  if (typeof maxTemperature === "number" && Number.isFinite(maxTemperature) && targetCooling >= maxTemperature)
    return "目标降温温度必须低于最高目标温度";
  return "";
}
function validSettings(value: typeof defaults) {
  return value && Array.isArray(value.hours) && !recipeError(value.hours.map(hours => ({ hours, temperature: value.maximumTemperature })))
    && !coolingError(value.targetCoolingTemperature, value.maximumTemperature) && !humidityError({ lower: value.humidityLower });
}
export function atomizerTimingError(value: Partial<AtomizerTimings>) {
  for (const side of ["a", "b", "spray"] as const) {
    if (side === "spray" && value && !("spray" in value)) continue;
    const timing = value?.[side], name = timingLabels[side];
    if (!timing || typeof timing !== "object") return `请填写${name}时序`;
    for (const [field, label] of [["runMinutes", "单次运行"], ["stopMinutes", "停止间隔"]] as const) {
      if (!validMinutes(timing[field]))
        return `${name}${label}必须大于0分钟`;
    }
  }
  return "";
}
function loadSettings(): typeof defaults {
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey) || "null");
    if (validSettings(saved)) return { ...saved, atomizers: loadAtomizerTimings(saved.atomizers) } as typeof defaults;
    const v2 = JSON.parse(localStorage.getItem("curing-ui-front-recipe-v2") || "null");
    if (v2 && Array.isArray(v2.hours) && !recipeError(v2.hours.map((hours: number) => ({ hours, temperature: v2.maximumTemperature })))) {
      const maxTemp = Number(v2.maximumTemperature);
      const fallbackCooling = maxTemp > 20 ? 20 : Math.max(0, maxTemp - 1);
      if (maxTemp > 0) {
        return {
          hours: v2.hours.map(Number),
          maximumTemperature: maxTemp,
          targetCoolingTemperature: fallbackCooling,
          humidityLower: !humidityError({ lower: v2.humidityLower }) ? Number(v2.humidityLower) : defaults.humidityLower,
          atomizers: loadAtomizerTimings(v2.atomizers),
        };
      }
    }
    const old = JSON.parse(localStorage.getItem("curing-ui-auto-recipe-v1") || "null");
    const humidity = JSON.parse(localStorage.getItem("curing-humidity-v1") || "null");
    if (Array.isArray(old) && old.every(p => p && typeof p === "object") && !recipeError(old)) {
      const maxTemp = Math.max(...old.map(p => p.temperature));
      const fallbackCooling = maxTemp > 20 ? 20 : Math.max(0, maxTemp - 1);
      if (maxTemp > 0) {
        return {
          ...defaults,
          hours: old.map(p => p.hours),
          maximumTemperature: maxTemp,
          targetCoolingTemperature: fallbackCooling,
          humidityLower: humidity && !humidityError(humidity) ? humidity.lower : defaults.humidityLower,
        };
      }
    }
  } catch { /* 缺少有效设置时采用用户确认的项目默认值。 */ }
  return defaults;
}
const saved = loadSettings();
export const autoRecipe = reactive<PhaseSetting[]>(saved.hours.map(hours => ({ hours, temperature: saved.maximumTemperature })));
export const humidityLimits = reactive<HumiditySetting>({ lower: saved.humidityLower });
export const coolingTarget = reactive<{ temperature: number | "" }>({ temperature: saved.targetCoolingTemperature });
export const atomizerTimings = reactive<AtomizerTimings>({
  a: { ...saved.atomizers.a },
  b: { ...saved.atomizers.b },
  spray: { ...saved.atomizers.spray },
});

export function saveRecipe(recipe: PhaseSetting[], humidity = humidityLimits, targetCoolingTemperature = coolingTarget.temperature, timings: Partial<AtomizerTimings> = atomizerTimings) {
  if (sheds.front.running) return "请先停止高温棚养护，再修改工艺配置";
  const maxErr = recipeError(recipe);
  if (maxErr) return maxErr;
  const maximumTemperature = Math.max(...recipe.map(p => Number(p.temperature)));
  const error = humidityError(humidity) || coolingError(targetCoolingTemperature, maximumTemperature) || atomizerTimingError(timings);
  if (error) return error;
  const settings = {
    hours: recipe.map(p => Number(p.hours)),
    maximumTemperature,
    targetCoolingTemperature: Number(targetCoolingTemperature),
    humidityLower: Number(humidity.lower),
    atomizers: {
      a: { ...timings.a! },
      b: { ...timings.b! },
      spray: timings.spray ? { ...timings.spray } : { ...atomizerTimings.spray },
    },
  };
  try { localStorage.setItem(storageKey, JSON.stringify(settings)); }
  catch { return "本机存储不可用，工艺配置未保存"; }
  autoRecipe.splice(0, autoRecipe.length, ...settings.hours.map(hours => ({ hours, temperature: maximumTemperature })));
  humidityLimits.lower = settings.humidityLower;
  coolingTarget.temperature = settings.targetCoolingTemperature;
  Object.assign(atomizerTimings.a, settings.atomizers.a);
  Object.assign(atomizerTimings.b, settings.atomizers.b);
  Object.assign(atomizerTimings.spray, settings.atomizers.spray);
  return "";
}
export function recipeStartError() {
  const maxTemp = autoRecipe.length ? Math.max(...autoRecipe.map(p => Number(p.temperature))) : NaN;
  if (recipeError(autoRecipe) || humidityError(humidityLimits) || coolingError(coolingTarget.temperature, maxTemp)
      || atomizerTimingError(atomizerTimings)) return "请先完成自动工艺配置";
  return autoRecipe.some(p => p.hours === 0) ? "阶段时长必须大于0" : "";
}
export function frontRecipePayload() {
  return {
    kind: "front_curing",
    humidity: { lower: Number(humidityLimits.lower) },
    thermal: {
      maximum_temperature: Math.max(...autoRecipe.map(p => Number(p.temperature))),
      target_cooling_temperature: Number(coolingTarget.temperature),
    },
    atomizers: { a: { ...atomizerTimings.a }, b: { ...atomizerTimings.b }, spray: { ...atomizerTimings.spray } },
    stages: autoRecipe.map((p, i) => ({ name: ["heating", "holding", "cooling"][i], duration_seconds: Number(p.hours) * 3600 })),
  };
}
