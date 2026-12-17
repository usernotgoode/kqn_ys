<script setup lang="ts">
import { computed, ref, onMounted } from "vue";
import { localDate } from "../console/state";
import { api, readingValue, type Device } from "../console/backend";
import { displayDevices, tanks } from "../console/airControls";
import { tankSensorHistory, type Sample } from "../console/history";
import HistoryPlot from "../components/HistoryPlot.vue";

const fetched = ref<Sample[]>([]);
const columns = computed(() => displayDevices.value
  .filter(device => device.kind !== "relay")
  .flatMap(device => device.metrics.map(metric => ({ id: `${device.id}-${metric.key}`, device, metric }))));
const busy = ref(false), error = ref(""), loadFailed = ref(false);
const view = ref<"table" | "chart">("chart");
const now = Date.now(), start = ref(localDate(now - 86400000)), end = ref(localDate(now));
const page = ref(1), pages = ref(1), total = ref(0), jumpPage = ref(1);
const snapshotId = ref<number | undefined>(undefined);
const range = ref<[number, number]>([now - 86400000, now]);
const chartRows = computed(() => tankSensorHistory(fetched.value));

function groupName(device: Device) {
  const tank = tanks.find(tank => tank.temperature === device.id || tank.pressure === device.id);
  if (tank) return tank.name;
  if (device.kind === "pump") return device.id.startsWith("cabinet.hotPump") ? "热水循环泵" : "热源循环泵";
  if (device.kind === "energy_meter") return "智能电表";
  return device.kind === "solenoid" ? "补水阀" : "净水器";
}
const groups = computed(() => {
  const result: { name: string; count: number }[] = [];
  for (const column of columns.value) {
    const name = groupName(column.device), last = result.at(-1);
    if (last?.name === name) last.count++; else result.push({ name, count: 1 });
  }
  return result;
});
function columnName(device: Device, metricKey: string) {
  if (device.kind === "energy_meter") {
    return metricKey === "total_energy" ? "总电能" : "总功率";
  }
  if (device.kind === "pressure") {
    return metricKey === "level"
      ? device.name.replace("水箱液位压力传感器", "水位")
      : device.name.replace("水箱液位压力传感器", "压力");
  }
  return device.name.replace("水箱温度计", "温度")
    .replace("循环泵", "泵").replace("水箱补水阀", "补水阀");
}
function quality(row: Sample, device: Device) {
  const reading = row.devices[device.id];
  if (!reading) return "无反馈";
  if (reading.stale) return "数据过期";
  return ({ good: "有效采样", disabled: "未接入", offline: "离线", unavailable: "无反馈" } as Record<string, string>)[reading.quality] || "无反馈";
}
async function load(targetPage = 1) {
  if (busy.value) return;
  busy.value = true; error.value = ""; loadFailed.value = false;
  try {
    const query = new URLSearchParams({
      from: new Date(range.value[0]).toISOString(), to: new Date(range.value[1]).toISOString(),
      view: view.value === "chart" ? "curve" : "table", page: String(targetPage),
    });
    if (view.value === "table" && snapshotId.value !== undefined) query.set("snapshot_id", String(snapshotId.value));
    const result = await api(`samples?${query}`);
    fetched.value = result.items;
    if (view.value === "table") {
      page.value = result.page; pages.value = result.pages; total.value = result.total;
      jumpPage.value = result.page;
      if (typeof result.snapshot_id === "number") snapshotId.value = result.snapshot_id;
    }
  } catch {
    error.value = "采样记录查询失败，请检查服务连接后重试";
    fetched.value = []; loadFailed.value = true;
    total.value = 0; page.value = pages.value = jumpPage.value = 1;
  } finally { busy.value = false; }
}
async function search() {
  if (busy.value) return;
  const a = Date.parse(start.value), b = Date.parse(end.value) + 59999;
  if (!Number.isFinite(a) || !Number.isFinite(b) || a >= b || b - a > 366 * 86400000) {
    error.value = "请选择有效的起止时间，查询范围不超过366天"; return;
  }
  snapshotId.value = undefined;
  range.value = [a, b];
  await load();
}
function recent() {
  if (busy.value) return;
  const time = Date.now(); end.value = localDate(time); start.value = localDate(time - 86400000);
  snapshotId.value = undefined;
  range.value = [time - 86400000, time]; void load();
}
function changeView(next: "table" | "chart") {
  if (busy.value || view.value === next) return;
  snapshotId.value = undefined;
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
        <button type="button" :disabled="busy" :class="{selected:view === 'chart'}" :aria-pressed="view === 'chart'" @click="changeView('chart')">温度曲线</button>
      </div>
      <label>开始<input v-model="start" type="datetime-local" data-touch-placement="bottom" required aria-label="历史开始时间" :disabled="busy" /></label>
      <label>结束<input v-model="end" type="datetime-local" data-touch-placement="bottom" required aria-label="历史结束时间" :disabled="busy" /></label>
      <button class="primary" :disabled="busy">{{ busy ? '查询中…' : '查询' }}</button>
      <button class="secondary" type="button" :disabled="busy" @click="recent">近24小时</button>
    </form>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <div v-if="busy" class="data-surface empty-state" role="status">正在查询采样记录…</div>
    <section v-else-if="view === 'chart'" class="chart-surface"><HistoryPlot :rows="chartRows" :from="range[0]" :to="range[1]" label="水箱" /></section>
    <div v-else class="data-surface unified-history-table" role="region" aria-label="全部传感器历史数据" tabindex="0">
      <table aria-label="全部传感器历史数据">
        <colgroup><col class="time-column" /><col v-for="column in columns" :key="column.id" /></colgroup>
        <thead>
          <tr><th rowspan="2" scope="col">采样时间</th><th v-for="group in groups" :key="group.name" :colspan="group.count" scope="colgroup">{{ group.name }}</th></tr>
          <tr><th v-for="column in columns" :key="column.id" scope="col" :title="column.device.name">{{ columnName(column.device, column.metric.key) }}<small>{{ column.metric.unit || (column.metric.key === 'level' ? 'm' : column.metric.label) }}</small></th></tr>
        </thead>
        <tbody>
          <tr v-for="row in fetched" :key="row.id">
            <td><div class="sample-time"><span>{{ new Date(row.recorded_at).toLocaleDateString('zh-CN') }}</span><b>{{ new Date(row.recorded_at).toLocaleTimeString('zh-CN', {hour12:false}) }}</b></div></td>
            <td v-for="column in columns" :key="column.id" :title="quality(row, column.device)">
              <span class="metric-value" :class="{'temperature-value':column.metric.key === 'temperature'}">{{ readingValue(column.device, column.metric, row.devices) }}</span>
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
.history-controls .segmented button:last-child { min-width: calc(5em + 24px); }
.history-controls select { width: 98px; padding-inline: 8px; font-size: 14px; }
.unified-history-table { display: flex; flex-direction: column; }
.unified-history-table > .empty-state { flex: 1; }
.unified-history-table table { table-layout: fixed; width: 100%; }
.history-page > .data-surface { min-height: 0; }
.time-column { width: 96px; }
.unified-history-table th { text-align: center; border-right: 1px solid var(--line); white-space: normal; padding: 4px 3px; font-size: 13px; }
.unified-history-table thead tr:first-child th { height: 34px; background: #eaf1fa; }
.unified-history-table thead tr:nth-child(2) th { height: 58px; background: #f4f8fd; }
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
@media (max-width: 1100px) {
  .history-controls { flex-wrap: wrap; }
  .unified-history-table table { min-width: 1100px; }
  .history-pagination { flex-wrap: wrap; }
}
</style>
