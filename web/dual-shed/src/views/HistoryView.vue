<script setup lang="ts">
import { computed, ref, onMounted } from "vue";
import { localDate } from "../console/state";
import { shedSensorHistory, sampleMetric } from "../console/telemetry";
import HistoryPlot from "../components/HistoryPlot.vue";
import { fetchSampleResult, fetchSamplePage, type Sample, type HistoryColumn } from "../console/backend";
import { RETIRED_REAR_LIMIT_IDS } from "../console/rearSpray";

const fetched = ref<Sample[]>([]), columns = ref<HistoryColumn[]>([]);
const busy = ref(false), error = ref(""), loadFailed = ref(false);
const view = ref<"table" | "chart">("chart"), selectedShed = ref<"front" | "rear">("front");
const now = Date.now(), start = ref(localDate(now - 86400000)), end = ref(localDate(now));
const pageSize = 7, page = ref(1), pages = ref(1), total = ref(0), jumpPage = ref(1);
const range = ref<[number, number]>([now - 86400000, now]);
let snapshotId: number | undefined;
const chartRows = computed(() => shedSensorHistory(selectedShed.value, fetched.value));
function groupName(c: HistoryColumn) {
  if (c.kind === "temperature") return c.shed === "front" ? "高温棚 · 温湿度" : "低温棚 · 温湿度";
  if (c.kind === "valve" || c.kind === "flow") return c.shed === "rear" ? "低温棚 · 阀门 / 流量" : "高温棚 · 阀门 / 流量";
  if (c.kind === "switch") return "行程反馈";
  if (c.kind === "vfd") return "变频反馈";
  return "执行器反馈";
}
const groups = computed(() => {
  const result: { name: string; count: number }[] = [];
  for (const column of columns.value) {
    const name = groupName(column), last = result.at(-1);
    if (last?.name === name) last.count++; else result.push({ name, count: 1 });
  }
  return result;
});
function columnName(column: HistoryColumn) {
  return column.name
    .replace("温湿度传感器", "")
    .replace("电动球阀", "球阀")
    .replace("流量计", "流量")
    .replace("喷淋电磁阀", "喷淋阀")
    .replace("超声波雾化器", "雾化器")
    .replace("行程开关", "行程");
}
function value(row: Sample, column: HistoryColumn, key: string) {
  const v = sampleMetric(row, column.id, key);
  if (v === null) return "—";
  if (typeof v === "boolean") return column.kind === "switch" ? (v ? "有车" : "无车") : (v ? "开" : "关");
  return v.toFixed(column.kind === "flow" ? 2 : 1);
}
function quality(row: Sample, column: HistoryColumn) {
  const reading = row.telemetry?.devices[column.id] || row.devices[column.id];
  if (!reading) return "无反馈";
  if (reading.stale) return "数据过期";
  return ({ good: "有效采样", simulated: "—", disabled: "未接入", offline: "离线", unavailable: "无反馈" } as Record<string, string>)[reading.quality] || "无反馈";
}
async function load(targetPage = 1) {
  if (busy.value) return;
  busy.value = true; error.value = ""; loadFailed.value = false;
  try {
    if (view.value === "table") {
      const result = await fetchSamplePage(...range.value, targetPage, pageSize, snapshotId);
      fetched.value = result.items; columns.value = result.columns.filter(c => !RETIRED_REAR_LIMIT_IDS.has(c.id));
      page.value = result.page; pages.value = result.pages; total.value = result.total;
      snapshotId = result.snapshot_id; jumpPage.value = result.page;
    } else {
      const result = await fetchSampleResult(...range.value, "chart");
      fetched.value = result.items;
    }
  } catch {
    error.value = "采样记录查询失败，请检查服务连接后重试"; fetched.value = []; loadFailed.value = true;
    total.value = 0; page.value = pages.value = jumpPage.value = 1;
  } finally { busy.value = false; }
}
async function search() {
  if (busy.value) return;
  const a = Date.parse(start.value), b = Date.parse(end.value) + 59999;
  if (!Number.isFinite(a) || !Number.isFinite(b) || a >= b || b - a > 366 * 86400000) {
    error.value = "请选择有效的起止时间，查询范围不超过366天"; return;
  }
  range.value = [a, b]; snapshotId = undefined;
  await load();
}
function recent() {
  if (busy.value) return;
  const time = Date.now(); end.value = localDate(time); start.value = localDate(time - 86400000);
  range.value = [time - 86400000, time]; snapshotId = undefined; void load();
}
function changeView(next: "table" | "chart") {
  if (busy.value || view.value === next) return;
  view.value = next; fetched.value = []; void load();
}
function jump() {
  if (Number.isInteger(jumpPage.value) && jumpPage.value >= 1 && jumpPage.value <= pages.value) void load(jumpPage.value);
}
onMounted(recent);
</script>

