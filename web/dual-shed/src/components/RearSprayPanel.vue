<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { backend, isDeviceConnected, manualBlockReason, sendCommand, messageOf, numeric } from "../console/backend";
import { duration, notify, sheds } from "../console/state";
import { rearDevices, rearInstruments, rearVfdGears } from "../console/rearSpray";

type RearDevice = typeof rearDevices[number] | typeof rearInstruments[number];
type DriveDevice = Extract<typeof rearDevices[number], { role: "drive" }>;
type Mode = "auto" | "manual";
type Direction = "forward" | "reverse";

const busy = ref(false);
const rear = sheds.rear;
const moving = computed(() => rear.atom1 || rear.atom2);
const valveOn = computed(() => rear.spray || (isDeviceConnected("rear.water") && backend.values["rear.water"]?.values.enabled === true));
const manualDirection = ref<Direction>("forward");

watch(() => backend.outputs["rear.frequency1"], val => {
  if (typeof val === "number" && val < 0) manualDirection.value = "reverse";
  else if (typeof val === "number" && val > 0) manualDirection.value = "forward";
});

// 与高温棚一致：未启动自动养生时全部可控设备默认固定为“手动”并直接开放手动操作。
function rowMode(output: string): Mode {
  return !rear.running || rear.manualDevices[output] || rear.mode === "manual" ? "manual" : "auto";
}

const valveBlockReason = computed(() => manualBlockReason("rear.water") ||
  (rear.running ? "请先结束低温棚养生" : moving.value || backend.rearStopping ? "请先停止变频器" : ""));

function driveDisabled(output: string) {
  return busy.value || rear.running || backend.rearStopping || !!manualBlockReason(output);
}
function commandedSigned(output: string): number {
  const val = backend.outputs[output];
  return typeof val === "number" && Number.isFinite(val) ? val : 0;
}
function commandedFrequency(output: string): number {
  return Math.abs(commandedSigned(output));
}
function isDriveRunning(device: DriveDevice): boolean {
  if (commandedSigned(device.output) !== 0) return true;
  if (!isDeviceConnected(device.id)) return false;
  const vals = backend.values[device.id]?.values;
  const freq = typeof vals?.frequency === "number" ? Math.abs(vals.frequency) : 0;
  return freq > 0 || vals?.running === true;
}
function selectDirection(device: DriveDevice, dir: Direction) {
  if (driveDisabled(device.output) || dir === manualDirection.value) return;
  if (isDriveRunning(device)) {
    notify("请先点击停止，待变频器停稳后再切换方向");
    return;
  }
  manualDirection.value = dir;
}

async function changeRowMode(output: string, event: Event) {
  const select = event.target as HTMLSelectElement;
  const desired = select.value as Mode;
  select.value = rowMode(output);
  if (!rear.running || busy.value || backend.rearStopping || desired === rowMode(output)) return;
  const blocked = manualBlockReason(output);
  if (blocked) return notify(blocked);
  busy.value = true;
  try {
    await sendCommand("set_device_mode", { shed: "rear", output, mode: desired });
  } catch (e) {
    notify(messageOf(e));
  } finally {
    busy.value = false;
  }
}
async function applyDriveFrequency(device: DriveDevice, frequency: number) {
  if (busy.value || backend.rearStopping || rowMode(device.output) !== "manual") return;
  const blocked = rear.running && !rear.manualDevices[device.output] ? "请先结束低温棚养生" : manualBlockReason(device.output);
  if (blocked) return notify(blocked);
  const signed = frequency === 0 ? 0 : (manualDirection.value === "reverse" ? -frequency : frequency);
  const dirText = manualDirection.value === "reverse" ? "向前" : "向后";
  busy.value = true;
  try {
    await sendCommand("set_output", { shed: "rear", output: device.output, value: signed });
    notify(frequency === 0 ? `${device.label}停止指令已发送，请查看实际反馈` : `${device.label}已下发${dirText} ${frequency} Hz，请查看实际反馈`);
  } catch (e) {
    notify(messageOf(e));
  } finally {
    busy.value = false;
  }
}

const ballDisabled = computed(() => busy.value || (rear.running && !rear.manualDevices["rear.valve"]) || !!manualBlockReason("rear.valve"));
const ballOpening = ref<number | string>("");
const validBallOpening = computed(() => typeof ballOpening.value === "number" && Number.isFinite(ballOpening.value)
  && ballOpening.value >= 0 && ballOpening.value <= 100);
async function applyBallOpening() {
  if (ballDisabled.value || rowMode("rear.valve") !== "manual" || !validBallOpening.value) return;
  busy.value = true;
  try { await sendCommand("set_output", { shed: "rear", output: "rear.valve", value: ballOpening.value }); }
  catch (e) { notify(messageOf(e)); }
  finally { busy.value = false; }
}

