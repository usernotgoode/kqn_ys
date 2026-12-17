<script setup lang="ts">
import { computed, ref } from "vue";
import AppIcon from "@ihmeng/touch-ui/components/AppIcon.vue";
import TouchDialog from "@ihmeng/touch-ui/components/TouchDialog.vue";
import { backend, numeric, isDeviceConnected, localControlBlockReason, manualBlockReason, sendCommand, messageOf } from "../console/backend";
import { atomizerTimings, type AtomizerTiming, type AtomizerSide } from "../console/recipes";
import { preferences, sheds, notify } from "../console/state";
import { frontDevices, frontControlDrafts, lastValveCommand } from "../console/frontControls";

const disabled = computed(() => !backend.healthy || backend.maintenance || backend.emergency.active || preferences.allowRemote);
type Atomizer = Extract<typeof frontDevices[number], { timingSide: AtomizerSide }>;
type Mode = "auto" | "manual";
const editing = ref<Atomizer | null>(null);
const timingDraft = ref<AtomizerTiming>({runMinutes:"", stopMinutes:""});
const timingError = ref("");
const modeBusy = ref(false), outputBusy = ref(false), cycleBusy = ref(false);

// 未启动养生时默认固定为手动；自动养生运行中允许单设备独立在“自动 / 手动”之间切换。
function rowMode(id: string): Mode {
  return !sheds.front.running || sheds.front.manualDevices[id] || sheds.front.mode === "manual" ? "manual" : "auto";
}
async function setMode(deviceId: string, mode: Mode) {
  if (!sheds.front.running || modeBusy.value || outputBusy.value || lastValveCommand.pending || mode === rowMode(deviceId)) return;
  const blocked = mode === "auto" ? localControlBlockReason() : manualBlockReason(deviceId);
  if (blocked) return notify(blocked);
  modeBusy.value = true;
  try {
    await sendCommand("set_device_mode", { shed: "front", output: deviceId, mode });
  } catch (e) {
    notify(messageOf(e));
  } finally {
    modeBusy.value = false;
  }
}
function onModeChange(device: { id: string }, event: Event) {
  const select = event.target as HTMLSelectElement;
  const choice = select.value as Mode;
  select.value = rowMode(device.id);
  void setMode(device.id, choice);
}
async function setOutput(id: string, value: number | boolean) {
  if (outputBusy.value || modeBusy.value || lastValveCommand.pending) return;
  const blocked = manualBlockReason(id);
  if (blocked) return notify(blocked);
  outputBusy.value = true;
  const valve = id === "front.valve" && typeof value === "number";
  if (valve) Object.assign(lastValveCommand, { target: value, message: "正在等待设备应答", pending: true });
  try {
    const command = await sendCommand("set_output", { shed: "front", output: id, value }, valve ? 35000 : undefined);
    const message = valve ? command.result?.message || "请查看设备实际反馈" : "设定已发送，请查看设备实际反馈";
    if (valve) lastValveCommand.message = message;
    notify(message);
  } catch (e) {
    const lost = e instanceof TypeError || e instanceof SyntaxError || (e instanceof Error && ["TimeoutError", "AbortError"].includes(e.name));
    const message = valve && lost ? "暂未取得指令结果，请查看实际反馈" : messageOf(e);
    if (valve) lastValveCommand.message = message;
    notify(message);
  } finally {
    if (valve) lastValveCommand.pending = false;
    outputBusy.value = false;
  }
}
function timingText(timing: AtomizerTiming, empty: string) {
  return timing.runMinutes === "" || timing.stopMinutes === "" ? empty : `运行 ${timing.runMinutes} min · 停止 ${timing.stopMinutes} min`;
}
function cycleLabel(id: string) {
  const cycle = sheds.front.cycles[id];
  if (!cycle) return "起停时间";
  const detail = `运行 ${cycle.run_minutes} min · 停止 ${cycle.stop_minutes} min`;
  if (cycle.phase === "run_on") return `时序运行中 · ${detail}`;
  if (cycle.phase === "switching_off") return `正在关闭 · ${detail}`;
  if (cycle.phase === "stop_off") return `时序间歇中 · ${detail}`;
  if (cycle.phase === "switching_on") return `正在开启 · ${detail}`;
  return `时序待启动 · ${detail}`;
}
function openTiming(device: Atomizer) {
  const cycle = sheds.front.cycles[device.id];
  timingDraft.value = { runMinutes: cycle ? cycle.run_minutes : 5, stopMinutes: cycle ? cycle.stop_minutes : 5 };
  timingError.value = "";
  editing.value = device;
}
function validateTiming() {
  const { runMinutes, stopMinutes } = timingDraft.value;
  if (typeof runMinutes !== "number" || !Number.isInteger(runMinutes) || runMinutes < 1 || runMinutes > 1440) return "单次运行必须为1至1440分钟的整数";
  if (typeof stopMinutes !== "number" || !Number.isInteger(stopMinutes) || stopMinutes < 1 || stopMinutes > 1440) return "停止间隔必须为1至1440分钟的整数";
  return "";
}
async function saveTiming() {
  const device = editing.value;
  if (!device || disabled.value || !backend.unlocked || cycleBusy.value || rowMode(device.id) !== "manual") return;
  const error = validateTiming();
  if (error) {
    timingError.value = error;
    return;
  }
  cycleBusy.value = true;
  try {
    await sendCommand("set_manual_cycle", { shed: "front", output: device.id, enabled: true,
      run_minutes: timingDraft.value.runMinutes as number, stop_minutes: timingDraft.value.stopMinutes as number });
    timingError.value = "";
    editing.value = null;
  } catch (e) {
    timingError.value = messageOf(e);
  } finally {
    cycleBusy.value = false;
  }
}
async function disableTiming() {
  const device = editing.value;
  if (!device || cycleBusy.value) return;
  cycleBusy.value = true;
  try {
    await sendCommand("set_manual_cycle", { shed: "front", output: device.id, enabled: false, run_minutes: 1, stop_minutes: 1 });
    timingError.value = "";
    editing.value = null;
  } catch (e) {
    timingError.value = messageOf(e);
  } finally {
    cycleBusy.value = false;
  }
}
function feedback(id: string, kind: "switch" | "valve" | "flow") {
  if (!backend.healthy) return "—";
  const reading = backend.values[id];
  if (!reading || reading.stale || reading.quality !== "good") return "—";
  if (kind === "valve") {
    const opening = numeric(reading, "opening");
    return opening === null ? "—" : `${opening} %`;
  }
  if (kind === "flow") {
    const flow = numeric(reading, "flow");
    return flow === null ? "—" : `${flow.toFixed(2)} m³/h`;
  }
  const value = reading?.values.enabled;
  return typeof value === "boolean"
    ? value ? "开" : "关" : "—";
}
// 开关显示优先真实反馈，反馈不可用时退回草稿状态。
function isOn(id: string) {
  const reading = backend.values[id];
  const actual = backend.healthy && reading && !reading.stale && reading.quality === "good" && typeof reading.values.enabled === "boolean"
    ? reading.values.enabled
    : null;
  return actual !== null ? actual : frontControlDrafts[id]!.enabled;
}
function toggleOutput(id: string) {
  void setOutput(id, !isOn(id));
}
function applyOpening(id: string) {
  const draft = frontControlDrafts[id]!;
  const opening = Number(draft.opening);
  if (draft.opening === "" || !Number.isFinite(opening) || opening < 0 || opening > 100) return notify("请输入有效数值");
  void setOutput(id, opening);
}
</script>

