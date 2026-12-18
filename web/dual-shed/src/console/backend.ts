import { computed, reactive } from "vue";
import { sheds, readings, alarms, beams, preferences, type ShedId } from "./state";
import { devices, applyEquipment, isRelayId, serialPorts, type Driver, type SerialPort, type ConfigRow, type CatalogRow } from "./equipment";
import { commandId } from "../api";
import { sensorAverage } from "./sensorReadings";
import { rearInstruments, RETIRED_REAR_LIMIT_IDS } from "./rearSpray";

import { applyDisplaySettings, displayRevision, displayAdjustmentsKey, legacyAdjustments,
  type DisplayAdjustments, type CabinetDisplaySettings } from "./displayAdjustments";

export interface DeviceReading {
  quality: "good" | "simulated" | "offline" | "disabled" | "unavailable";
  values: Record<string, number | boolean>;
  stale?: boolean;
  age_seconds?: number;
}
export interface TelemetryRecord {
  schema: string; message_id: string; recorded_at: string; simulation: boolean;
  device_id: string | null; device_name: string | null;
  devices: Record<string, { quality: string; stale: boolean; values: Record<string, number | boolean | null> }>;
  commanded_outputs: Record<string, number | boolean>;
}
export interface HistoryColumn {
  id: string; name: string; shed: "front" | "rear"; kind: string;
  metrics: { key: string; label: string; unit: string; type: "number" | "boolean" }[];
}
export interface Sample { id: number; recorded_at: string; devices: Record<string, DeviceReading>; telemetry?: TelemetryRecord; legacy?: boolean }
export interface DeviceIdentity { lock_screen_name: string; name: string; code: string; revision: string; code_editable: boolean }
export interface EmergencyState { active: boolean; status: string; items: Record<string, { status: string; message: string }> }
export const backend = reactive({
  emergency: { active: false, status: "idle", items: {} } as EmergencyState,
  connected: false, healthy: false, version: "—", acquisitionOnly: true, rearFrequencyAvailable: false,
  controlAvailable: false, maintenance: false, revision: 0, csrf: "",
  automaticAvailable: false, rearSprayAvailable: false, rearManualFrequency: null as number | null, rearStopping: false, manualOutputs: [] as string[],
  mqttConnected: false, unlocked: false, updating: false,
  deviceName: "养护控制台", deviceCode: "", lockScreenName: "艾环梦",
  rearInstrumentsInstalled: false, configuration: [] as ConfigRow[], catalog: [] as CatalogRow[],
  values: {} as Record<string, DeviceReading>,
  outputs: {} as Record<string, number | boolean>,
});
export const liveSamples = reactive<Sample[]>([]);
export function isDeviceConnected(id: string) {
  const device = devices.find(item => item.id === id), reading = backend.values[id];
  return !!device?.enabled && backend.connected && backend.healthy
    && reading?.quality === "good" && !reading.stale;
}
export function localControlBlockReason() {
  if (!backend.connected) return "正在连接设备服务，请稍候";
  if (!backend.healthy) return "设备服务不可用";
  if (backend.emergency.active) return "正在执行急停";
  if (backend.updating) return "软件更新中，请等待更新完成";
  if (backend.maintenance) return "正在核对软件更新，请稍候";
  if (preferences.allowRemote) return "当前由远程控制，请在“控制与锁定”中切回本地";
  return "";
}
export function cycleBlockReason(rear = false) {
  const blocked = localControlBlockReason();
  if (blocked) return blocked;
  if (backend.acquisitionOnly) return "当前仅允许采集，未开放设备控制";
  if (!backend.controlAvailable) return "当前没有可控制的设备，请核对设备接入与控制权限";
  if (!(rear ? backend.rearSprayAvailable : backend.automaticAvailable)) {
    const sprayEnabled = !rear && devices.some(item => item.id === "front.spray" && item.enabled);
    return rear
      ? "请核对变频器和电磁阀的接入与控制权限"
      : sprayEnabled
        ? "请核对电动球阀、雾化供水电磁阀、喷淋电磁阀和两侧雾化器的接入与控制权限"
        : "请核对电动球阀、雾化供水电磁阀和两侧雾化器的接入与控制权限";
  }
  return "";
}
export const controlBlockReason = computed(() => cycleBlockReason());
export function manualBlockReason(output?: string) {
  const blocked = localControlBlockReason();
  if (blocked) return blocked;
  if (backend.acquisitionOnly) return "当前仅允许采集，未开放手动控制";
  if (output && !backend.manualOutputs.includes(output)) {
    const deviceId = output === "rear.frequency1" ? "rear.vfd1" : output === "rear.frequency2" ? "rear.vfd2" : output;
    const device = devices.find(d => d.id === deviceId);
    if (!device?.enabled) return "请先在设备管理中接入该设备";
    return "该设备未开放手动输出，请核对协议、控制权限和通道";
  }
  return backend.manualOutputs.length ? "" : "当前没有可手动控制的设备";
}
export const messageOf = (error: unknown) => {
  if (error instanceof Error && ["TimeoutError", "AbortError"].includes(error.name)) return "请求超时，请重试";
  if (error instanceof TypeError || error instanceof SyntaxError) return "服务连接异常，请稍后重试";
  return error instanceof Error && /[\u3400-\u9fff]/.test(error.message) ? error.message : "操作失败，请重试";
};
export function applyDeviceIdentity(identity: Pick<DeviceIdentity, "name" | "code"> & Partial<Pick<DeviceIdentity, "lock_screen_name">>) {
  backend.lockScreenName = identity.lock_screen_name || "艾环梦";
  backend.deviceName = identity.name || "养护控制台"; backend.deviceCode = identity.code || "";
  if (typeof document !== "undefined") document.title = `${backend.deviceName} · 养护控制台`;
}

