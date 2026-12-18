<script setup lang="ts">
import { computed, ref, watch } from "vue";
import "../realtime.css";
import AppIcon from "@ihmeng/touch-ui/components/AppIcon.vue";
import TouchDialog from "@ihmeng/touch-ui/components/TouchDialog.vue";
import FrontDeviceControls from "../components/FrontDeviceControls.vue";
import FrontRecipeSettings from "../components/FrontRecipeSettings.vue";
import RearSprayPanel from "../components/RearSprayPanel.vue";
import RearSpraySettings from "../components/RearSpraySettings.vue";
import { rearDevices, rearRecipeError, rearRecipePayload, rearStartSummary, resolveRearStartContext } from "../console/rearSpray";
import { sheds, duration, beams, notify, preferences, type RearDirection, type ShedId } from "../console/state";
import { beamSelectionError } from "../console/curing";
import { autoRecipe, phaseNames, humidityLimits, coolingTarget, frontRecipePayload, recipeStartError } from "../console/recipes";
import { backend, cycleBlockReason, localControlBlockReason, sendCommand, messageOf, isDeviceConnected, numeric, CommandRejected } from "../console/backend";
import { devices } from "../console/equipment";
import { frontDevices } from "../console/frontControls";
import { displayValue } from "../console/displayAdjustments";

const busy = ref(false), assignmentBusy = ref(false);
const selectedShed = ref<ShedId>("front");
const controlBlockReason = computed(() => cycleBlockReason(selectedShed.value === "rear"));
const shed = computed(() => sheds[selectedShed.value]);
const assignmentUnavailable = computed(() => !backend.healthy || backend.emergency.active || busy.value || assignmentBusy.value);
const operationHint = computed(() => {
  if (!backend.healthy) return "";
  if (shed.value.recovery === "blocked") return "设备故障，请检修后继续养护。";
  if (shed.value.recovery === "checking") return "";
  return controlBlockReason.value || (selectedShed.value === "rear" && !backend.rearSprayAvailable ? "喷淋控制不可用" : "");
});
const resumeDisabled = computed(() => !backend.healthy || !(selectedShed.value === "rear" ? backend.rearSprayAvailable : backend.automaticAvailable) || backend.updating
  || backend.maintenance || backend.emergency.active || preferences.allowRemote || busy.value
  || (selectedShed.value === "rear" && !backend.rearSprayAvailable));
