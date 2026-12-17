import { reactive } from "vue";
import { RETIRED_REAR_LIMIT_IDS } from "./rearSpray";

export type DeviceKind = "temperature" | "valve" | "flow" | "relay" | "display" | "atomizer" | "vfd" | "motor" | "switch" | "solenoid";
export interface IoChannels { input: number[]; output: number[] }
export interface Driver {
  id: string; label: string; access?: "rs485" | "tcp";
  channels?: IoChannels;
  display_zones?: boolean; temperature_register?: boolean; humidity_register?: boolean;
  baudrate?: number; baudrates?: number[]; bytesize?: number; parity?: string; stopbits?: number;
}
export const displayRegisters = [
  ["temperature_register", "高温温度"], ["humidity_register", "高温湿度"],
  ["rear_temperature_register", "低温温度"], ["rear_humidity_register", "低温湿度"],
] as const;
export type RegisterKey = typeof displayRegisters[number][0];
export type Access = ({ type: "rs485"; bus: string; display_zones?: (number | null)[] } & Partial<Record<RegisterKey, number | null>>)
  | { type: "tcp"; host: string; port: number }
  | { type: "electrical"; module: string; channel: number | null };
import { defaultFormat, type SerialPort } from "@ihmeng/touch-ui/logic/serialPorts";
export { baudRates, defaultFormat, type SerialPort } from "@ihmeng/touch-ui/logic/serialPorts";
export const serialPorts = reactive<SerialPort[]>([
  { id: "primary", name: "串口1", path: "", ...defaultFormat }, { id: "secondary", name: "串口2", path: "", ...defaultFormat },
]);
export const relayDrivers = reactive<Driver[]>([]);
export const accessLabels = { rs485: "RS-485", tcp: "TCP", electrical: "电控" };

export function isRelayId(id: string) {
  return /^(relay\.[a-z0-9_]{1,32}|(front|rear)\.relay\d*)$/.test(id);
}

export function relayChannels(protocol: string, fallback?: IoChannels | null): IoChannels {
  const matched = relayDrivers.find(d => d.id === protocol)?.channels;
  if (matched) return { input: [...matched.input], output: [...matched.output] };
  if (fallback) return { input: [...fallback.input], output: [...fallback.output] };
  return { input: [], output: [] };
}

export function relayChannelSummary(channels?: IoChannels | null) {
  const input = channels?.input ?? [];
  const output = channels?.output ?? [];
  const inPart = input.length ? `${input.length}路输入（A1–A${input[input.length - 1]}）` : "无输入";
  const outPart = output.length ? `${output.length}路输出（B1–B${output[output.length - 1]}）` : "无输出";
  return !input.length && !output.length ? "—" : `${inPart} · ${outPart}`;
}

export function defaultAccess(type: Access["type"], signal?: CatalogRow["signal"]): Access {
  if (type === "tcp") return { type, host: "", port: 502 };
  if (type === "electrical") {
    const key = signal || "output";
    const first = devices.find(d => d.kind === "relay" && (d.io_channels?.[key]?.length ?? 0) > 0);
    return { type, module: first?.id ?? "", channel: null };
  }
  return { type, bus: serialPorts[0]?.id ?? "" };
}
export interface ConfigRow { id: string; name?: string; enabled: boolean; protocol: string; address: number | null; access: Access }
export interface CatalogRow {
  id: string; name: string; shed: "front" | "rear"; kind: DeviceKind;
  access_methods: Access["type"][]; protocol_hint: string; shared: boolean;
  signal: "input" | "output" | null; drivers: Driver[]; available_protocols: Driver[];
  module_tag?: string; io_channels?: IoChannels | null;
  brand?: string;
}
export interface Device extends Omit<ConfigRow, "name">, CatalogRow { online: boolean | null }