export class PasswordRequired extends Error {}

function requestSignal(timeoutMs: number, signal?: AbortSignal): AbortSignal {
  const timeout = AbortSignal.timeout(timeoutMs);
  return signal && typeof AbortSignal.any === "function" ? AbortSignal.any([timeout, signal]) : (signal ?? timeout);
}

export async function api<T = any>(path: string, method = "GET", body?: unknown, signal?: AbortSignal): Promise<T> {
  const response = await fetch(`/api/${path}`, {
    method, credentials: "same-origin", cache: "no-store", signal: requestSignal(8000, signal),
    headers: { "Content-Type": "application/json", ...(method !== "GET" ? { "X-CSRFToken": backend.csrf } : {}) },
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  const data = await response.json();
  if (response.status === 403 && data.code === "password_required") throw new PasswordRequired(data.message);
  if (!response.ok) throw new Error(data.message || data.detail || data.non_field_errors?.[0] ||
    (Array.isArray(data) && typeof data[0] === "string" ? data[0] : "请求失败，请重新载入后重试"));
  return data as T;
}
export async function refreshBeams() {
  const data = await api<{ records: { id: string; name: string; bridge: string; beam_type: string }[] }>("beams?limit=1000");
  beams.splice(0, beams.length, ...data.records.map(b => ({ id: b.id, name: b.name || b.id, bridge: b.bridge || "—", type: b.beam_type || "—" })));
}
export function numeric(reading: DeviceReading | undefined, key: string): number | null {
  const value = reading?.values[key];
  return reading && !reading.stale && reading.quality === "good" && typeof value === "number" && Number.isFinite(value) ? value : null;
}
function average(sample: Sample, shed: ShedId, key: string) {
  const values = [1, 2, 3].map(n => numeric(sample.devices[`${shed}.sensor${n}`], key)).filter((v): v is number => v !== null);
  return values.length ? values.reduce((a, b) => a + b, 0) / values.length : null;
}
function rebuildTrend() {
  readings.splice(0, readings.length, ...liveSamples.map(s => ({ at: Date.parse(s.recorded_at),
    frontT: average(s, "front", "temperature"), frontH: average(s, "front", "humidity"),
    rearT: average(s, "rear", "temperature"), rearH: average(s, "rear", "humidity") })));
}
export async function fetchSamples(from: number, to: number): Promise<Sample[]> {
  return (await fetchSampleResult(from, to)).items;
}
export async function fetchSampleResult(from: number, to: number, fields: "full" | "chart" = "full") {
  const query = new URLSearchParams({ from: new Date(from).toISOString(), to: new Date(to).toISOString(), limit: "1000" });
  if (fields !== "full") query.set("fields", fields);
  return api<{ items: Sample[]; total: number; downsampled: boolean; columns: HistoryColumn[] }>(`samples?${query}`);
}
export interface SamplePage {
  items: Sample[]; total: number; columns: HistoryColumn[]; page: number; pages: number;
  page_size: number; snapshot_id: number; downsampled: false;
}
export function fetchSamplePage(from: number, to: number, page: number, pageSize: number, snapshotId?: number) {
  const query = new URLSearchParams({ from: new Date(from).toISOString(), to: new Date(to).toISOString(), page: String(page), page_size: String(pageSize) });
  if (snapshotId !== undefined) query.set("snapshot_id", String(snapshotId));
  return api<SamplePage>(`samples?${query}`);
}
export async function loadEquipment() {
  const data = await api<{ revision: number; simulation: boolean; rear_instruments_installed: boolean; devices: ConfigRow[]; catalog: CatalogRow[]; relay_drivers?: Driver[]; serial_ports: SerialPort[] }>("equipment?port_format=1");
  if (data.serial_ports) serialPorts.splice(0, serialPorts.length, ...data.serial_ports);
  applyEquipment(data.catalog, data.devices, data.relay_drivers || []);
  backend.rearInstrumentsInstalled = data.rear_instruments_installed;
  backend.configuration = data.devices; backend.catalog = data.catalog; backend.revision = data.revision;
}
export async function saveDisplaySettings(sheds: DisplayAdjustments, revision: number) {
  const saved = await api<CabinetDisplaySettings>("display-adjustments", "PUT", { sheds, revision });
  applyDisplaySettings(saved);
  try { localStorage.removeItem(displayAdjustmentsKey); } catch { /* 柜端已保存。 */ }
}
let importingDisplay: Promise<void> | null = null;
let retryDisplayImportAfter = 0;
async function syncDisplaySettings(saved: CabinetDisplaySettings) {
  applyDisplaySettings(saved);
  if (saved.revision || displayRevision.value || !backend.unlocked || Date.now() < retryDisplayImportAfter) return;
  if (importingDisplay) return importingDisplay;
  const legacy = legacyAdjustments();
  if (!legacy || Object.values(legacy).every(group => Object.values(group).every(
    rule => rule.mode === "factor" && rule.value === 1))) return;
  importingDisplay = saveDisplaySettings(legacy, 0)
    .catch(() => { retryDisplayImportAfter = Date.now() + 15000; })
    .finally(() => { importingDisplay = null; });
  return importingDisplay;
}

let lastStatusSeq: number | undefined;
let authEpoch = 0;
let authPending = 0;
let pollAbort: AbortController | null = null;
let scheduleImmediatePoll: (() => void) | null = null;

export async function refreshStatus(sinceSeq?: number, signal?: AbortSignal) {
  const epoch = authEpoch;
  try {
    const path = sinceSeq !== undefined ? `status?since_seq=${sinceSeq}&wait=1.5` : "status";
    const data = await api(path, "GET", undefined, signal);
    if (typeof data.seq === "number" && epoch === authEpoch) lastStatusSeq = data.seq;
    applyDeviceIdentity({ lock_screen_name: data.device?.lock_screen_name, name: data.device?.name, code: data.device?.code || data.device?.id });
    Object.assign(backend, { connected: true, healthy: data.healthy,
      ...(epoch === authEpoch && authPending === 0 ? { csrf: data.csrf_token, unlocked: !!data.unlocked } : {}),
      version: data.version, acquisitionOnly: !!data.acquisition_only,
      emergency: data.state?.emergency || { active: false, status: "idle", items: {} },
      controlAvailable: data.healthy && !!data.state?.control_available,
      automaticAvailable: data.healthy && !!data.state?.automatic_available,
      rearFrequencyAvailable: data.healthy && !!(data.state?.rear_frequency_available ?? data.state?.rear_spray_available),
      rearSprayAvailable: data.healthy && !!data.state?.rear_spray_available,
      rearManualFrequency: data.state?.sheds?.rear?.manual_frequency ?? null,
      manualOutputs: data.healthy ? data.state?.manual_outputs || [] : [],
      rearStopping: data.healthy && data.state?.sheds?.rear?.motion_phase === "stopping" && !data.state?.sheds?.rear?.task,
      maintenance: !!data.state?.maintenance, mqttConnected: !!data.state?.mqtt_connected,
      updating: !!data.updating,
      values: data.healthy ? data.state?.devices || {} : {},
      outputs: data.healthy ? data.state?.outputs || {} : {} });
    preferences.allowRemote = data.state?.authority === "remote";
    if (data.state?.configuration_revision && backend.revision !== data.state.configuration_revision) await loadEquipment();
    for (const id of ["front", "rear"] as const) {
      const shed = sheds[id], remote = data.state?.sheds[id];
      shed.temperature = data.healthy ? sensorAverage(backend.values, id, "temperature") : null;
      shed.humidity = data.healthy ? sensorAverage(backend.values, id, "humidity") : null;
      if (remote) Object.assign(shed, { beam: remote.beam_id || "", trolley: remote.trolley_number ?? null, mode: remote.mode,
        manualDevices: remote.manual_devices || {}, cycles: remote.cycles || {},
        running: !!remote.task, elapsed: remote.task?.elapsed || 0, taskId: remote.task?.id ?? null,
        recovery: remote.task ? remote.recovery ?? null : null,
        stageIndex: remote.task?.stage_index ?? -1, stageElapsed: remote.task?.stage_elapsed || 0,
        stageDuration: remote.task?.recipe?.stages[remote.task.stage_index]?.duration_seconds || 0,
        taskRecipe: remote.task?.recipe || null,
        started: remote.task ? Date.parse(remote.task.started_at) : 0,
        motionPhase: remote.motion_phase ?? null,
        motionDetail: remote.motion_detail ?? null,
        trackMemory: remote.track_memory ?? null,
        fault: remote.fault ?? null,
        faultMessage: remote.fault_message ?? remote.last_task_summary?.fault_message ?? null,
        lastTaskSummary: remote.last_task_summary ?? null,
        stage: remote.task
          ? (id === "front"
            ? ["升温养护", "恒温养护", "降温养护"][remote.task.stage_index] || "—"
            : remote.motion_phase === "dwell"
              ? "到端间歇等待"
              : remote.motion_phase === "stopping"
                ? "到端减速停车"
                : remote.motion_detail?.direction === "forward"
                  ? "向前喷淋行走"
                  : remote.motion_detail?.direction === "backward"
                    ? "向后喷淋行走"
                    : "喷淋养护")
          : id === "rear" && backend.rearStopping
            ? "正在停机"
            : remote.fault === "sensor_loss"
              ? "测点失联停机"
              : remote.fault
                ? "设备故障停机"
                : "待机" });
      const o = data.state?.outputs || {};
      Object.assign(shed, { valve: o[id === "front" ? "front.valve" : "rear.frequency1"] || 0,
        atom1: !!o[id === "front" ? "front.atomizer1" : "rear.frequency1"],
        atom2: !!o[id === "front" ? "front.atomizer2" : "rear.frequency2"], spray: !!o[`${id}.water`] });
    }
    for (const d of devices) {
      const value = backend.values[d.id];
      d.online = !d.enabled || !data.healthy || value?.quality === "simulated" ? null : !!value && !value.stale && value.quality === "good";
    }
    if (data.display_adjustments) await syncDisplaySettings(data.display_adjustments);
  } catch (error) {
    if (signal?.aborted) throw error;
    Object.assign(backend, { connected: false, healthy: false, controlAvailable: false, values: {}, outputs: {} });
    for (const shed of Object.values(sheds)) { shed.temperature = null; shed.humidity = null; }
    for (const d of devices) d.online = null;
    throw error;
  }
}
export async function login(password: string) {
  ++authPending;
  ++authEpoch;
  pollAbort?.abort();
  try {
    if (!backend.csrf) {
      const statusData = await api("status");
      backend.csrf = statusData.csrf_token;
    }
    let data;
    try {
      data = await api("access", "POST", { password });
    } catch (error) {
      if (!(error instanceof Error && /令牌|CSRF/i.test(error.message))) throw error;
      const statusData = await api("status");
      backend.csrf = statusData.csrf_token;
      data = await api("access", "POST", { password });
    }
    ++authEpoch;
    lastStatusSeq = undefined;
    backend.csrf = data.csrf_token;
    backend.unlocked = true;
  } finally {
    --authPending;
  }
  scheduleImmediatePoll?.();
}
export async function settingsPasswordConfirmed(password?: string) {
  const result = password === undefined
    ? await api<{ confirmed: boolean }>("access/confirmation")
    : await api<{ confirmed: boolean }>("access/confirmation", "POST", { password });
  return result.confirmed;
}
export async function logout() {
  ++authPending;
  ++authEpoch;
  pollAbort?.abort();
  lastStatusSeq = undefined;
  backend.unlocked = false;
  try {
    await api("access", "DELETE");
  } finally {
    --authPending;
  }
}
export class CommandRejected extends Error {
  constructor(message: string, readonly code?: string) { super(message); }
}
export async function sendCommand(action: string, payload: unknown, waitMs = 10000) {
  const id = commandId();
  let result = await api("commands", "POST", { id, action, payload, expires_at: new Date(Date.now() + 30000).toISOString() });
  const deadline = performance.now() + waitMs;
  while (result.status === "accepted" && performance.now() < deadline) {
    await new Promise(resolve => setTimeout(resolve, 250));
    result = await api(`commands/${id}`);
  }
  if (result.status !== "executed") throw new CommandRejected(result.result?.message || "结果尚未确认，请查看设备状态后再操作", result.result?.code);
  if (action === "set_output") await refreshStatus().catch(() => {});
  else await refreshStatus();
  return result;
}
export async function saveDevice(row: ConfigRow, base: number, password?: string) {
  const exists = backend.configuration.some(d => d.id === row.id);
  const draft = exists ? backend.configuration.map(d => d.id === row.id ? row : d) : [...backend.configuration, row];
  return saveEquipmentConfiguration(draft, base, password);
}
export async function deleteRelay(relayId: string, base: number, password?: string) {
  const draft = backend.configuration
    .filter(d => d.id !== relayId)
    .map(d => d.access.type === "electrical" && d.access.module === relayId && !d.enabled
      ? { ...d, access: { type: "electrical" as const, module: "", channel: null } }
      : d);
  return saveEquipmentConfiguration(draft, base, password);
}
export async function saveEquipmentConfiguration(draft: ConfigRow[], base: number, password?: string, ports?: SerialPort[], rearInstrumentsInstalled?: boolean) {
  if (base !== backend.revision) throw new Error("配置已被修改，请重新载入后再保存");
  const normalizedDraft = draft.map(row => RETIRED_REAR_LIMIT_IDS.has(row.id)
    ? (row.id === "rear.vfd2"
      ? { ...row, enabled: false }
      : { ...row, enabled: false, protocol: "", address: null, access: { type: "electrical" as const, module: "", channel: null } })
    : row);
  const saved = await api("equipment", "POST", { base_revision: base, devices: normalizedDraft, password,
    serial_ports: ports, rear_instruments_installed: rearInstrumentsInstalled });
  await sendCommand("activate_configuration", { revision: saved.revision, expected_revision: base });
  await loadEquipment();
}
export async function refreshAlarms() {
  const events = (await api("events?limit=1000")).items.reverse();
  type TrackedAlarm = (typeof alarms)[number] & { shutdownOutput?: string; sensorTask?: string; outputId?: string; taskId?: string };
  const items: TrackedAlarm[] = [];
  for (const event of events) {
    if (["sensor_loss", "output_failure", "shutdown_output_failed"].includes(event.kind)) {
      const outId = ["output_failure", "shutdown_output_failed"].includes(event.kind) ? String(event.data.output || "") : "";
      const mappedOutId = outId === "rear.frequency1" ? "rear.vfd1" : outId === "rear.frequency2" ? "rear.vfd2" : outId;
      const outDev = mappedOutId ? devices.find(d => d.id === mappedOutId) : undefined;
      items.push({
        id: String(event.id),
        at: Date.parse(event.recorded_at),
        shed: event.data.shed,
        device: event.kind === "sensor_loss" ? "温湿度测点" : outDev?.name || "自动养护",
        level: "严重",
        text: event.kind === "sensor_loss" ? (event.data.message || "温湿度测点数据不完整，请检查采集状态。") : event.kind === "shutdown_output_failed" ? "设备关闭失败，请检查设备" : (event.data.message || "设备输出失败，请检查设备"),
        ...(event.kind === "sensor_loss" && event.data.task_id ? { sensorTask: event.data.task_id } : {}),
        ...(event.kind === "output_failure" && mappedOutId && event.data.task_id ? { outputId: mappedOutId, taskId: event.data.task_id } : {}),
        status: event.acknowledged_at ? "已确认" : "未确认",
        ended: null,
        ...(event.kind === "shutdown_output_failed" && outId ? { shutdownOutput: outId } : {}),
      });
    }
    if (event.kind === "shutdown_output_executed" && event.data.output) {
      const outId = String(event.data.output);
      for (let i = items.length - 1; i >= 0; i--) {
        const a = items[i]!;
        if (a.shed === event.data.shed && a.shutdownOutput === outId && !a.ended) {
          a.status = "已恢复";
          a.ended = Date.parse(event.recorded_at);
          break;
        }
      }
    }
    const rawId = String(event.data.device || "");
    if (event.kind === "device_recovered" && rawId === "front.sensors" && event.data.task_id) {
      for (let i = items.length - 1; i >= 0; i--) {
        const a = items[i]!;
        if (a.shed === event.data.shed && a.sensorTask === event.data.task_id && !a.ended) {
          a.status = "已恢复";
          a.ended = Date.parse(event.recorded_at);
          break;
        }
      }
      continue;
    }
    if (event.kind === "device_recovered" && rawId && event.data.task_id) {
      for (let i = items.length - 1; i >= 0; i--) {
        const a = items[i]!;
        if (a.shed === event.data.shed && a.outputId === rawId && a.taskId === event.data.task_id && !a.ended) {
          a.status = "已恢复";
          a.ended = Date.parse(event.recorded_at);
          break;
        }
      }
    }
    const d = devices.find(d => d.id === rawId);
    const isRelay = d?.kind === "relay" || isRelayId(rawId);
    const legacyRelayNames: Record<string, string> = {
      "front.relay": "485继电器8路输出",
      "rear.relay": "485继电器4路输入4路输出",
      "front.relay3": "485继电器8路输入8路输出",
    };
    const name = d?.name ?? event.data.device_name ?? legacyRelayNames[rawId] ?? rearInstruments.find(item => item.id === rawId)?.label;
    if (!name) continue;
    const location = (d?.shared || isRelay) ? "system" : d?.shed ?? "rear";
    if (event.kind === "device_offline") items.push({ id: String(event.id), at: Date.parse(event.recorded_at),
      shed: location, device: name, level: "警告", text: event.data.message || (event.data.quality === "stale" ? "采集数据过期" : "设备通信中断"),
      status: event.acknowledged_at ? "已确认" : "未确认", ended: null });
    if (["device_recovered", "device_disabled"].includes(event.kind)) {
      for (let i = items.length - 1; i >= 0; i--) {
        const a = items[i]!;
        if (a.shed === location && a.device === name && !a.ended) {
          a.status = "已恢复";
          a.ended = Date.parse(event.recorded_at);
          break;
        }
      }
    }
  }
  alarms.splice(0, alarms.length, ...items.reverse());
}
export function startBackend() {
  let stopped = false;
  let statusTimer: ReturnType<typeof setTimeout> | undefined;
  let beamsTimer: ReturnType<typeof setInterval> | undefined;
  let lastAlarmSync = 0;

  async function syncBeams() {
    if (stopped || !backend.unlocked) return;
    try {
      await refreshBeams();
    } catch { /* 梁片资料独立刷新，不阻塞实时设备状态流。 */ }
  }

  async function poll() {
    if (stopped) return;
    if (authPending > 0) {
      statusTimer = setTimeout(poll, 100);
      return;
    }
    let ok = false;
    const wasUnlocked = backend.unlocked;
    const controller = new AbortController();
    pollAbort = controller;
    try {
      await refreshStatus(backend.unlocked ? lastStatusSeq : undefined, controller.signal);
      ok = true;
      if (!stopped && backend.unlocked) {
        if (!wasUnlocked) void syncBeams();
        if (!wasUnlocked || performance.now() - lastAlarmSync >= 5000) {
          lastAlarmSync = performance.now();
          void refreshAlarms().catch(() => {});
        }
      }
    } catch {
      if (!controller.signal.aborted) lastStatusSeq = undefined;
    } finally {
      if (pollAbort === controller) pollAbort = null;
    }
    if (!stopped) {
      const delay = controller.signal.aborted ? 100 : (backend.unlocked ? (ok ? 50 : 1000) : 1500);
      statusTimer = setTimeout(poll, delay);
    }
  }

  scheduleImmediatePoll = () => {
    if (stopped) return;
    if (statusTimer !== undefined) clearTimeout(statusTimer);
    void poll();
  };
  void poll();
  void refreshBeams().catch(() => {});
  beamsTimer = setInterval(() => { void syncBeams(); }, 30000);
  return () => {
    stopped = true;
    scheduleImmediatePoll = null;
    pollAbort?.abort();
    if (statusTimer !== undefined) clearTimeout(statusTimer);
    if (beamsTimer !== undefined) clearInterval(beamsTimer);
  };
}
