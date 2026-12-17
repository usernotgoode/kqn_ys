<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from "vue";

const categories = [
  ["", "全部"], ["communication", "设备通信"], ["control", "控制操作"],
  ["update", "软件更新"], ["alarm", "运行报警"],
] as const;
interface LogRow { at: string; category: string; subject: string; message: string; error: boolean }
const props = defineProps<{
  load: (path: string) => Promise<{ items: LogRow[]; warning?: string }>;
  messageOf: (reason: unknown) => string;
  version: string;
}>();
const category = ref("");
const rows = ref<LogRow[]>([]);
const busy = ref(false);
const problem = ref("");
const clock = new Intl.DateTimeFormat("zh-CN", { timeZone: "Asia/Shanghai", year: "numeric", month: "2-digit",
  day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
let generation = 0;
let autoTimer: ReturnType<typeof setInterval> | undefined;
async function refresh(silent = false) {
  if (silent && busy.value) return;
  const current = ++generation;
  if (!silent) {
    busy.value = true;
    problem.value = "";
    rows.value = [];
  }
  try {
    const result = await props.load("logs?category=" + category.value);
    if (generation === current) {
      rows.value = result.items;
      problem.value = result.warning || "";
    }
  } catch (e) {
    if (generation === current && !silent) problem.value = props.messageOf(e);
  } finally {
    if (generation === current && !silent) busy.value = false;
  }
}
watch(category, () => { void refresh(false); });
onMounted(() => {
  void refresh(false);
  if (typeof window !== "undefined") {
    autoTimer = setInterval(() => {
      if (typeof document === "undefined" || !document.hidden) void refresh(true);
    }, 2000);
  }
});
onBeforeUnmount(() => { if (autoTimer !== undefined) clearInterval(autoTimer); });
</script>
<template>
  <section class="form-surface system-logs" aria-label="运行日志">
    <div class="logs-heading"><h2>运行日志</h2><span>软件版本 {{ version }}</span></div>
    <div class="logs-tools">
      <label>日志分类 <select v-model="category" aria-label="日志分类" data-touch-native>
        <option v-for="[id, name] in categories" :key="id" :value="id">{{ name }}</option>
      </select></label>
      <button type="button" class="secondary" :disabled="busy" @click="() => refresh(false)">刷新日志</button>
    </div>
    <p v-if="problem" role="alert" class="logs-error">{{ problem }}</p>
    <p v-if="busy" role="status">正在读取日志…</p>
    <p v-else-if="!rows.length && !problem">暂无日志记录</p>
    <template v-if="rows.length">
      <p class="logs-count">最近 {{ rows.length }} 条</p>
      <article v-for="(row, index) in rows" :key="index" class="log-row">
        <div class="log-meta"><time :datetime="row.at">{{ clock.format(new Date(row.at)) }}</time>
          <span>{{ categories.find(([id]) => id === row.category)?.[1] }}</span>
          <strong v-if="row.error" class="logs-error">异常</strong>
        </div>
        <strong>{{ row.subject }}</strong><p>{{ row.message }}</p>
      </article>
    </template>
  </section>
</template>
<style scoped>
.logs-heading,.logs-tools,.log-meta { display:flex; align-items:center; flex-wrap:wrap; gap:12px; }
.logs-heading,.logs-tools { justify-content:space-between; margin-bottom:16px; }
.logs-tools label { display:inline-flex; align-items:center; gap:10px; font-size:14px; font-weight:600; color:var(--navy); white-space:nowrap; }
.logs-tools select { width:auto; min-width:168px; min-height:46px; height:46px; }
.logs-tools button { min-height:46px; padding-inline:16px; }
.logs-heading span,.logs-count,.log-meta { color:var(--muted,#526477); font-size:14px; }
.log-row { border-top:1px solid var(--line,#d8e0e8); padding:12px 0; overflow-wrap:anywhere; }
.log-meta { margin-bottom:5px; font-variant-numeric:tabular-nums; }
.log-meta span { padding:2px 8px; border-radius:999px; background:#eff4fb; color:#3d5470; font-size:12px; font-weight:600; }
.log-row p { margin:4px 0 0; color:#33475f; }
.logs-error { color:var(--danger,#a32b24); }
</style>