// 目录负责固定测点与执行器位置；继电器实例与通道绑定来自配置快照。
export const devices = reactive<Device[]>([]);
export function applyEquipment(catalog: CatalogRow[], configuration: ConfigRow[], availableRelayDrivers: Driver[] = []) {
  if (availableRelayDrivers.length) {
    relayDrivers.splice(0, relayDrivers.length, ...availableRelayDrivers);
  } else {
    const fromCatalog = catalog.find(d => d.kind === "relay" && d.drivers?.length)?.drivers;
    if (fromCatalog?.length) relayDrivers.splice(0, relayDrivers.length, ...fromCatalog);
  }
  const rows = new Map(configuration.map(row => [row.id, row]));
  const catalogById = new Map(catalog.map(item => [item.id, item]));
  const previous = new Map(devices.map(d => [d.id, d.online]));
  const next: Device[] = [];
  for (const d of catalog) {
    if (d.kind === "relay" || RETIRED_REAR_LIMIT_IDS.has(d.id)) continue;
    const row = rows.get(d.id);
    if (!row) throw new Error("设备目录与配置不一致，请重新载入");
    next.push({
      ...d,
      ...row,
      access: row.access ?? defaultAccess(d.signal ? "electrical" : "rs485", d.signal),
      online: row.enabled ? previous.get(d.id) ?? null : null,
    });
  }
  for (const row of configuration) {
    const cat = catalogById.get(row.id);
    if (cat && cat.kind !== "relay") continue;
    if (!cat && !isRelayId(row.id)) continue;
    const drivers = cat?.drivers?.length ? cat.drivers : [...relayDrivers];
    const channels = relayChannels(row.protocol, cat?.io_channels);
    const displayName = (row.name || cat?.name || "继电器").trim();
    next.push({
      ...row,
      id: row.id,
      name: displayName,
      shed: cat?.shed ?? "front",
      kind: "relay",
      access_methods: cat?.access_methods?.length ? cat.access_methods : ["rs485"],
      protocol_hint: "",
      shared: true,
      signal: null,
      drivers,
      available_protocols: drivers,
      io_channels: channels,
      access: row.access ?? defaultAccess("rs485"),
      online: row.enabled ? previous.get(row.id) ?? null : null,
    });
  }
  devices.splice(0, devices.length, ...next);
}
export const shedLabel = (d: CatalogRow) => d.shared ? "系统" : d.shed === "front" ? "高温棚" : "低温棚";
export function protocolLabel(d: Device) {
  if (d.access.type === "electrical") {
    if (!d.access.module) return "未绑定继电器";
    const module = devices.find(item => d.access.type === "electrical" && item.id === d.access.module);
    return module?.name || "—";
  }
  if (d.protocol && d.protocol !== "simulated") {
    return d.drivers.find(p => p.id === d.protocol)?.label
      || relayDrivers.find(p => p.id === d.protocol)?.label
      || d.protocol;
  }
  return "—";
}
export function catalogProtocolReady(d: CatalogRow) {
  return !!d.protocol_hint && d.available_protocols.some(p => p.label.startsWith(d.protocol_hint));
}

export function endpointLabel(d: Device) {
  const a = d.access;
  if (a.type === "electrical") return !a.module || a.channel === null ? "—" : `${channelLabel(d.signal, a.channel)} ${d.signal === "input" ? "输入" : "输出"}`;
  if (a.type === "tcp") return `${a.host || "—"}:${a.port}${d.address === null ? "" : ` · 地址 ${d.address}`}`;
  const name = serialPorts.find(p => p.id === a.bus)?.name || a.bus;
  return d.address === null ? name : `${name} · 地址 ${d.address}`;
}

export function nextRelayId(rows: Pick<ConfigRow, "id">[] = devices) {
  const used = new Set(rows.map(r => r.id));
  let index = 1;
  while (used.has(`relay.${index}`)) index++;
  return `relay.${index}`;
}

export function nextRelayName(items: Pick<Device, "kind" | "name">[] = devices) {
  const used = new Set(items.filter(d => d.kind === "relay").map(d => d.name.trim()));
  let index = 1;
  while (used.has(`继电器${index}`)) index++;
  return `继电器${index}`;
}

