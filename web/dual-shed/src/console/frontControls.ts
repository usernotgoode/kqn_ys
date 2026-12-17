import { reactive } from "vue";

// 实时页高温棚设备行：五项可控输出与一项只读瞬时流量计。
export const frontDevices = [
  { id: "front.water", label: "雾化供水电磁阀", kind: "switch" },
  { id: "front.spray", label: "喷淋电磁阀", kind: "switch", timingSide: "spray" },
  { id: "front.atomizer1", label: "A侧雾化器", kind: "switch", timingSide: "a" },
  { id: "front.atomizer2", label: "B侧雾化器", kind: "switch", timingSide: "b" },
  { id: "front.valve", label: "电动球阀", kind: "valve" },
  { id: "front.flow", label: "流量计", kind: "flow" },
] as const;

export const frontControlDrafts = reactive(Object.fromEntries(
  frontDevices.filter(d => d.kind !== "flow").map(device => [device.id, {
    mode: "auto" as "auto" | "manual", enabled: false, opening: "" as number | "",
  }]),
));

export const lastValveCommand = reactive({ target: null as number | null, message: "", pending: false });