const beamDraft = ref(shed.value.beam);
const trolleyDraft = ref<number | "">(shed.value.trolley ?? "");
watch(() => [selectedShed.value, shed.value.beam, shed.value.trolley], () => {
  if (!assignmentBusy.value) {
    beamDraft.value = shed.value.beam;
    trolleyDraft.value = shed.value.trolley ?? "";
  }
});
type CycleAction = { kind: "start" | "stop" | "resume"; shedId: ShedId };
const pending = ref<CycleAction | null>(null);
const faultDetails = ref<string[] | null>(null);
const rearStartDirection = ref<RearDirection>("backward");
const rearStartContext = computed(() => {
  const frontTriggered = isDeviceConnected("rear.left.slow") && backend.values["rear.left.slow"]?.values?.triggered === true;
  const rearTriggered = isDeviceConnected("rear.right.stop") && backend.values["rear.right.stop"]?.values?.triggered === true;
  return resolveRearStartContext(frontTriggered, rearTriggered, sheds.rear.trackMemory);
});
const rearStartOverrideWarning = computed(() => {
  if (rearStartContext.value.lockedDirection) return "";
  const zone = sheds.rear.trackMemory?.zone;
  if (zone === "rear_overtravel" && rearStartDirection.value === "backward") {
    return "记录显示上次在后越位区，向后启动前请确认小车不在后挡板侧";
  }
  if (zone === "front_overtravel" && rearStartDirection.value === "forward") {
    return "记录显示上次在前越位区，向前启动前请确认小车不在前挡板侧";
  }
  return "";
});
watch(() => rearStartContext.value.lockedDirection, locked => {
  if (pending.value?.kind === "start" && pending.value.shedId === "rear" && locked) {
    rearStartDirection.value = locked;
  }
});
const frontStartFaults = computed(() => {
  const sprayEnabled = devices.some(item => item.id === "front.spray" && item.enabled);
  const faults: string[] = frontDevices.filter(device => {
    if (device.kind === "flow") return false;
    if (device.id === "front.spray" && !sprayEnabled) return false;
    const values = backend.values[device.id]?.values;
    return !isDeviceConnected(device.id) || (device.kind === "valve"
      ? typeof values?.opening !== "number" || !Number.isFinite(values.opening) || values.opening < 0 || values.opening > 100
      : typeof values?.enabled !== "boolean");
  }).map(device => device.label);
  if (sheds.front.temperature === null) faults.push("温度测点");
  if (sheds.front.humidity === null) faults.push("湿度测点");
  return faults;
});
const rearStartFaults = computed(() => {
  return rearDevices.filter(device => {
    const values = backend.values[device.id]?.values;
    return !isDeviceConnected(device.id) || (device.role === "limit" ? typeof values?.triggered !== "boolean"
      : device.role === "spray" ? typeof values?.enabled !== "boolean"
      : typeof values?.frequency !== "number" || !Number.isFinite(values.frequency));
  }).map(device => device.label);
});
const faultsFor = (id: ShedId): string[] => id === "front" ? frontStartFaults.value : rearStartFaults.value;
const startFaults = computed(() => faultsFor(selectedShed.value));
const startDisabled = computed(() => busy.value || assignmentBusy.value);
const maximumTemperature = computed(() => Math.max(...autoRecipe.map(p => Number(p.temperature))));
function showStartFault(details: string[]) {
  pending.value = null;
  faultDetails.value = details;
}
async function chooseBeam() {
  if (shed.value.running) { beamDraft.value = shed.value.beam; return false; }
  if (assignmentBusy.value) return false;
  assignmentBusy.value = true;
  try {
    const id = selectedShed.value;
    if (shed.value.beam === beamDraft.value) return true;
    if (shed.value.beam) await sendCommand("exit", { shed: id });
    if (beamDraft.value) await sendCommand("enter", { shed: id, beam_id: beamDraft.value });
    return true;
  } catch (e) { notify(messageOf(e)); beamDraft.value = shed.value.beam; return false; }
  finally { assignmentBusy.value = false; }
}
async function chooseTrolley() {
  if (shed.value.running) { trolleyDraft.value = shed.value.trolley ?? ""; return; }
  if (assignmentBusy.value) return;
  const number = trolleyDraft.value === "" ? null : Number(trolleyDraft.value);
  if (number === shed.value.trolley) return;
  assignmentBusy.value = true;
  try { await sendCommand("set_trolley", { shed: selectedShed.value, trolley_number: number }); }
  catch (e) { notify(messageOf(e)); trolleyDraft.value = shed.value.trolley ?? ""; }
  finally { assignmentBusy.value = false; }
}
function requestStart() {
  if (startDisabled.value) return;
  const blocked = localControlBlockReason();
  if (blocked) return notify(blocked);
  if (backend.acquisitionOnly) return notify(controlBlockReason.value);
  if (selectedShed.value === "rear" && backend.rearStopping) return notify("变频器正在停止");
  if (startFaults.value.length) return showStartFault(startFaults.value);
  const id = selectedShed.value;
  if (id === "rear" && sheds.rear.spray) return notify("请先关闭电磁阀。");
  const error = operationHint.value || (id === "front" ? recipeStartError() : rearRecipeError());
  if (error) return notify(error);
  if (id === "rear") rearStartDirection.value = rearStartContext.value.defaultDirection;
  pending.value = { kind: "start", shedId: id };
}
async function executeCycleAction(action: CycleAction | null) {
  if (!action || busy.value) return;
  if (!backend.connected || !backend.healthy) return notify("设备服务连接中，请恢复后重试");
  if (action.kind === "start" && faultsFor(action.shedId).length) return showStartFault(faultsFor(action.shedId));
  if (action.kind === "start" && operationHint.value) return notify(operationHint.value);
  if (action.kind === "resume" && resumeDisabled.value) return;
  busy.value = true;
  try {
    if (action.kind === "stop") await sendCommand("stop", { shed: action.shedId });
    else if (action.kind === "resume") {
      const task = sheds[action.shedId];
      if (!task.taskId || task.recovery !== "blocked") return;
      await sendCommand("resume", { shed: action.shedId, task_id: task.taskId });
    }
    else {
      if (!await chooseBeam()) return;
      const id = action.shedId;
      if (id !== "front" && sheds[id].mode !== "auto") await sendCommand("set_mode", { shed: id, mode: "auto" });
      const direction = id === "rear" ? (rearStartContext.value.lockedDirection ?? rearStartDirection.value) : undefined;
      await sendCommand("start", { shed: id, recipe: id === "front" ? frontRecipePayload() : rearRecipePayload(backend.rearInstrumentsInstalled, direction) });
    }
    pending.value = null;
  } catch (e) {
    if (action.kind === "start" && e instanceof CommandRejected && e.code === "device_fault") showStartFault([messageOf(e)]);
    else notify(messageOf(e));
  } finally { busy.value = false; }
}
const valueText = (value: number | null) => value === null ? "—" : value.toFixed(1);
const showFlowMetric = computed(() => selectedShed.value === "front" || backend.rearInstrumentsInstalled);
const flowValueText = computed(() => {
  const id = selectedShed.value === "front" ? "front.flow" : "rear.flow";
  if (!isDeviceConnected(id)) return "—";
  const v = numeric(backend.values[id], "flow");
  return v === null ? "—" : v.toFixed(2);
});
const rearDirectionText = computed(() => {
  const detailDir = sheds.rear.motionDetail?.direction;
  if (detailDir === "forward") return "向前";
  if (detailDir === "backward") return "向后";
  const cmd = backend.outputs["rear.frequency1"];
  return typeof cmd === "number" && cmd < 0 ? "向前" : "向后";
});
const rearStatusTitle = computed(() => {
  if (!backend.connected) return "连接已断开";
  if (!backend.healthy) return "设备服务不可用";
  const r = sheds.rear;
  if (r.recovery === "checking") return "正在检查设备";
  if (r.recovery === "blocked") return "养护暂停";
  if (r.running) {
    if (r.motionPhase === "dwell") return "到端间歇等待";
    if (r.motionPhase === "stopping") return "到端减速停车";
    return `${rearDirectionText.value}喷淋行走`;
  }
  if (backend.rearStopping) return "正在停机";
  if (r.fault === "sensor_loss") return "测点失联停机";
  if (r.fault) return "设备故障停机";
  return "待机";
});
const rearStatusBadge = computed<{ text: string; tone: string } | null>(() => {
  if (!backend.connected || !backend.healthy) return null;
  const r = sheds.rear;
  if (r.recovery) return { text: "已暂停", tone: "badge-stopping" };
  if (r.running) {
    if (r.motionPhase === "dwell") return { text: "等待中", tone: "badge-waiting" };
    if (r.motionPhase === "stopping") return { text: "减速停车", tone: "badge-stopping" };
    return { text: "行走中", tone: "" };
  }
  if (backend.rearStopping) return { text: "停机中", tone: "badge-stopping" };
  if (r.fault) return { text: "故障停机", tone: "badge-fault" };
  return { text: "已停机", tone: "badge-stopped" };
});
const rearElapsedSubtext = computed(() => {
  if (!backend.connected || !backend.healthy) return "等待服务恢复";
  const r = sheds.rear;
  if (r.running) {
    if (r.stageDuration > 0) {
      const remain = Math.max(0, r.stageDuration - r.elapsed);
      return `设定总长 ${duration(r.stageDuration)} · 剩余 ${duration(remain)}`;
    }
    return "正在累计养护时长";
  }
  if (r.lastTaskSummary) {
    const s = r.lastTaskSummary.status;
    return s === "completed" ? "上次已完成设定时长" : s === "faulted" ? "上次因异常中断停机" : "上次已手动结束停机";
  }
  return "当前未启动自动养生";
});
const rearActionCardTone = computed(() => {
  if (!backend.connected || !backend.healthy) return "";
  const r = sheds.rear;
  if (r.running) {
    if (r.motionPhase === "dwell") return "waiting";
    if (r.motionPhase === "stopping") return "stopping";
    return "active";
  }
  if (backend.rearStopping) return "stopping";
  if (r.fault) return "fault";
  return "";
});
const rearActionValue = computed(() => {
  if (!backend.connected || !backend.healthy) return "—";
  const r = sheds.rear;
  if (r.recovery === "checking") return "检查设备中";
  if (r.recovery === "blocked") return "暂停等待恢复";
  if (r.running) {
    if (r.motionPhase === "dwell") return "间歇等待停机";
    if (r.motionPhase === "stopping") return "到端减速停车";
    return `${rearDirectionText.value}行走喷淋`;
  }
  if (backend.rearStopping) return "正在停机关闭";
  if (r.fault) return "故障已停机";
  return "门架已停机";
});
const rearActionSubtext = computed(() => {
  if (!backend.connected || !backend.healthy) return "—";
  const r = sheds.rear;
  if (r.recovery) return "核对行程开关与执行器状态";
  if (r.running) {
    if (r.motionPhase === "dwell") return "门架停稳保位 · 喷淋暂关";
    if (r.motionPhase === "stopping") return "已触发行程开关 · 等待停稳";
    const freq = r.motionDetail?.frequency || r.taskRecipe?.motion?.frequency || Math.abs(Number(backend.outputs["rear.frequency1"] || 0));
    const limitName = rearDirectionText.value === "向前" ? "前行程开关" : "后行程开关";
    return freq ? `朝${limitName} · ${freq} Hz` : `朝${limitName}行走`;
  }
  if (backend.rearStopping) return "正在关闭变频器与喷淋电磁阀";
  if (r.fault) return r.faultMessage || "请检查行程开关与设备连接";
  return "待机可直接点按下方按钮操作";
});
const rearSubTimerLabel = computed(() => {
  const r = sheds.rear;
  if (backend.healthy && r.running) {
    if (r.motionPhase === "dwell") return "间歇等待剩余";
    if (r.motionPhase === "stopping") return "单程间歇等待";
    return "单程已走时长";
  }
  return "单程 / 等待计时";
});
const rearSubTimerValue = computed(() => {
  if (!backend.connected || !backend.healthy) return "—";
  const r = sheds.rear;
  if (!r.running || r.recovery) return "—";
  if (r.motionPhase === "dwell") return duration(Math.ceil(r.motionDetail?.dwell_remaining ?? 0));
  if (r.motionPhase === "stopping") return "等待停稳";
  return duration(r.motionDetail?.pass_elapsed ?? 0);
});
const rearSubTimerSubtext = computed(() => {
  if (!backend.connected || !backend.healthy) return "—";
  const r = sheds.rear;
  if (!r.running || r.recovery) return r.fault ? "消除异常后可重新启动" : "启动自动养生后实时计时";
  if (r.motionPhase === "dwell") {
    const totalDwell = r.motionDetail?.dwell_seconds ?? r.taskRecipe?.motion?.dwell_seconds ?? 0;
    return `单程间歇设定 ${duration(totalDwell)}`;
  }
  if (r.motionPhase === "stopping") return "变频器归零后开始间歇倒计时";
  const maxTravel = r.motionDetail?.max_travel_seconds ?? r.taskRecipe?.motion?.max_travel_seconds ?? 180;
  return `单程超时保护 ${duration(maxTravel)}`;
});
</script>

