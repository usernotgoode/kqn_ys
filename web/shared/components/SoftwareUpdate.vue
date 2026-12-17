<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import AppIcon from "./AppIcon.vue";
import type { UpdateState, UpdateClient } from "../logic/softwareUpdate";
const props = defineProps<{ client: UpdateClient; unlocked: boolean; version: string; installReason: string }>();

const state = ref<UpdateState | null>(null), error = ref(""), networkError = ref(""), sending = ref(false);
const checkId = ref("");
const emit = defineEmits<{ changed: [checkedAt: string]; confirmed: [] }>();
let waitingSince = 0;
let timer: ReturnType<typeof setTimeout> | undefined, stopped = false;
const matchesCheck = computed(() => !!checkId.value && state.value?.operation === "check" && state.value.request_id === checkId.value);
const busy = computed(() => sending.value || (!!checkId.value && !matchesCheck.value)
  || !!state.value?.busy || (!!state.value?.updating && !state.value.recovery_required));
const blocked = computed(() => state.value?.recovery_required
  ? "更新尚未完成，请联系维护人员处理。" : props.installReason || state.value?.install_blocked_reason || "");
const completedCheck = computed(() => matchesCheck.value && state.value?.available && !busy.value
  && !state.value.recovery_required && !networkError.value);
const current = computed(() => completedCheck.value && state.value?.phase === "current");
const candidate = computed(() => completedCheck.value && state.value?.phase === "available" ? state.value.candidate : null);
const title = computed(() => {
  if (!state.value) return "正在连接更新服务…";
  if (!state.value.available) return "更新服务未连接";
  if (busy.value) return state.value.updating ? "正在更新软件" : "正在检查更新";
  if (current.value) return "当前已是最新版本";
  if (candidate.value) return "发现新版本";
  return state.value.phase === "failed" ? "更新未完成" : "检查软件更新";
});
async function refresh() {
  try {
    const result = await props.client.read();
    if (stopped) return;
    state.value = result;
    networkError.value = "";
    if (!checkId.value && result.available && result.busy && result.operation === "check" && result.request_id) {
      checkId.value = result.request_id;
      waitingSince = Date.now();
    }
    if (checkId.value && !matchesCheck.value && (!result.available || Date.now() - waitingSince >= 65000)) {
      checkId.value = "";
      error.value = "未收到本次检查结果，请重新检查。";
    }
    if (result.checked_at) emit("changed", result.checked_at);
    if (result.available && result.operation === "install" && result.request_id && result.busy) {
      props.client.handoffUpdate(result.request_id, result.target_version || "");
      return;
    }
  } catch {
    if (!stopped) networkError.value = "无法读取更新状态，请稍后重新打开。";
  }
  if (!stopped && !current.value) timer = setTimeout(refresh, 1500);
}
async function submit(action: "check" | "install") {
  if (busy.value || !props.unlocked || !state.value?.available || state.value.recovery_required || networkError.value) return;
  const release = candidate.value;
  if (action === "install" && (!release || blocked.value)) return;
  sending.value = true; error.value = "";
  try {
    const payload = action === "install" ? { action, release_id: release?.release_id } : { action };
    const response = await props.client.submit(payload);
    if (action === "install") {
      props.client.handoffUpdate(response.request_id, release!.version);
      return;
    }
    if (stopped) return;
    waitingSince = Date.now();
    checkId.value = response.request_id;
  } catch (e) { error.value = props.client.messageOf(e);
  } finally { sending.value = false; }
}
onMounted(() => { void refresh().then(() => {
  if (!stopped && state.value?.available && !busy.value && !state.value.recovery_required
    && (state.value.phase !== "failed" || state.value.operation === "check") && props.unlocked) void submit("check");
}); });
onBeforeUnmount(() => { stopped = true; clearTimeout(timer); });
</script>

<template>
  <div class="update-state" role="status" aria-live="polite" :aria-busy="busy">
    <AppIcon name="refresh" />
    <h3>{{ title }}</h3>
    <p>当前版本 {{ state?.version || props.version }}</p>
    <p v-if="candidate">可用版本 {{ candidate.version }}</p>
    <p v-if="state && (!state.available || state.recovery_required || state.phase === 'failed' || (matchesCheck && state.busy))">{{ state.message }}</p>
    <p v-if="!busy && candidate">更新会短暂停止采集。请保持供电，完成后服务将自动重启并刷新界面。</p>
  </div>
  <p v-if="error" role="alert" class="error-text">{{ error }}</p>
  <p v-if="networkError" role="status" class="error-text">{{ networkError }}</p>
  <p v-if="(candidate || state?.recovery_required) && blocked" class="error-text">{{ blocked }}</p>
  <button v-if="current" type="button" class="primary full" @click="emit('confirmed')">确定</button>
  <button v-else-if="candidate" class="primary full" :disabled="busy || !!blocked || !!networkError || !state?.available || !props.unlocked" @click="submit('install')">
    {{ busy ? "请等待更新结果…" : `自动更新至 ${candidate.version}` }}
  </button>
  <button v-else class="primary full" :disabled="busy || !!networkError || !state?.available || state?.recovery_required || !props.unlocked" @click="submit('check')">
    {{ busy ? "请等待更新结果…" : "检查更新" }}
  </button>
</template>
