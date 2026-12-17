<script setup lang="ts">
import { onMounted, ref } from "vue";
import TouchDialog from "@ihmeng/touch-ui/components/TouchDialog.vue";
import { commandId } from "../api";
import { api, backend, messageOf, refreshBeams } from "../console/backend";
import { notify } from "../console/state";

interface RunResult { id: string; status: "succeeded" | "failed"; message: string; finished_at: string }
interface DataScript { id: string; name: string; version: string; description: string; confirmation: string; count: number; last_run: RunResult | null }
const scripts = ref<DataScript[]>([]);
const loading = ref(true), running = ref(false), error = ref("");
const selected = ref<DataScript | null>(null);
const pending = ref<{ script: string; version: string; id: string } | null>(null);

async function load() {
  loading.value = true;
  try {
    const data = await api<{ scripts: DataScript[]; beam_count: number }>("maintenance-scripts");
    scripts.value = data.scripts;
    // 响应丢失时通过已落盘记录恢复结果；未知结果的重试继续使用同一请求编号。
    if (pending.value) {
      const item = data.scripts.find(s => s.id === pending.value?.script);
      if (item?.last_run?.id === pending.value.id) { pending.value = null; return item.last_run; }
    }
  } finally { loading.value = false; }
}
async function reload() {
  error.value = "";
  try { await load(); } catch (e) { error.value = messageOf(e); }
}
function choose(script: DataScript) { selected.value = script; error.value = ""; }
function close() { if (!running.value) selected.value = null; }
async function run() {
  const script = selected.value;
  if (!script || running.value) return;
  if (!pending.value || pending.value.script !== script.id || pending.value.version !== script.version) {
    pending.value = { script: script.id, version: script.version, id: commandId() };
  }
  running.value = true; error.value = "";
  try {
    const result = await api<RunResult>(`maintenance-scripts/${script.id}/run`, "POST", {
      version: script.version, request_id: pending.value.id,
    });
    pending.value = null; selected.value = null;
    notify(result.message);
    await refreshBeams();
  } catch (e) { error.value = messageOf(e); }
  finally {
    try {
      const recovered = await load();
      if (recovered?.status === "succeeded") {
        error.value = ""; selected.value = null; notify(recovered.message); await refreshBeams();
      } else if (recovered) { error.value = recovered.message; }
    } catch { error.value ||= "无法读取执行结果，请恢复连接后重新载入。"; }
    running.value = false;
  }
}
onMounted(reload);
</script>

<template>
  <section class="form-surface maintenance-settings" aria-label="脚本">
    <div class="section-heading"><h2>脚本</h2></div>
    <p v-if="loading && !scripts.length" class="subtle">正在读取脚本…</p>
    <div v-for="script in scripts" :key="script.id" class="maintenance-item">
      <div class="maintenance-description">
        <h3>{{ script.name }}</h3>
        <p v-if="script.last_run" class="run-result" :class="{ 'error-text': script.last_run.status === 'failed' }">
          {{ new Date(script.last_run.finished_at).toLocaleString("zh-CN", { hour12: false }) }} · {{ script.last_run.status === "succeeded" ? "执行成功" : "执行失败" }}
        </p>
        <p v-else class="subtle">尚未执行</p>
      </div>
      <button type="button" class="secondary" :disabled="loading || running || !backend.connected || backend.updating"  :aria-label="`执行${script.name}`" @click="choose(script)">执行</button>
    </div>
    <p v-if="backend.updating" class="subtle">软件更新中，暂不能执行脚本。</p>
    <div v-if="error && !selected" class="maintenance-error"><p class="error-text" role="alert">{{ error }}</p><button class="secondary" :disabled="loading || running" @click="reload">重新载入</button></div>
    <TouchDialog v-if="selected" title-id="maintenance-title" @close="close">
      <section class="modal maintenance-dialog" :aria-busy="running">
        <h2 id="maintenance-title">{{ selected.name }}</h2>
        <p>{{ selected.confirmation }}</p>
        <p v-if="error" class="error-text" role="alert">{{ error }}</p>
        <div class="dialog-actions"><button class="secondary" :disabled="running" @click="close">取消</button><button class="primary" :disabled="running || loading || !backend.connected || backend.updating" @click="run">{{ running ? "正在执行…" : "确认执行" }}</button></div>
      </section>
    </TouchDialog>
  </section>
</template>

<style scoped>
.maintenance-settings { display: flex; flex-direction: column; gap: 16px; }
.maintenance-settings h2 { font-size: 18px; }
.maintenance-item { display: flex; align-items: center; justify-content: space-between; gap: 20px; }
.maintenance-item + .maintenance-item { padding-top: 16px; border-top: 1px solid var(--line); }
.maintenance-description { min-width: 0; display: flex; flex-direction: column; gap: 6px; }
.maintenance-description h3 { font-size: 16px; }
.maintenance-description p { line-height: 1.5; }
.maintenance-item > button { flex: 0 0 auto; min-height: 48px; }
.run-result { font-size: 14px; color: var(--blue-ink); }
.maintenance-error { display: flex; align-items: center; gap: 16px; }
.maintenance-dialog { display: flex; flex-direction: column; gap: 16px; }
.maintenance-dialog p { line-height: 1.6; overflow-wrap: anywhere; }
@media (max-width: 560px) { .maintenance-item { align-items: stretch; flex-direction: column; gap: 12px; } }
</style>
