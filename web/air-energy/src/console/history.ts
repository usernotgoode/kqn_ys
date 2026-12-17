import { tanks } from "./airControls";
import type { Reading } from "./backend";

export interface Sample {
  id: number;
  recorded_at: string;
  devices: Record<string, Reading>;
}

export interface SensorSample {
  at: number;
  sensors: { temperature: number | null }[];
}

export function tankSensorHistory(samples: Sample[]): SensorSample[] {
  return samples.map(sample => ({
    at: Date.parse(sample.recorded_at),
    sensors: tanks.map(tank => {
      const reading = sample.devices[tank.temperature];
      const value = reading?.values.temperature;
      return { temperature: reading?.quality === "good" && !reading.stale
        && typeof value === "number" && Number.isFinite(value) ? value : null };
    }),
  })).filter(sample => Number.isFinite(sample.at)).sort((a, b) => a.at - b.at);
}
