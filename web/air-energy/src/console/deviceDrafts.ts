import { reactive } from "vue";
import { displayDevices } from "./airControls";
import { relayDrivers, serialPorts, type Device, type IoChannels } from "./backend";

export interface DeviceDraft {
  name?: string;
  enabled: boolean;
  accessType: string;
  protocol: string;
  address: number | "";
  serialPort: string;
  host: string;
  port: number | "";
  module: string;
  channel: number | "";
}

export const deviceDrafts = reactive<Partial<Record<string, DeviceDraft>>>({});

export function isRelayId(id: string) {
  return /^(relay\.[a-z0-9_]{1,32}|cabinet\.relay\d+)$/.test(id);
}

export function relayChannelsFor(protocol: string, fallback?: IoChannels): IoChannels {
  const canonical = protocol === "pinquan_8do" ? "pqw_8do_rtu" : protocol;
  const driver = relayDrivers.find(item => item.id === canonical);
  if (driver?.channels) return { input: [...driver.channels.input], output: [...driver.channels.output] };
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

export function editDeviceDraft(device: Device): DeviceDraft {
  const saved = deviceDrafts[device.id];
  if (saved) return { ...saved };
  return {
    name: device.name,
    enabled: device.kind === "relay" ? true : device.enabled,
    accessType: device.access.type,
    protocol: (device.protocol === "pinquan_8do" ? "pqw_8do_rtu" : device.protocol) || "",
    address: device.address ?? "",
    serialPort: device.access.bus || serialPorts[0]?.id || "primary",
    host: "",
    port: "",
    module: device.access.module || "",
    channel: device.access.channel ?? "",
  };
}

export function outputChannelList(module: string): number[] {
  if (!module) return [];
  const relay = displayDevices.value.find(item => item.kind === "relay" && item.id === module);
  if (relay) {
    return relayChannelsFor(relay.protocol || "", relay.io_channels).output;
  }
  if (isRelayId(module)) return [1, 2, 3, 4, 5, 6, 7, 8];
  return [];
}

export function outputChannels(module: string) {
  return outputChannelList(module).length;
}

export function nextRelayId() {
  const used = new Set(displayDevices.value.map(d => d.id));
  let idx = 1;
  while (used.has(`relay.${idx}`)) idx++;
  return `relay.${idx}`;
}

export function nextRelayName() {
  const used = new Set(displayDevices.value.filter(d => d.kind === "relay").map(d => d.name.trim()));
  let idx = 1;
  while (used.has(`继电器${idx}`)) idx++;
  return `继电器${idx}`;
}

export function relayBoundDevices(relayId: string, onlyEnabled = false) {
  return displayDevices.value.filter(d => d.kind !== "relay"
    && d.access.type === "electrical"
    && d.access.module === relayId
    && (!onlyEnabled || d.enabled));
}

export function channelOwner(id: string, module: string, channel: number) {
  if (!module) return undefined;
  return displayDevices.value.find(device => {
    const other = editDeviceDraft(device);
    return device.id !== id && other.accessType === "electrical" && other.module === module && other.channel === channel;
  });
}

export function validateDeviceDraft(id: string, draft: DeviceDraft, isRelay = false) {
  const existing = displayDevices.value.find(device => device.id === id);
  const relayMode = isRelay || existing?.kind === "relay" || isRelayId(id);
  if (relayMode) {
    const trimmed = (draft.name ?? existing?.name ?? "").trim();
    if (!trimmed) return "请填写继电器名称";
    const dupName = displayDevices.value.find(d => d.kind === "relay" && d.id !== id && d.name.trim() === trimmed);
    if (dupName) return `继电器名称「${trimmed}」已存在，请更换名称`;
    if (!draft.protocol) return "请选择继电器设备型号";
    if (!draft.serialPort || (serialPorts.length && !serialPorts.some(port => port.id === draft.serialPort))) {
      return "请选择已配置的串口";
    }
    if (draft.address === "" || !Number.isInteger(draft.address) || draft.address < 1 || draft.address > 247) {
      return "请输入1–247之间的设备地址";
    }
    const dupAddr = displayDevices.value.find(d => d.id !== id && d.access.type === "rs485"
      && d.access.bus === draft.serialPort && d.address === draft.address);
    if (dupAddr) return `同一串口下设备地址 ${draft.address} 已分配给${dupAddr.name}`;
    const port = serialPorts.find(p => p.id === draft.serialPort);
    const driver = relayDrivers.find(item => item.id === draft.protocol);
    if (port && driver) {
      for (const [key, label] of [["baudrate", "波特率"], ["bytesize", "数据位"], ["parity", "校验位"], ["stopbits", "停止位"]] as const) {
        const fixed = driver[key];
        if (fixed === undefined) continue;
        const allowed: (number | string)[] = key === "baudrate" && driver.baudrates ? driver.baudrates : [fixed];
        if (!allowed.includes(port[key])) {
          return `「${port.name}」的${label}为 ${port[key]}，${trimmed}需要 ${allowed.join(" / ")}。请调整串口设置或选择其他串口`;
        }
      }
    }
    const allowedOut = relayChannelsFor(draft.protocol).output;
    for (const child of relayBoundDevices(id, false)) {
      const ch = child.access.channel;
      if (typeof ch === "number" && !allowedOut.includes(ch)) {
        return `所选型号不支持「${child.name}」已绑定的 B${ch} 输出通道，请先调整对应设备通道`;
      }
    }
    return "";
  }
  if (draft.accessType === "electrical") {
    if (draft.enabled && (!draft.module || draft.channel === "")) return "请选择继电器模块和输出通道";
    if (!draft.module && draft.channel !== "") return "请先选择继电器模块";
    const allowed = outputChannelList(draft.module);
    if (draft.channel !== "" && (!Number.isInteger(draft.channel) || !allowed.includes(Number(draft.channel)))) {
      return "请选择有效的继电器输出通道";
    }
    if (draft.channel !== "") {
      const owner = channelOwner(id, draft.module, Number(draft.channel));
      if (owner) return `B${draft.channel}通道已被${owner.name}占用，请选择其他通道`;
    }
    return "";
  }
  const maxAddress = ["jixun_temperature", "jixun_liquid_pressure"].includes(draft.protocol) ? 255 : 247;
  if (draft.address !== "" && (!Number.isInteger(draft.address) || draft.address < 1 || draft.address > maxAddress)) return `请输入1–${maxAddress}之间的设备地址`;
  if (draft.protocol === "jixun_temperature" && draft.address === 249) return "249 为极讯温度计共用响应地址，请使用独立站号";
  if (draft.accessType === "rs485" && existing?.protocol_options && draft.address !== "" && !draft.protocol) return "请选择温度计型号";
  if (draft.accessType === "rs485" && draft.address !== "" && !draft.serialPort) return "请选择串口";
  if (draft.enabled && (!draft.protocol || draft.address === "")) return "请选择协议并填写设备地址";
  if (draft.accessType === "rs485" && draft.enabled && !serialPorts.some(port => port.id === draft.serialPort && port.path)) return "请选择已配置系统端口的串口";
  if (draft.address !== "" && draft.accessType === "rs485") {
    const dupAddr = displayDevices.value.find(d => d.id !== id && d.access.type === "rs485"
      && d.access.bus === draft.serialPort && d.address === draft.address);
    if (dupAddr) return `同一串口下设备地址 ${draft.address} 已分配给${dupAddr.name}`;
  }
  if (draft.accessType === "rs485" && draft.enabled && draft.protocol === "din_rail_energy_meter_rtu") {
    const port = serialPorts.find(p => p.id === draft.serialPort);
    if (port) {
      if (![1200, 2400, 4800, 9600].includes(port.baudrate)) {
        return `「${port.name}」的波特率为 ${port.baudrate}，导轨式智能电表需要 1200 / 2400 / 4800 / 9600。请调整串口设置或选择其他串口`;
      }
      if (port.bytesize !== 8 || port.stopbits !== 1 || !["E", "N", "O"].includes(port.parity)) {
        return `「${port.name}」的数据格式需为 8数据位、1停止位（偶校验E / 无校验N / 奇校验O）`;
      }
    }
  }
  if (draft.accessType === "tcp" && draft.enabled && (!draft.host.trim() || draft.port === "")) return "请填写设备IP和端口";
  if (draft.port !== "" && (!Number.isInteger(draft.port) || draft.port < 1 || draft.port > 65535)) return "请输入1–65535之间的端口";
  return "";
}

export function resetDeviceDrafts() {
  for (const id of Object.keys(deviceDrafts)) delete deviceDrafts[id];
}