const driveDevices = rearDevices.filter((device): device is DriveDevice => device.role === "drive");
const feedbackDevices = computed(() => [
  ...rearDevices.filter(device => device.role === "spray"),
  ...(backend.rearInstrumentsInstalled ? rearInstruments : []),
  ...rearDevices.filter(device => device.role === "limit"),
]);
const valveUnavailable = computed(() => busy.value || !!valveBlockReason.value
  || rowMode("rear.water") !== "manual" || (!valveOn.value && !isDeviceConnected("rear.water")));
const autoDirectionText = computed(() => {
  const detailDir = rear.motionDetail?.direction;
  if (detailDir === "forward") return "向前";
  if (detailDir === "backward") return "向后";
  return commandedSigned("rear.frequency1") < 0 ? "向前" : "向后";
});
const panelStatusTone = computed(() => {
  if (rear.running) {
    if (rear.motionPhase === "dwell") return "is-waiting";
    if (rear.motionPhase === "stopping") return "is-stopping";
    return "is-running";
  }
  if (backend.rearStopping) return "is-stopping";
  if (rear.fault) return "is-fault";
  return "is-stopped";
});
const panelStatusText = computed(() => {
  if (rear.recovery === "checking") return `正在检查设备 · 已运行 ${duration(rear.elapsed)}`;
  if (rear.recovery === "blocked") return `养护已暂停 · 已运行 ${duration(rear.elapsed)}`;
  if (rear.running) {
    const totalPart = rear.stageDuration > 0 ? ` / ${duration(rear.stageDuration)}` : "";
    if (rear.motionPhase === "dwell") {
      const remain = duration(Math.ceil(rear.motionDetail?.dwell_remaining ?? 0));
      return `间歇等待中（剩余 ${remain}）· 已运行 ${duration(rear.elapsed)}${totalPart}`;
    }
    if (rear.motionPhase === "stopping") {
      return `到端减速停车中 · 已运行 ${duration(rear.elapsed)}${totalPart}`;
    }
    return `${autoDirectionText.value}喷淋行走中 · 已运行 ${duration(rear.elapsed)}${totalPart}`;
  }
  if (backend.rearStopping) return "正在停机关闭设备";
  if (rear.fault) {
    return `故障已停机${rear.lastTaskSummary ? ` · 上次运行 ${duration(rear.lastTaskSummary.elapsed)}` : ""}`;
  }
  return `当前已停机${rear.lastTaskSummary ? ` · 上次运行 ${duration(rear.lastTaskSummary.elapsed)}` : ""}`;
});
const vfdAutoStatusText = computed(() => {
  if (rear.motionPhase === "dwell") {
    return `间歇等待停机（0 Hz）· 剩余 ${duration(Math.ceil(rear.motionDetail?.dwell_remaining ?? 0))} 后换向`;
  }
  if (rear.motionPhase === "stopping") {
    return "触发行程开关 · 正在减速停车（0 Hz）";
  }
  const freq = rear.motionDetail?.frequency || rear.taskRecipe?.motion?.frequency || commandedFrequency("rear.frequency1");
  return freq ? `自动${autoDirectionText.value}行走 · ${freq} Hz` : `自动${autoDirectionText.value}行走`;
});
const valveAutoStatusText = computed(() =>
  rear.motionPhase === "dwell" || rear.motionPhase === "stopping" ? "停车等待期间自动关闭" : "行走期间自动开启喷淋",
);
function reading(device: RearDevice) {
  if (!isDeviceConnected(device.id)) return "—";
  const values = backend.values[device.id]?.values;
  if (device.role === "valve" || device.role === "flow") {
    const opening = device.role === "valve";
    const value = numeric(backend.values[device.id], opening ? "opening" : "flow");
    return value === null ? "—" : opening ? `${value} %` : `${value.toFixed(2)} m³/h`;
  }
  if (device.role === "spray") return typeof values?.enabled === "boolean" ? values.enabled ? "开" : "关" : "—";
  if (device.role === "limit") return typeof values?.triggered === "boolean" ? values.triggered ? "有车" : "无车" : "—";
  const frequency = values?.frequency;
  return typeof frequency === "number" && Number.isFinite(frequency) ? `${Math.abs(frequency).toFixed(1)} Hz` : "—";
}
async function toggleValve() {
  if (valveUnavailable.value) return;
  busy.value = true;
  try {
    await sendCommand("set_output", { shed: "rear", output: "rear.water", value: !valveOn.value });
  } catch (e) { notify(messageOf(e)); }
  finally { busy.value = false; }
}
</script>