<template>
  <div class="screen-page history-page">
    <form class="history-controls" @submit.prevent="search">
      <div class="segmented" role="group" aria-label="历史展示方式">
        <button type="button" :disabled="busy" :class="{selected:view === 'table'}" :aria-pressed="view === 'table'" @click="changeView('table')">数据表格</button>
        <button type="button" :disabled="busy" :class="{selected:view === 'chart'}" :aria-pressed="view === 'chart'" @click="changeView('chart')">温湿度曲线</button>
      </div>
      <label>开始<input v-model="start" type="datetime-local" data-touch-placement="bottom" required aria-label="历史开始时间" :disabled="busy" /></label>
      <label>结束<input v-model="end" type="datetime-local" data-touch-placement="bottom" required aria-label="历史结束时间" :disabled="busy" /></label>
      <button class="primary" :disabled="busy">{{ busy ? '查询中…' : '查询' }}</button>
      <button class="secondary" type="button" :disabled="busy" @click="recent">近24小时</button>
      <select v-if="view === 'chart'" v-model="selectedShed" data-touch-native aria-label="历史养护棚" :disabled="busy"><option value="front">高温棚</option><option value="rear">低温棚</option></select>
    </form>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <div v-if="busy" class="data-surface empty-state" role="status">正在查询采样记录…</div>
    <section v-else-if="view === 'chart'" class="chart-surface"><HistoryPlot :rows="chartRows" :from="range[0]" :to="range[1]" :label="selectedShed === 'front' ? '高温棚' : '低温棚'" /></section>
    <div v-else class="data-surface unified-history-table" role="region" aria-label="全部传感器历史数据" tabindex="0">
      <table v-if="columns.length" aria-label="全部传感器历史数据">
        <colgroup><col class="time-column" /><col v-for="column in columns" :key="column.id" /></colgroup>
        <thead>
          <tr><th rowspan="2" scope="col">采样时间</th><th v-for="group in groups" :key="group.name" :colspan="group.count" scope="colgroup">{{ group.name }}</th></tr>
          <tr><th v-for="column in columns" :key="column.id" scope="col" :title="column.name">{{ columnName(column) }}<small v-for="metric in column.metrics" :key="metric.key">{{ metric.unit || metric.label }}</small></th></tr>
        </thead>
        <tbody>
          <tr v-for="row in fetched" :key="row.id">
            <td><div class="sample-time"><span>{{ new Date(row.recorded_at).toLocaleDateString('zh-CN') }}</span><b>{{ new Date(row.recorded_at).toLocaleTimeString('zh-CN', {hour12:false}) }}</b></div></td>
            <td v-for="column in columns" :key="column.id" :title="quality(row, column)">
              <span v-for="metric in column.metrics" :key="metric.key" class="metric-value" :class="{'temperature-value':metric.key === 'temperature','humidity-value':metric.key === 'humidity'}">{{ value(row, column, metric.key) }}</span>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="!fetched.length" class="empty-state">{{ loadFailed ? '采样记录加载失败，请重新查询' : '该时间范围内暂无采样记录' }}</div>
    </div>
    <form v-if="view === 'table'" class="history-pagination" aria-label="历史数据分页" @submit.prevent="jump">
      <span class="page-total" aria-live="polite">共 {{ total }} 条</span>
      <button type="button" class="secondary" :disabled="busy || page <= 1" @click="load(1)">首页</button>
      <button type="button" class="secondary" :disabled="busy || page <= 1" @click="load(page - 1)">上一页</button>
      <label>第<input v-model.number="jumpPage" type="number" min="1" :max="pages" step="1" required aria-label="历史页码" :disabled="busy || !total" /> / {{ pages }} 页</label>
      <button class="secondary" :disabled="busy || !total">跳转</button>
      <button type="button" class="secondary" :disabled="busy || page >= pages" @click="load(page + 1)">下一页</button>
      <button type="button" class="secondary" :disabled="busy || page >= pages" @click="load(pages)">末页</button>
    </form>
  </div>
</template>

<style scoped>
.history-page { height: 100%; min-height: 0; }
.history-controls { display: flex; align-items: center; gap: 8px; flex-shrink: 0; }
.history-controls label { display: flex; align-items: center; gap: 6px; white-space: nowrap; font-size: 14px; }
.history-controls input { width: 204px; min-width: 0; padding: 6px; font-size: 14px; }
.history-controls button { white-space: nowrap; padding-inline: 12px; }
.history-controls select { width: auto; min-width: 112px; margin-left: auto; font-size: 14px; }
.unified-history-table { display: flex; flex-direction: column; }
.unified-history-table > .empty-state { flex: 1; }
.unified-history-table table { table-layout: fixed; width: 100%; min-width: 1120px; }
.history-page > .data-surface { min-height: 0; }
.time-column { width: 92px; }
.unified-history-table th { text-align: center; border-right: 1px solid var(--line); white-space: normal; padding: 4px 3px; font-size: 12px; line-height: 1.25; }
.unified-history-table thead tr:first-child th { height: 32px; background: #eaf1fa; }
.unified-history-table thead tr:nth-child(2) th { height: 62px; background: #f4f8fd; }
.unified-history-table th small { display: block; font-size: 12px; line-height: 17px; font-weight: 400; }
.unified-history-table td { height: 58px; text-align: center; border-right: 1px solid var(--line); padding: 3px 2px; overflow-wrap: anywhere; }
.metric-value { display: block; line-height: 22px; }
.sample-time { display: flex; flex-direction: column; gap: 3px; color: var(--blue-ink); }
.sample-time span { font-size: 12px; font-weight: 400; }
.history-pagination { display: flex; align-items: center; justify-content: flex-end; gap: 8px; flex-shrink: 0; }
.history-pagination label { display: flex; align-items: center; gap: 8px; font-size: 14px; white-space: nowrap; }
.history-pagination input { width: 80px; padding-inline: 8px; text-align: center; }
.page-total { margin-right: auto; font-size: 14px; color: var(--muted); }
.form-error { color: var(--danger); margin: 0; }
@media (min-width: 700px) and (max-height: 775px) {
  .unified-history-table thead tr:first-child th { height: 28px; }
  .unified-history-table thead tr:nth-child(2) th { height: 52px; }
  .unified-history-table td { height: 48px; }
  .metric-value { line-height: 20px; }
  .history-pagination button, .history-pagination input { min-height: 40px; height: 40px; }
}
@media (max-width: 1100px) {
  .history-controls { flex-wrap: wrap; }
  .unified-history-table table { min-width: 1100px; }
  .history-pagination { flex-wrap: wrap; }
}
</style>
