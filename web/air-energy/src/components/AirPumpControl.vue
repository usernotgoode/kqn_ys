<script setup lang="ts">
import { computed, ref } from "vue";
import { api, backend, isDeviceConnected, messageOf, refreshStatus } from "../console/backend";
import { outputFeedback } from "../console/airControls";

const props = defineProps<{
  tankId: 1 | 3;
  output: { id: string; name: string; label: string };
  tank1Level: number | null;
  tank1LowLevel: number;
}>();

const busy = ref(false), error = ref("");
const connected = computed(() => isDeviceConnected(props.output.id));
const feedback = computed(() => outputFeedback(props.output.id));
const switchOn = computed(() => feedback.value === "开");

const interlockState = computed<"ok" | "low" | "unknown">(() => {
  if (props.tank1Level === null) return "unknown";
  return props.tank1Level < props.tank1LowLevel ? "low" : "ok";
});

const interlockText = computed(() => {
  if (interlockState.value === "low") return "1号低水位禁开";
  if (interlockState.value === "unknown") return "手动 · 1号液位未就绪";
  return "手动 · 1号液位正常";
});

const switchDisabled = computed(() => {
  if (busy.value || !backend.healthy || !backend.connected || !backend.unlocked) return true;
  if (!backend.writableOutputs.includes(props.output.id)) return true;
  if (!switchOn.value && interlockState.value !== "ok") return true;
  return false;
});

async function toggle() {
  if (switchDisabled.value) return;
  busy.value = true;
  error.value = "";
  const id = crypto.randomUUID();
  try {
    let result = await api(`control`, "POST", {
      id,
      tank_id: props.tankId,
      role: "device",
      enabled: !switchOn.value,
    });
    const deadline = Date.now() + 16000;
    while (["accepted", "executing", "executed"].includes(result.status) && Date.now() < deadline && backend.unlocked) {
      await new Promise(resolve => setTimeout(resolve, 350));
      result = await api(`control/${id}`);
    }
    if (result.status !== "feedback_confirmed") {
      error.value = ["accepted", "executing", "executed"].includes(result.status)
        ? "设备反馈尚未确认，请查看实际反馈"
        : result.message || "设备操作未完成";
    }
    await refreshStatus();
  } catch (e) {
    error.value = messageOf(e);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div class="air-control-row" :class="{ 'air-row-locked': interlockState === 'low' }" :aria-busy="busy">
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
      <span class="air-mode-note" :data-state="interlockState">{{ interlockText }}</span>
    </div>
    <div class="air-action-cell">
      <button
        type="button"
        class="switch"
        role="switch"
        :class="{ on: switchOn }"
        :aria-checked="switchOn"
        :aria-label="`${output.name}手动开关`"
        :disabled="switchDisabled"
        @click="toggle"
      ><i /></button>
      <span v-if="error" class="form-error air-inline-error" role="alert">{{ error }}</span>
    </div>
  </div>
</template>