<template>
  <div class="device-panel-heading">
    <h2>养护循环</h2>
    <span v-if="backend.connected && backend.healthy" class="rear-cycle-inline-status" :class="panelStatusTone" role="status">{{ panelStatusText }}</span>
  </div>
  <div class="realtime-device-controls rear-device-controls" role="group" aria-label="低温棚设备控制">
    <div class="realtime-device-columns" aria-hidden="true"><span>设备</span><span>连接状态</span><span>实际反馈</span><span>控制方式</span><span>设备操作</span></div>
    <div v-for="device in driveDevices" :key="device.id" class="realtime-device-row rear-vfd-row">
      <strong>{{ device.label }}</strong>
      <span class="connection realtime-connection" :class="{ offline: !isDeviceConnected(device.id) }" :aria-label="`${device.label}连接状态`">{{ isDeviceConnected(device.id) ? '连通' : '未连通' }}</span>
      <span class="device-feedback" :aria-label="`${device.label}实际反馈`">{{ reading(device) }}</span>
      <select :value="rowMode(device.output)" data-touch-native :aria-label="`${device.label}控制方式`" :disabled="!rear.running || busy || backend.rearStopping || !!manualBlockReason(device.output)" @change="changeRowMode(device.output, $event)">
        <option value="auto">自动</option><option value="manual">手动</option>
      </select>
      <div v-if="rowMode(device.output) === 'manual'" class="device-manual-control rear-vfd-gears" role="group" :aria-label="`${device.label}方向与频率档位`">
        <div class="rear-vfd-dir-group" role="group" :aria-label="`${device.label}旋转方向`">
          <button type="button" :class="manualDirection === 'forward' ? 'primary' : 'secondary'"
            :aria-pressed="manualDirection === 'forward'" :disabled="driveDisabled(device.output)"
            @click="selectDirection(device, 'forward')">向后</button>
          <button type="button" :class="manualDirection === 'reverse' ? 'primary' : 'secondary'"
            :aria-pressed="manualDirection === 'reverse'" :disabled="driveDisabled(device.output)"
            @click="selectDirection(device, 'reverse')">向前</button>
        </div>
        <i class="rear-vfd-divider" aria-hidden="true" />
        <button v-for="gear in rearVfdGears" :key="gear.key" type="button"
          :class="commandedFrequency(device.output) === gear.frequency ? 'primary' : 'secondary'"
          :disabled="driveDisabled(device.output)"
          @click="applyDriveFrequency(device, gear.frequency)">{{ gear.label }}</button>
        <button type="button" class="secondary rear-vfd-stop"
          :disabled="driveDisabled(device.output)"
          @click="applyDriveFrequency(device, 0)">停止</button>
      </div>
      <span v-else class="rear-auto-hint">{{ vfdAutoStatusText }}</span>
    </div>
    <div v-for="device in feedbackDevices" :key="device.id" class="realtime-device-row" :class="{ 'rear-limit-row': device.role === 'limit' }">
      <strong>{{ device.label }}</strong>
      <span class="connection realtime-connection" :class="{ offline: !isDeviceConnected(device.id) }" :aria-label="`${device.label}连接状态`">{{ isDeviceConnected(device.id) ? '连通' : '未连通' }}</span>
      <span class="device-feedback">{{ reading(device) }}</span>
      <template v-if="device.role === 'spray'">
        <select :value="rowMode('rear.water')" data-touch-native aria-label="电磁阀控制方式" :disabled="true">
          <option value="auto">自动</option><option value="manual">手动</option>
        </select>
        <div class="device-manual-control">
          <button v-if="rowMode('rear.water') === 'manual'" type="button" class="switch" role="switch" aria-label="电磁阀手动开关" :aria-checked="valveOn" :class="{ on: valveOn }" :disabled="valveUnavailable" @click="toggleValve"><i /></button>
          <span v-else class="rear-auto-hint">{{ valveAutoStatusText }}</span>
        </div>
      </template>
      <template v-else-if="device.role === 'valve'">
        <select :value="rowMode('rear.valve')" data-touch-native aria-label="低温棚电动球阀控制方式"
          :disabled="!rear.running || busy || !!manualBlockReason('rear.valve')" @change="changeRowMode('rear.valve', $event)">
          <option value="auto">自动</option><option value="manual">手动</option>
        </select>
        <form v-if="rowMode('rear.valve') === 'manual'" class="device-manual-control rear-drive-actions" @submit.prevent="applyBallOpening">
          <div class="unit-input">
            <input v-model.number="ballOpening" type="number" min="0" max="100" step="any" inputmode="decimal"
              aria-label="低温棚电动球阀开度" :disabled="ballDisabled" /><span>%</span>
          </div>
          <button class="secondary" :disabled="ballDisabled || !validBallOpening">应用</button>
        </form>
        <span v-else class="rear-auto-hint">{{ !rear.taskRecipe?.motion?.ball_valve_open ? '未启用水循环自动开阀' : isDeviceConnected('rear.valve') ? '水循环保温自动开启（100%）' : '未连通，不影响自动运行' }}</span>
      </template>
      <template v-else>
        <span class="rear-readonly-cell" aria-hidden="true">—</span>
        <span class="rear-readonly-cell" aria-hidden="true">—</span>
      </template>
    </div>
  </div>
</template>