<template>
  <div class="realtime-device-controls" role="group" aria-label="高温棚设备控制">
    <div class="realtime-device-columns" aria-hidden="true"><span>设备</span><span>连接状态</span><span>实际反馈</span><span>控制方式</span><span>设备操作</span></div>
    <div v-for="device in frontDevices" :key="device.id" class="realtime-device-row">
      <strong>{{ device.label }}</strong>
      <span class="connection realtime-connection" :class="{offline:!isDeviceConnected(device.id)}" :aria-label="`${device.label}连接状态`">{{ isDeviceConnected(device.id) ? '连通' : '未连通' }}</span>
      <span class="device-feedback">{{ feedback(device.id, device.kind) }}</span>
      <template v-if="device.kind === 'flow'">
        <span class="rear-readonly-cell" aria-hidden="true">—</span>
        <span class="rear-readonly-cell" aria-hidden="true">—</span>
      </template>
      <template v-else>
        <select :value="rowMode(device.id)" data-touch-native :aria-label="`${device.label}控制方式`" :disabled="!sheds.front.running || modeBusy || outputBusy || lastValveCommand.pending" @change="onModeChange(device, $event)"><option value="auto">自动</option><option value="manual">手动</option></select>
        <div class="device-manual-control">
          <div v-if="device.kind === 'valve'" class="unit-input"><input v-model.number="frontControlDrafts[device.id]!.opening" type="number" min="0" max="100" step="1" inputmode="decimal" placeholder="—" :aria-label="`${device.label}手动开度`" :disabled="disabled || modeBusy || outputBusy || lastValveCommand.pending || rowMode(device.id) !== 'manual'" @change="applyOpening(device.id)" /><span>%</span></div>
          <button v-else type="button" class="switch" role="switch" :aria-label="`${device.label}手动开关`" :aria-checked="isOn(device.id)" :class="{on: isOn(device.id)}" :disabled="disabled || modeBusy || outputBusy || rowMode(device.id) !== 'manual'" @click="toggleOutput(device.id)"><i /></button>
          <template v-if="'timingSide' in device">
            <button v-if="rowMode(device.id) === 'manual'" type="button" class="secondary manual-timing-button"
              :aria-label="`${device.label}手动起停时间`" :disabled="disabled || !backend.unlocked || cycleBusy" @click="openTiming(device)">
              {{ cycleLabel(device.id) }}
            </button>
            <span v-else class="atomizer-timing-summary" :aria-label="`${device.label}时序`">{{ timingText(atomizerTimings[device.timingSide], '—') }}</span>
          </template>
        </div>
      </template>
      <p v-if="device.kind === 'valve' && lastValveCommand.target !== null" class="valve-command-result" role="status">上次手动目标 {{ lastValveCommand.target }}% · {{ lastValveCommand.message }}</p>
    </div>
  </div>
  <TouchDialog v-if="editing" title-id="manual-atomizer-timing-title" @close="editing = null">
    <form class="modal manual-timing-modal" @submit.prevent="saveTiming">
      <div class="section-heading">
        <h2 id="manual-atomizer-timing-title">{{ editing.label }}手动起停时间</h2>
        <button type="button" class="icon-button" aria-label="关闭" @click="editing = null"><AppIcon name="close" /></button>
      </div>
      <div class="manual-timing-fields">
        <label>单次运行（min）
          <input v-model.number="timingDraft.runMinutes" type="number" min="1" max="1440" step="1" inputmode="numeric" placeholder="—" @input="timingError = ''" />
        </label>
        <label>停止间隔（min）
          <input v-model.number="timingDraft.stopMinutes" type="number" min="1" max="1440" step="1" inputmode="numeric" placeholder="—" @input="timingError = ''" />
        </label>
      </div>
      <p v-if="timingError" class="form-error" role="alert">{{ timingError }}</p>
      <div class="dialog-actions">
        <button type="button" class="secondary" @click="editing = null">取消</button>
        <button v-if="editing && sheds.front.cycles[editing.id]" type="button" class="secondary" :disabled="cycleBusy" @click="disableTiming">停用时序</button>
        <button class="primary" :disabled="disabled || !backend.unlocked || cycleBusy">保存</button>
      </div>
    </form>
  </TouchDialog>
</template>

<style scoped>
.valve-command-result { grid-column: 1 / -1; margin: 0; color: var(--text); font-size: 15px; }
.manual-timing-button { min-width: 100px; padding: 4px 10px; font-size: 14px; white-space: normal; }
.manual-timing-modal { width: 396px; max-width: calc(100vw - 24px); }
.manual-timing-modal h2 { min-width: 0; }
.manual-timing-fields { display: grid; grid-template-columns: repeat(2, minmax(0, 144px)); gap: 12px; }
.manual-timing-fields label { display: flex; flex-direction: column; gap: 8px; font-size: 14px; }
.manual-timing-fields input { width: 100%; }
</style>
