<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { installResult, installStep, installSteps, type InstallRequest, type UpdateState, type UpdateClient } from "../logic/softwareUpdate";

const props = defineProps<{ request: InstallRequest; client: UpdateClient }>();
const state = ref<UpdateState | null>(null);
const lastStep = ref<number>();
const disconnected = ref(false), longWait = ref(false);
const result = computed(() => state.value ? installResult(props.request, state.value) : "waiting");
const title = computed(() => {
  if (result.value === "succeeded") return `已更新至 ${state.value?.installed_version}`;
  if (result.value === "failed") return "更新未完成";
  return props.request.version ? `正在更新至 ${props.request.version}` : "正在更新软件";
});
const detail = computed(() => {
  if (result.value === "succeeded") return state.value?.rebooted_after_install ? "正在刷新进入新版本…" : "请手动重启控制屏";
  if (result.value === "failed") return "请联系维护人员";
  if (longWait.value) return "暂时无法确认安装结果，请保持供电并联系维护人员。";
  if (disconnected.value) return "正在重新连接更新服务，请保持供电。";
  return "请保持供电，等待安装完成。";
});
let timer: ReturnType<typeof setTimeout> | undefined, stopped = false;
let lastContact = Date.now();
function reopen() {
  props.client.forgetInstall();
  window.location.reload();
}
async function poll() {
  try {
    const next = await props.client.read();
    if (stopped) return;
    state.value = next;
    const matched = next.available && next.request_id === props.request.requestId && next.operation === "install";
    disconnected.value = !next.available;
    // 已有另一笔检查结果，且没有待执行的安装，旧会话应退出安装页。
    if (next.available && next.operation === "check" && next.request_id && next.request_id !== props.request.requestId
      && ["current", "available", "failed"].includes(next.phase) && !next.busy && !next.updating && !next.recovery_required) {
      reopen();
      return;
    }
    if (matched) {
      lastContact = Date.now();
      const step = installStep(next.phase);
      if (step !== undefined) lastStep.value = step;
      if (result.value === "succeeded") {
        if (next.rebooted_after_install) reopen();
        else await props.client.lockAfterInstall();
        return;
      }
    }
  } catch { if (!stopped) disconnected.value = true; }
  longWait.value = Date.now() - lastContact > 90_000;
  if (!stopped && result.value === "waiting") timer = setTimeout(poll, 1500);
}
onMounted(() => { void poll(); });
onBeforeUnmount(() => { stopped = true; clearTimeout(timer); });
</script>

<template>
  <main class="update-handoff">
    <div role="status" aria-live="polite">
      <h1>{{ title }}</h1>
      <template v-if="result === 'waiting' && lastStep !== undefined">
        <p class="stage">{{ disconnected ? "上次收到的进度" : "当前进度" }} · {{ lastStep + 1 }} / {{ installSteps.length }}</p>
        <p>{{ installSteps[lastStep] }}</p>
        <ol aria-hidden="true"><li v-for="(step, index) in installSteps" :key="step" :class="{ reached: index <= lastStep }"></li></ol>
      </template>
      <p class="instruction">{{ detail }}</p>
      <p v-if="result === 'failed' && state?.message">{{ state.message }}</p>
    </div>
    <button v-if="result === 'failed'" class="secondary" @click="reopen">返回控制台</button>
  </main>
</template>

<style scoped>
.update-handoff { min-height: 100dvh; box-sizing: border-box; padding: 32px; display: grid; place-content: center; justify-items: center; gap: 24px; text-align: center; background: #fff; }
.update-handoff h1 { margin: 0 0 20px; font-size: 38px; color: var(--navy); }
.update-handoff p { margin: 6px 0; font-size: 22px; line-height: 1.6; }
.update-handoff .instruction { font-size: 28px; font-weight: 650; }
.update-handoff .stage { font-size: 18px; }
.update-handoff ol { display: flex; gap: 6px; max-width: 360px; list-style: none; margin: 12px auto 24px; padding: 0; }
.update-handoff li { flex: 1; height: 8px; border-radius: 4px; background: #d9dfe4; }
.update-handoff li.reached { background: var(--blue, #14629d); }
.update-handoff button { min-height: 56px; min-width: 210px; }
</style>