<template>
  <div class="screen-page realtime-view">
    <div class="screen-toolbar realtime-toolbar">
      <div class="subtabs shed-tabs" role="tablist" aria-label="养护棚">
        <button class="shed-hot" role="tab" :disabled="busy || assignmentBusy" :aria-selected="selectedShed === 'front'" :class="{selected:selectedShed === 'front'}" @click="selectedShed = 'front'">高温棚</button>
        <button class="shed-cool" role="tab" :disabled="busy || assignmentBusy" :aria-selected="selectedShed === 'rear'" :class="{selected:selectedShed === 'rear'}" @click="selectedShed = 'rear'">低温棚</button>
      </div>
    </div>
    <div class="realtime-overview">
      <section class="live-band" :aria-label="shed.name">
        <dl class="live-measurements">
          <div :class="{'metric-empty-box': displayValue(selectedShed, 'temperature', shed.temperature) === null}"><dt>平均温度 <span>°C</span></dt><dd class="temperature-value">{{ valueText(displayValue(selectedShed, 'temperature', shed.temperature)) }}</dd></div>
          <div :class="{'metric-empty-box': displayValue(selectedShed, 'humidity', shed.humidity) === null}"><dt>平均湿度 <span>%RH</span></dt><dd class="humidity-value">{{ valueText(displayValue(selectedShed, 'humidity', shed.humidity)) }}</dd></div>
          <div v-if="showFlowMetric" :class="{'metric-empty-box': flowValueText === '—'}"><dt>瞬时流量 <span>m³/h</span></dt><dd class="flow-value">{{ flowValueText }}</dd></div>
        </dl>
        <div v-if="selectedShed === 'front'" class="run-summary" role="status">
          <div class="run-heading"><strong>{{ !backend.connected ? '连接已断开' : !backend.healthy ? '设备服务不可用' : shed.recovery === 'checking' ? '正在检查设备' : shed.recovery === 'blocked' ? '养护暂停' : shed.stage }}</strong><span v-if="shed.running && !shed.recovery && backend.healthy" class="running-badge">运行中</span></div>
          <div v-if="shed.running && !shed.recovery && backend.healthy" class="run-timing">已运行 <b>{{ duration(shed.elapsed) }}</b></div>
        </div>
        <div v-else class="run-summary rear-run-summary" role="status">
          <div class="run-heading">
            <strong>{{ rearStatusTitle }}</strong>
            <span v-if="rearStatusBadge" class="running-badge" :class="rearStatusBadge.tone">{{ rearStatusBadge.text }}</span>
          </div>
          <div v-if="backend.connected && backend.healthy" class="run-timing">
            <template v-if="shed.running">已运行 <b>{{ duration(shed.elapsed) }}</b><span v-if="shed.stageDuration > 0"> / {{ duration(shed.stageDuration) }}</span></template>
            <template v-else-if="shed.lastTaskSummary">上次运行 <b>{{ duration(shed.lastTaskSummary.elapsed) }}</b></template>
            <template v-else>已运行 <b>00:00:00</b></template>
          </div>
        </div>
        <ol v-if="selectedShed === 'front'" class="phase-track" aria-label="养护阶段">
          <li v-for="(name, i) in phaseNames" :key="name" :class="{current: backend.healthy && shed.running && shed.stageIndex === i, completed: backend.healthy && shed.running && shed.stageIndex > i}" :aria-current="backend.healthy && shed.running && shed.stageIndex === i ? 'step' : undefined">
            <span class="phase-marker">{{ i + 1 }}</span><span>{{ name }}</span><small v-if="backend.healthy && shed.running && shed.stageIndex === i">{{ shed.recovery ? '已暂停' : '进行中' }}</small><small v-else-if="backend.healthy && shed.running && shed.stageIndex > i">已完成</small>
          </li>
        </ol>
        <div v-else class="rear-run-track" aria-label="低温棚运行状态">
          <div class="rear-track-card" :class="{ active: backend.healthy && shed.running }">
            <span class="rear-track-label">{{ shed.running || !shed.lastTaskSummary ? '已运行时长' : '上次已运行' }}</span>
            <strong class="rear-track-value">{{ backend.connected && backend.healthy ? duration(shed.running ? shed.elapsed : (shed.lastTaskSummary?.elapsed ?? 0)) : '—' }}</strong>
            <small>{{ rearElapsedSubtext }}</small>
          </div>
          <div class="rear-track-card" :class="rearActionCardTone">
            <span class="rear-track-label">当前运行状态</span>
            <strong class="rear-track-value">{{ rearActionValue }}</strong>
            <small :title="rearActionSubtext">{{ rearActionSubtext }}</small>
          </div>
          <div class="rear-track-card" :class="{ waiting: backend.healthy && shed.running && shed.motionPhase === 'dwell' }">
            <span class="rear-track-label">{{ rearSubTimerLabel }}</span>
            <strong class="rear-track-value">{{ rearSubTimerValue }}</strong>
            <small>{{ rearSubTimerSubtext }}</small>
          </div>
        </div>
      </section>
      <div class="assignment-panel">
        <label class="assignment-field beam-assignment"><span>绑定梁片</span>
          <select v-model="beamDraft" aria-label="养护梁片（可选）" :disabled="assignmentUnavailable" :aria-readonly="shed.running || undefined" :aria-describedby="shed.running ? 'assignment-running' : undefined" @change="chooseBeam">
            <option value="" :disabled="shed.running && !!shed.beam">—</option><option v-if="beamDraft && !beams.some(b => b.id === beamDraft)" :value="beamDraft" disabled>原关联梁片 · {{ beamDraft }}</option>
            <option v-for="beam in beams" :key="beam.id" :value="beam.id" :disabled="shed.running ? beam.id !== shed.beam : !!beamSelectionError(selectedShed, beam.id)">{{ beam.name }} · {{ beam.id }}</option>
          </select>
        </label>
        <label class="assignment-field trolley-assignment"><span>台车编号</span>
          <select v-model="trolleyDraft" aria-label="台车编号" :disabled="assignmentUnavailable" :aria-readonly="shed.running || undefined" :aria-describedby="shed.running ? 'assignment-running' : undefined" @change="chooseTrolley">
            <option value="" :disabled="shed.running && shed.trolley !== null">—</option><option v-for="number in 8" :key="number" :value="number" :disabled="shed.running && number !== shed.trolley">{{ number }}号台车</option>
          </select>
        </label>
        <p v-if="shed.running" id="assignment-running" class="assignment-hint">停止养护后可更改</p>
        <div class="cycle-actions">
          <FrontRecipeSettings v-if="selectedShed === 'front'" />
          <RearSpraySettings v-else />
          <button v-if="shed.recovery === 'blocked'" type="button" class="cycle-start cycle-button" :disabled="resumeDisabled" @click="executeCycleAction({kind:'resume',shedId:selectedShed})">继续养护</button>
          <button v-if="shed.running" type="button" class="danger cycle-button" :disabled="!backend.connected || !backend.healthy || busy" @click="executeCycleAction({kind:'stop',shedId:selectedShed})">结束养生</button>
          <button v-else type="button" class="cycle-start cycle-button" :disabled="startDisabled" @click="requestStart">开始养生</button>
        </div>
      </div>
      <section class="operation-panel" :aria-label="`${shed.name}控制`">
        <template v-if="selectedShed === 'front'">
          <div class="device-panel-heading"><h2>养护循环</h2></div>
          <FrontDeviceControls />
        </template>
        <RearSprayPanel v-else />
        <p v-if="operationHint" class="operation-status" role="status">{{ operationHint }}</p>
      </section>
    </div>
    <TouchDialog v-if="faultDetails" title-id="start-fault-title" aria-describedby="start-fault-copy" @close="faultDetails = null">
      <section class="modal cycle-confirm-modal">
        <div class="section-heading"><h2 id="start-fault-title">设备故障，请检修</h2></div>
        <p id="start-fault-copy" class="dialog-copy">检修后再开始养生。</p>
        <p v-if="faultDetails.length" class="dialog-copy">{{ faultDetails.join('、') }}</p>
        <div class="dialog-actions"><button type="button" class="primary" @click="faultDetails = null">知道了</button></div>
      </section>
    </TouchDialog>
    <TouchDialog v-if="pending" title-id="operation-confirm-title" @close="pending = null">
      <section class="modal cycle-confirm-modal">
        <div class="section-heading"><h2 id="operation-confirm-title">{{ pending.kind === 'start' ? '开始养生' : '结束养生' }}</h2><button class="icon-button" aria-label="关闭" @click="pending = null"><AppIcon name="close" /></button></div>
        <p class="dialog-copy">{{ sheds[pending.shedId].name }} · {{ beams.find(b => b.id === beamDraft)?.name || beamDraft || '—' }} · {{ sheds[pending.shedId].trolley ? `${sheds[pending.shedId].trolley}号台车` : '—' }}</p>
        <div v-if="pending.kind === 'start' && pending.shedId === 'front'" class="start-recipe-summary">
          <div v-for="(phase, i) in autoRecipe" :key="i"><span>{{ phaseNames[i] }}</span><b>{{ phase.hours }} 小时</b></div>
          <div><span>最高目标温度</span><b>{{ maximumTemperature }} °C</b></div><div><span>目标降温温度</span><b>{{ coolingTarget.temperature }} °C</b></div><div><span>目标湿度</span><b>{{ humidityLimits.lower }} %RH</b></div>
        </div>
        <div v-else-if="pending.kind === 'start'" class="start-recipe-summary">
          <div v-for="item in rearStartSummary(backend.rearInstrumentsInstalled)" :key="item.label"><span>{{ item.label }}</span><b>{{ item.value }}</b></div>
        </div>
        <p v-else class="dialog-copy">确认结束当前养生？</p>
        <div v-if="pending.kind === 'start' && pending.shedId === 'rear'" class="rear-start-direction-box" role="group" aria-label="启动行进方向确认">
          <div class="rear-start-direction-head">
            <span>初始行进方向</span>
            <span class="rear-start-position-badge" :class="`is-${rearStartContext.positionTone}`">{{ rearStartContext.positionLabel }}</span>
          </div>
          <div class="rear-start-direction-buttons">
            <button type="button"
              :class="rearStartDirection === 'forward' ? 'primary' : 'secondary'"
              :aria-pressed="rearStartDirection === 'forward'"
              :disabled="busy || rearStartContext.lockedDirection === 'backward'"
              @click="rearStartDirection = 'forward'">向前（朝前行程）</button>
            <button type="button"
              :class="rearStartDirection === 'backward' ? 'primary' : 'secondary'"
              :aria-pressed="rearStartDirection === 'backward'"
              :disabled="busy || rearStartContext.lockedDirection === 'forward'"
              @click="rearStartDirection = 'backward'">向后（朝后行程）</button>
          </div>
          <p class="rear-start-direction-hint" :class="{ 'is-warning': !!rearStartOverrideWarning }">
            {{ rearStartOverrideWarning || (rearStartDirection !== rearStartContext.defaultDirection ? `已手动改向：启动后将${rearStartDirection === 'forward' ? '向前（朝前行程开关）' : '向后（朝后行程开关）'}` : rearStartContext.sourceHint) }}
          </p>
        </div>
        <div class="dialog-actions"><button class="secondary" @click="pending = null">取消</button><button :class="pending.kind === 'stop' ? 'danger' : 'primary'" :disabled="busy || !backend.healthy || (pending.kind === 'start' && !!controlBlockReason)" @click="executeCycleAction(pending)">{{ pending.kind === 'start' ? '确认启动' : '确认停止' }}</button></div>
      </section>
    </TouchDialog>
  </div>
</template>
