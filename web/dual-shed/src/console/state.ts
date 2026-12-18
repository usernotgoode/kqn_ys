import { reactive, ref } from "vue";
import { useLogoPreference } from "@ihmeng/touch-ui/logic/logoPreference";

export const homeLogo = useLogoPreference("curing-home-logo-mode-v1");

export type ShedId = "front" | "rear";
export interface Reading { at: number; frontT: number | null; frontH: number | null; rearT: number | null; rearH: number | null }
export const shedNames = { front: "高温养护棚", rear: "低温养护棚" };
export const clockNow = ref(new Date());
export type RearDirection = "backward" | "forward";
export type RearTrackZone = "front_overtravel" | "between" | "rear_overtravel" | "unknown";
export interface RearTrackMemory {
  last_direction?: RearDirection | "";
  next_direction?: RearDirection | "";
  zone?: RearTrackZone | "";
  updated_at?: string;
}
export interface RearMotionDetail {
  phase: "travel" | "stopping" | "dwell";
  direction: RearDirection;
  frequency: number;
  pass_elapsed: number;
  max_travel_seconds: number | null;
  dwell_seconds: number;
  dwell_remaining: number;
}
export interface LastTaskSummary {
  status: "completed" | "stopped" | "faulted";
  elapsed: number;
  total_seconds: number;
  started_at?: string;
  finished_at?: string;
  fault_message?: string | null;
}
export interface RunningRecipe {
  stages: { name: string; duration_seconds: number }[];
  thermal?: { maximum_temperature: number; target_cooling_temperature: number };
  humidity?: { lower: number };
  motion?: { frequency: number; dwell_seconds: number; max_travel_seconds?: number; ball_valve_open?: boolean; initial_direction?: RearDirection };
}
const emptyShed = (name: string) => ({ name, caption: "", temperature: null as number | null,
  humidity: null as number | null, target: 0, beam: "", trolley: null as number | null, mode: "auto", running: false,
  taskId: null as string | null, recovery: null as "checking" | "blocked" | null,
  stageIndex: -1, stageElapsed: 0, stageDuration: 0, taskRecipe: null as RunningRecipe | null,
  stage: "待机", started: 0, elapsed: 0, progress: 0, valve: 0, atom1: false, atom2: false, spray: false,
  motionPhase: null as "travel" | "stopping" | "dwell" | null,
  motionDetail: null as RearMotionDetail | null,
  trackMemory: null as RearTrackMemory | null,
  fault: null as string | null,
  faultMessage: null as string | null,
  lastTaskSummary: null as LastTaskSummary | null,
  manualDevices: {} as Record<string, boolean>,
  cycles: {} as Record<string, { run_minutes: number; stop_minutes: number; phase: string }> });
export const sheds = reactive({ front: emptyShed(shedNames.front), rear: emptyShed(shedNames.rear) });
export const readings = reactive<Reading[]>([]);
export const alarms = reactive<{ id: string; at: number; shed: string; device: string; level: string; text: string; status: string; ended: number | null }[]>([]);
export interface Beam { id: string; name: string; bridge: string; type: string }
export const beams = reactive<Beam[]>([]);
export interface Preferences {
  lockSeconds: number;
  allowRemote: boolean;
}
const defaults: Preferences = {
  lockSeconds: 300,
  allowRemote: false,
};
function readPreferences(): Preferences {
  try {
    const p = JSON.parse(
      localStorage.getItem("curing-console-settings-v1") || "{}",
    );
    return {
      ...defaults,
      ...Object.fromEntries(
        Object.keys(defaults)
          .filter(
            (k) => typeof p[k] === typeof defaults[k as keyof Preferences],
          )
          .map((k) => [k, p[k]]),
      ),
      lockSeconds: [0, 30, 60, 300, 600, 1800].includes(p.lockSeconds)
        ? p.lockSeconds
        : 300,
    };
  } catch {
    return { ...defaults };
  }
}
export const preferences = reactive(readPreferences());
export const toast = ref("");
let toastTimer: ReturnType<typeof setTimeout>;
export function notify(message: string) {
  toast.value = message;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (toast.value = ""), 3500);
}
export function savePreferences() {
  try {
    localStorage.setItem(
      "curing-console-settings-v1",
      JSON.stringify(preferences),
    );
    notify("设置已保存");
    return true;
  } catch {
    notify("本机存储空间不足，设置未保存");
    return false;
  }
}
export function clock(at: number) {
  return new Date(at).toLocaleTimeString("zh-CN", {
    hour12: false,
    hour: "2-digit",
    minute: "2-digit",
  });
}
export function dateTime(at: number | null) {
  return at ? new Date(at).toLocaleString("zh-CN", { hour12: false }) : "—";
}
export function duration(seconds: number) {
  return [
    Math.floor(seconds / 3600),
    Math.floor((seconds % 3600) / 60),
    Math.floor(seconds % 60),
  ]
    .map((n) => String(n).padStart(2, "0"))
    .join(":");
}
export function localDate(at: number) {
  const d = new Date(at);
  return new Date(at - d.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 16);
}
