import { reactive } from "vue";

export interface TankSettings {
  tank_id: number;
  low: number; mid: number; high: number;
  start?: number; stop?: number;
  delay_minutes: number;
  mode: "auto" | "manual"; device_mode: "auto" | "manual"; revision: number;
}
export const tankSettings = reactive<Record<number, TankSettings>>({});
export const controlDrafts = reactive<Record<string, { mode: "auto" | "manual"; enabled: boolean }>>({});
export const refillThresholds = reactive<Record<string, { low: number; mid: number; high: number; start: number; stop: number; delay_minutes: number }>>({});
export const tankOutputs = [
  { tank: 1, valve: "cabinet.valve1", device: "cabinet.pump1" },
  { tank: 2, valve: "cabinet.valve2", device: "cabinet.purifier1" },
  { tank: 3, valve: "cabinet.valve3", device: "cabinet.hotPump1" },
];
export function applyTankSettings(row: TankSettings) {
  if (tankSettings[row.tank_id] && tankSettings[row.tank_id]!.revision > row.revision) return;
  const outputs = tankOutputs.find(output => output.tank === row.tank_id);
  if (!outputs) return;
  const low = typeof row.low === "number" && Number.isFinite(row.low) ? row.low : 0.2;
  const mid = typeof row.mid === "number" && Number.isFinite(row.mid) ? row.mid : (typeof row.start === "number" ? row.start : 1.0);
  const high = typeof row.high === "number" && Number.isFinite(row.high) ? row.high : (typeof row.stop === "number" ? row.stop : 1.5);
  const delay_minutes = Number.isInteger(row.delay_minutes) && row.delay_minutes >= 1 ? row.delay_minutes : 2;
  const device_mode = row.tank_id === 2 ? "auto" : "manual";
  tankSettings[row.tank_id] = { ...row, low, mid, high, start: mid, stop: high, delay_minutes, device_mode };
  refillThresholds[outputs.valve] = { low, mid, high, start: mid, stop: high, delay_minutes };
  controlDrafts[outputs.valve] = { mode: row.mode, enabled: controlDrafts[outputs.valve]?.enabled ?? false };
  controlDrafts[outputs.device] = { mode: device_mode, enabled: controlDrafts[outputs.device]?.enabled ?? false };
}
for (const output of tankOutputs) {
  controlDrafts[output.valve] = { mode: "auto", enabled: false };
  controlDrafts[output.device] = { mode: output.tank === 2 ? "auto" : "manual", enabled: false };
}

export function outputLocation(id: string) {
  const output = tankOutputs.find(row => row.valve === id || row.device === id);
  return output ? { tank: output.tank, role: output.valve === id ? "valve" : "device" } : null;
}