export function relayBoundDevices(relayId: string, onlyEnabled = false) {
  return devices.filter(d => d.kind !== "relay" && d.access.type === "electrical"
    && d.access.module === relayId && (!onlyEnabled || d.enabled));
}

export const channelLabel = (signal: CatalogRow["signal"], channel: number) => `${signal === "input" ? "A" : "B"}${channel}`;
export function channelOwner(row: ConfigRow, signal: CatalogRow["signal"], channel: number) {
  const access = row.access;
  if (access.type !== "electrical" || !access.module) return undefined;
  return devices.find(d => d.id !== row.id && d.signal === signal && d.access.type === "electrical"
    && d.access.module === access.module && d.access.channel === channel);
}
export function portConflict(port: SerialPort, device: Pick<Device, "name" | "drivers">, protocol: string) {
  const driver = device.drivers.find(p => p.id === protocol) || relayDrivers.find(p => p.id === protocol);
  if (!driver) return "";
  const labelName = (device.name || "该设备").trim();
  for (const [key, label] of [["baudrate", "波特率"], ["bytesize", "数据位"], ["parity", "校验位"], ["stopbits", "停止位"]] as const) {
    const fixed = driver[key];
    if (fixed === undefined) continue;
    const allowed: (number | string)[] = key === "baudrate" && driver.baudrates ? driver.baudrates : [fixed];
    if (!allowed.includes(port[key])) return `「${port.name}」的${label}为 ${port[key]}，${labelName}需要 ${allowed.join(" / ")}。请调整串口设置或选择其他串口。`;
  }
  return "";
}
export function bindingConflict(row: ConfigRow, signal: CatalogRow["signal"], editingDevice?: Pick<Device, "id" | "name" | "kind" | "drivers">) {
  const target = editingDevice ?? devices.find(d => d.id === row.id);
  if (target?.kind === "relay") {
    const trimmed = (row.name ?? "").trim();
    if (!trimmed) return "请填写继电器名称。";
    const dupName = devices.find(d => d.kind === "relay" && d.id !== row.id && d.name.trim() === trimmed);
    if (dupName) return `继电器名称「${trimmed}」已存在，请使用其他名称。`;
    if (!row.protocol) return "请选择继电器设备型号。";
    const allowed = relayChannels(row.protocol);
    for (const child of relayBoundDevices(row.id, false)) {
      if (child.access.type === "electrical" && child.access.channel !== null) {
        const list = allowed[child.signal || "output"];
        if (!list.includes(child.access.channel)) {
          return `所选型号不支持「${child.name}」已绑定的${channelLabel(child.signal, child.access.channel)}通道，请先调整对应设备接口。`;
        }
      }
    }
  }
  const a = row.access;
  if (row.enabled && a.type === "rs485") {
    const port = serialPorts.find(p => p.id === a.bus);
    if (port && target) {
      const displayTarget = { ...target, name: row.name?.trim() || target.name };
      const portErr = portConflict(port, displayTarget, row.protocol);
      if (portErr) return portErr;
    }
    if (row.address !== null && typeof row.address === "number") {
      const dupAddr = devices.find(d => d.id !== row.id && d.enabled && d.access.type === "rs485"
        && d.access.bus === a.bus && d.address === row.address);
      if (dupAddr) return `同一串口下设备地址 ${row.address} 已分配给${dupAddr.name}，请更换地址。`;
    }
  }
  if (row.access.type !== "electrical") return "";
  if (row.enabled && !row.access.module) {
    const hasCompatibleRelay = devices.some(d => d.kind === "relay" && (d.io_channels?.[signal || "output"]?.length ?? 0) > 0);
    if (!hasCompatibleRelay) return "当前没有可用的继电器接口，请先在“继电器”页添加对应型号的继电器。";
  }
  if (!row.access.module || row.access.channel === null) return "";
  const owner = channelOwner(row, signal, row.access.channel);
  return owner ? `${channelLabel(signal, row.access.channel)}通道已分配给${owner.name}，请选择其他通道。` : "";
}
