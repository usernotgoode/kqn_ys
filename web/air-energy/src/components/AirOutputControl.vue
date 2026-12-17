<script setup lang="ts">
import { computed, ref } from "vue";
import { api, backend, isDeviceConnected, messageOf, refreshStatus } from "../console/backend";
import { controlDrafts, outputFeedback } from "../console/airControls";
import { applyTankSettings, outputLocation, tankSettings, type TankSettings } from "../console/tankState";

const props = defineProps<{ output: { id: string; name: string; label: string } }>();
const draft = computed(() => controlDrafts[props.output.id]!);
const busy = ref(false), error = ref("");
const connected = computed(() => isDeviceConnected(props.output.id));
const disabled = computed(() => busy.value || !backend.healthy || !backend.connected || !backend.unlocked);
const feedback = computed(() => outputFeedback(props.output.id));
const switchOn = computed(() => feedback.value === "开");

async function changeMode(event: Event) {
  const element = event.target as HTMLSelectElement;
  const location = outputLocation(props.output.id);
  const settings = location && tankSettings[location.tank];
  if (!settings || !location || disabled.value) { element.value = draft.value.mode; return; }
  busy.value = true; error.value = "";
  try {
    const row = await api<TankSettings>(`tanks/${location.tank}/mode`, "POST", { role: location.role, mode: element.value, revision: settings.revision });
    applyTankSettings(row);
  } catch (e) { error.value = messageOf(e); void refreshStatus().catch(() => {}); }
  finally { busy.value = false; element.value = draft.value.mode; }
}

async function toggle() {
  const location = outputLocation(props.output.id);
  if (!location || disabled.value || draft.value.mode !== "manual") return;
  busy.value = true; error.value = "";
  const id = crypto.randomUUID();
  try {
    let result = await api(`control`, "POST", { id, tank_id: location.tank, role: location.role, enabled: !switchOn.value });
    const deadline = Date.now() + 16000;
    while (["accepted", "executing", "executed"].includes(result.status) && Date.now() < deadline && backend.unlocked) {
      await new Promise(resolve => setTimeout(resolve, 350));
      result = await api(`control/${id}`);
    }
    if (result.status !== "feedback_confirmed") error.value = ["accepted", "executing", "executed"].includes(result.status)
      ? "设备反馈尚未确认，请查看实际反馈" : result.message || "设备操作未完成";
    await refreshStatus();
  } catch (e) { error.value = messageOf(e); }
  finally { busy.value = false; }
}
</script>

<template>
  <div class="air-control-row" :aria-busy="busy">
    <strong class="air-control-name">{{ output.label }}</strong>
    <div>
      <span class="connection" :class="{ offline: !connected }">{{ connected ? "连通" : "未连通" }}</span>
    </div>
    <span
      class="air-feedback-text"
      :data-on="feedback === '开' ? 'true' : feedback === '关' ? 'false' : 'unknown'"
      :aria-label="`${output.name}实际反馈`"
    >{{ feedback }}</span>
    <div>
      <select class="air-mode-select" :value="draft.mode" :disabled="disabled" :aria-label="`${output.name}控制方式`" @change="changeMode">
        <option value="auto">自动</option>
        <option value="manual">手动</option>
      </select>
    </div>
    <div class="air-action-cell">
      <button
        type="button"
        class="switch"
        role="switch"
        :class="{ on: switchOn }"
        :aria-checked="switchOn"
        :aria-label="`${output.name}手动开关`"
        :disabled="disabled || draft.mode !== 'manual' || !backend.writableOutputs.includes(output.id)"
        @click="toggle"
      ><i /></button>
      <span v-if="error" class="form-error air-inline-error" role="alert">{{ error }}</span>
    </div>
  </div>
</template>
