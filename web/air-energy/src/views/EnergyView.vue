<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { api, backend, isDeviceConnected } from "../console/backend";
import { energyMeter, meterMetricText } from "../console/airControls";

interface SeriesPoint {
  key: string;
  label: string;
  title: string;
  consumed_kwh: number | null;
  peak_power_kw: number | null;
  has_data: boolean;
}

interface EnergyItem {
  period: string;
  label: string;
  start_energy: number;
  end_energy: number;
  consumed_kwh: number;
  peak_power_kw: number | null;
  sample_count?: number;
  recorded_days?: number;
  updated_at: string;
}

interface EnergySummary {
  today_kwh: number | null;
  current_month_kwh: number | null;
  period_kwh: number;
  recorded_count: number;
  peak_power_kw: number | null;
}

interface EnergyResponse {
  granularity: "day" | "month";
  period: string;
  summary: EnergySummary;
  series: SeriesPoint[];
  items: EnergyItem[];
}

function nowBeijingParts() {
  const shifted = new Date(Date.now() + 8 * 3600_000);
  return {
    year: shifted.getUTCFullYear(),
    month: shifted.getUTCMonth() + 1,
  };
}

const initial = nowBeijingParts();
const granularity = ref<"day" | "month">("day");
const selectedYear = ref(initial.year);
const selectedMonth = ref(initial.month);
const busy = ref(false);
const error = ref("");
const selectedKey = ref("");

const summary = ref<EnergySummary>({
  today_kwh: null,
  current_month_kwh: null,
  period_kwh: 0,
  recorded_count: 0,
  peak_power_kw: null,
});
const series = ref<SeriesPoint[]>([]);
const items = ref<EnergyItem[]>([]);

const meterConnected = computed(() => isDeviceConnected(energyMeter.id));

const coreMetrics = computed(() => [
  { key: "total_energy", label: "累计总电能", unit: "kWh", value: meterMetricText("total_energy", 2), primary: true },
  { key: "active_power", label: "总有功功率", unit: "kW", value: meterMetricText("active_power", 2), primary: true },
  { key: "power_factor", label: "总功率因数", unit: "", value: meterMetricText("power_factor", 3), primary: false },
  { key: "frequency", label: "电网频率", unit: "Hz", value: meterMetricText("frequency", 2), primary: false },
]);

const phases = computed(() => ([
  {
    code: "A相",
    voltage: meterMetricText("voltage_a", 1),
    current: meterMetricText("current_a", 2),
    power: meterMetricText("power_a", 2),
  },
  {
    code: "B相",
    voltage: meterMetricText("voltage_b", 1),
    current: meterMetricText("current_b", 2),
    power: meterMetricText("power_b", 2),
  },
  {
    code: "C相",
    voltage: meterMetricText("voltage_c", 1),
    current: meterMetricText("current_c", 2),
    power: meterMetricText("power_c", 2),
  },
]));

const periodText = computed(() =>
  granularity.value === "day"
    ? `${selectedYear.value}年${String(selectedMonth.value).padStart(2, "0")}月`
    : `${selectedYear.value}年`
);

const isCurrentPeriod = computed(() => {
  const cur = nowBeijingParts();
  if (granularity.value === "day") {
    return selectedYear.value === cur.year && selectedMonth.value === cur.month;
  }
  return selectedYear.value === cur.year;
});

function formatOptionalKwh(val: number | null | undefined) {
  return typeof val === "number" && Number.isFinite(val) ? val.toFixed(2) : "—";
}

const yMax = computed(() => {
  const maxVal = series.value.reduce((acc, item) => {
    const v = item.consumed_kwh;
    return typeof v === "number" && Number.isFinite(v) && v > acc ? v : acc;
  }, 0);
  if (maxVal <= 0) return 10;
  const magnitude = 10 ** Math.floor(Math.log10(maxVal));
  const normalized = maxVal / magnitude;
  const nice = normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10;
  return nice * magnitude;
});

const yTicks = computed(() => {
  const top = yMax.value;
  return [1, 0.75, 0.5, 0.25, 0].map(ratio => {
    const val = top * ratio;
    return {
      y: 18 + (1 - ratio) * 268,
      label: top >= 20 ? Math.round(val).toString() : val >= 4 ? val.toFixed(1) : val.toFixed(2),
    };
  });
});

const chartBars = computed(() => {
  const list = series.value;
  const count = list.length || (granularity.value === "day" ? 30 : 12);
  const left = 50;
  const right = 588;
  const top = 18;
  const bottom = 286;
  const plotW = right - left;
  const plotH = bottom - top;
  const slotW = plotW / count;
  const barW = Math.max(7, Math.min(28, slotW * 0.62));
  const max = yMax.value || 10;

  return list.map((point, idx) => {
    const val = point.has_data && typeof point.consumed_kwh === "number" ? Math.max(0, point.consumed_kwh) : 0;
    const rawH = (val / max) * plotH;
    const h = point.has_data ? Math.max(3, Math.min(plotH, rawH)) : 0;
    const cx = left + slotW * (idx + 0.5);
    const showTick = granularity.value === "month"
      || idx === 0
      || idx === list.length - 1
      || ((idx + 1) % 5 === 0 && list.length - 1 - idx >= 2);
    return {
      ...point,
      cx,
      slotX: left + slotW * idx,
      slotW,
      barX: cx - barW / 2,
      barY: bottom - h,
      barW,
      barH: h,
      showTick,
    };
  });
});

const activePoint = computed(() => {
  if (!items.value.length) return null;
  if (selectedKey.value) {
    const match = series.value.find(p => p.key === selectedKey.value && p.has_data);
    if (match) return match;
  }
  const latestKey = items.value[0]?.period;
  return series.value.find(p => p.key === latestKey && p.has_data) ?? null;
});

let refreshTimer: ReturnType<typeof setInterval> | undefined;
let mounted = false;

async function fetchStats(silent = false) {
  if (!backend.unlocked) return;
  if (busy.value && silent) return;
  if (!silent) {
    busy.value = true;
    error.value = "";
  }
  try {
    const params = new URLSearchParams({ granularity: granularity.value });
    if (granularity.value === "day") {
      params.set("month", `${selectedYear.value}-${String(selectedMonth.value).padStart(2, "0")}`);
    } else {
      params.set("year", String(selectedYear.value));
    }
    const data = await api<EnergyResponse>(`energy?${params.toString()}`);
    if (!mounted) return;
    summary.value = data.summary;
    series.value = data.series;
    items.value = data.items;
    if (!data.items.some(item => item.period === selectedKey.value)) {
      selectedKey.value = data.items[0]?.period ?? "";
    }
    error.value = "";
  } catch {
    if (!mounted) return;
    if (!silent) {
      error.value = "用电记录查询失败，请稍后重试";
    }
  } finally {
    if (mounted && !silent) busy.value = false;
  }
}

function switchGranularity(next: "day" | "month") {
  if (granularity.value === next) return;
  granularity.value = next;
  selectedKey.value = "";
  void fetchStats();
}

function stepPeriod(delta: -1 | 1) {
  if (delta > 0 && isCurrentPeriod.value) return;
  if (granularity.value === "day") {
    let y = selectedYear.value;
    let m = selectedMonth.value + delta;
    if (m < 1) {
      m = 12;
      y -= 1;
    } else if (m > 12) {
      m = 1;
      y += 1;
    }
    if (y < 2000 || y > 2100) return;
    selectedYear.value = y;
    selectedMonth.value = m;
  } else {
    const y = selectedYear.value + delta;
    if (y < 2000 || y > 2100) return;
    selectedYear.value = y;
  }
  selectedKey.value = "";
  void fetchStats();
}

function jumpCurrent() {
  const cur = nowBeijingParts();
  selectedYear.value = cur.year;
  selectedMonth.value = cur.month;
  selectedKey.value = "";
  void fetchStats();
}

watch(() => backend.unlocked, unlocked => {
  if (unlocked && mounted) void fetchStats(true);
});

onMounted(() => {
  mounted = true;
  void fetchStats();
  refreshTimer = setInterval(() => {
    if (backend.unlocked) void fetchStats(true);
  }, 15000);
});

onBeforeUnmount(() => {
  mounted = false;
  if (refreshTimer !== undefined) clearInterval(refreshTimer);
});
</script>

<template>
  <div class="screen-page energy-console-page">
    <section class="energy-live-panel" aria-label="实时电力总览">
      <header class="energy-live-header">
        <div class="energy-title-row">
          <h2>{{ energyMeter.name }}</h2>
          <span class="connection" :class="{ offline: !meterConnected }">
            {{ meterConnected ? "连通" : "未连通" }}
          </span>
        </div>
        <div class="energy-kpi-strip" aria-label="当期用电概览">
          <div class="energy-kpi-item">
            <span>今日用电</span>
            <strong>{{ formatOptionalKwh(summary.today_kwh) }}</strong>
            <small>kWh</small>
          </div>
          <i class="energy-kpi-divider" aria-hidden="true" />
          <div class="energy-kpi-item">
            <span>本月用电</span>
            <strong>{{ formatOptionalKwh(summary.current_month_kwh) }}</strong>
            <small>kWh</small>
          </div>
        </div>
      </header>

      <div class="energy-core-band">
        <div v-for="metric in coreMetrics" :key="metric.key" class="energy-core-cell">
          <div class="energy-core-label">
            <span>{{ metric.label }}</span>
            <small v-if="metric.unit">{{ metric.unit }}</small>
          </div>
          <p class="energy-core-value" :class="{ 'is-featured': metric.primary }">
            <i
              class="air-reading-dot"
              :class="{ offline: !meterConnected || metric.value === '—' }"
              aria-hidden="true"
            />
            <b>{{ metric.value }}</b>
          </p>
        </div>
      </div>

      <div class="energy-phase-strip" role="group" aria-label="三相电参量">
        <div v-for="phase in phases" :key="phase.code" class="energy-phase-cell">
          <span class="energy-phase-tag">{{ phase.code }}</span>
          <div class="energy-phase-values">
            <span>电压 <b>{{ phase.voltage }}</b> <small>V</small></span>
            <span>电流 <b>{{ phase.current }}</b> <small>A</small></span>
            <span>有功 <b>{{ phase.power }}</b> <small>kW</small></span>
          </div>
        </div>
      </div>
    </section>

    <section class="energy-stats-panel" aria-label="用电统计与明细">
      <div class="energy-toolbar">
        <div class="segmented" role="group" aria-label="用电统计方式">
          <button
            type="button"
            :class="{ selected: granularity === 'day' }"
            :aria-pressed="granularity === 'day'"
            @click="switchGranularity('day')"
          >按日统计</button>
          <button
            type="button"
            :class="{ selected: granularity === 'month' }"
            :aria-pressed="granularity === 'month'"
            @click="switchGranularity('month')"
          >按月统计</button>
        </div>

        <div class="energy-period-nav" role="group" aria-label="统计时间切换">
          <button
            type="button"
            class="secondary energy-step-btn"
            :aria-label="granularity === 'day' ? '上一月' : '上一年'"
            @click="stepPeriod(-1)"
          >‹</button>
          <strong class="energy-period-title">{{ periodText }}</strong>
          <button
            type="button"
            class="secondary energy-step-btn"
            :disabled="isCurrentPeriod"
            :aria-label="granularity === 'day' ? '下一月' : '下一年'"
            @click="stepPeriod(1)"
          >›</button>
          <button
            type="button"
            class="secondary energy-today-btn"
            :disabled="isCurrentPeriod"
            @click="jumpCurrent"
          >{{ granularity === "day" ? "本月" : "本年" }}</button>
        </div>

        <div class="energy-period-totals">
          <span>
            {{ granularity === "day" ? "当月合计" : "当年合计" }}
            <b>{{ summary.recorded_count > 0 ? summary.period_kwh.toFixed(2) : "—" }}</b>
            <small>kWh</small>
          </span>
          <span>
            峰值功率
            <b>{{ summary.peak_power_kw !== null ? summary.peak_power_kw.toFixed(2) : "—" }}</b>
            <small>kW</small>
          </span>
        </div>
      </div>

      <p v-if="error" class="form-error energy-error" role="alert">{{ error }}</p>

      <div class="energy-stats-body">
        <div class="energy-chart-pane">
          <div class="energy-pane-head">
            <strong>{{ granularity === "day" ? "每日用电趋势（kWh）" : "每月用电趋势（kWh）" }}</strong>
            <span v-if="activePoint" class="energy-active-tip">
              {{ activePoint.title }}：<b>{{ formatOptionalKwh(activePoint.consumed_kwh) }} kWh</b>
              <template v-if="activePoint.peak_power_kw !== null"> · 峰值 {{ activePoint.peak_power_kw.toFixed(2) }} kW</template>
            </span>
          </div>
          <div class="energy-svg-wrap">
            <svg
              viewBox="0 0 600 318"
              class="energy-svg"
              role="img"
              :aria-label="granularity === 'day' ? '每日耗电量柱状图' : '每月耗电量柱状图'"
            >
              <g class="energy-grid">
                <template v-for="tick in yTicks" :key="tick.y">
                  <line x1="50" :y1="tick.y" x2="588" :y2="tick.y" />
                  <text x="44" :y="tick.y + 4" text-anchor="end">{{ tick.label }}</text>
                </template>
              </g>
              <g v-for="bar in chartBars" :key="bar.key">
                <rect
                  v-if="bar.has_data"
                  :x="bar.barX"
                  :y="bar.barY"
                  :width="bar.barW"
                  :height="bar.barH"
                  rx="3"
                  class="energy-bar"
                  :class="{ active: activePoint?.key === bar.key }"
                />
                <rect
                  v-if="bar.has_data"
                  :x="bar.slotX"
                  y="14"
                  :width="bar.slotW"
                  height="276"
                  fill="transparent"
                  class="energy-bar-hit"
                  @click="selectedKey = bar.key"
                />
                <text
                  v-if="bar.showTick"
                  :x="bar.cx"
                  y="308"
                  text-anchor="middle"
                  class="energy-x-label"
                >{{ bar.label }}</text>
              </g>
            </svg>
            <div v-if="!items.length" class="energy-chart-empty">
              {{ busy ? "正在载入用电统计…" : (granularity === "day" ? "所选月份暂无用电记录" : "所选年份暂无用电记录") }}
            </div>
          </div>
        </div>

        <div class="energy-ledger-pane" role="region" aria-label="用电明细列表" tabindex="0">
          <table class="energy-ledger-table" aria-label="用电明细表">
            <colgroup>
              <col style="width: 24%" />
              <col style="width: 26%" />
              <col style="width: 26%" />
              <col style="width: 24%" />
            </colgroup>
            <thead>
              <tr>
                <th scope="col">{{ granularity === "day" ? "日期" : "月份" }}</th>
                <th scope="col">起始读数</th>
                <th scope="col">结束读数</th>
                <th scope="col">用电量</th>
              </tr>
            </thead>
            <tbody v-if="items.length">
              <tr
                v-for="row in items"
                :key="row.period"
                :class="{ selected: activePoint?.key === row.period }"
                @click="selectedKey = row.period"
              >
                <td><b>{{ row.label }}</b></td>
                <td>{{ row.start_energy.toFixed(2) }}</td>
                <td>{{ row.end_energy.toFixed(2) }}</td>
                <td class="energy-consumed-cell">{{ row.consumed_kwh.toFixed(2) }} <small>kWh</small></td>
              </tr>
            </tbody>
          </table>
          <div v-if="!items.length" class="energy-table-empty">
            {{ busy ? "正在查询…" : "暂无用电明细" }}
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.energy-console-page {
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.energy-live-panel,
.energy-stats-panel {
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 14px;
  box-shadow: 0 2px 8px rgba(18, 42, 76, 0.04);
  overflow: hidden;
}

.energy-live-panel {
  flex-shrink: 0;
}

.energy-live-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 10px 20px;
  background: #ffffff;
  border-bottom: 1px solid #e6eef8;
}

.energy-title-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.energy-title-row h2 {
  margin: 0;
  font-size: 18px;
  font-weight: 700;
  color: var(--navy);
}

.energy-title-row .connection {
  font-size: 13px;
  padding: 2px 10px;
}

.energy-kpi-strip {
  display: flex;
  align-items: center;
  gap: 16px;
}

.energy-kpi-item {
  display: flex;
  align-items: baseline;
  gap: 6px;
  font-size: 13px;
  color: #536882;
}

.energy-kpi-item strong {
  font-size: 18px;
  font-weight: 700;
  color: var(--blue-ink);
  font-variant-numeric: tabular-nums;
}

.energy-kpi-item small {
  font-size: 12px;
  color: #70849c;
}

.energy-kpi-divider {
  width: 1px;
  height: 16px;
  background: #d8e3f0;
}

.energy-core-band {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  background: #f4f8fd;
  border-bottom: 1px solid #e3ecf7;
}

.energy-core-cell {
  padding: 12px 20px 13px;
  min-width: 0;
}

.energy-core-cell + .energy-core-cell {
  border-left: 1px solid #dce6f3;
}

.energy-core-label {
  display: flex;
  align-items: baseline;
  gap: 4px;
  font-size: 13px;
  font-weight: 500;
  color: #566b84;
}

.energy-core-label small {
  font-size: 12px;
  color: #72869e;
}

.energy-core-value {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 4px 0 0;
  color: #274060;
}

.energy-core-value.is-featured {
  color: var(--blue-ink);
}

.energy-core-value b {
  font-size: 27px;
  line-height: 1.15;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.energy-phase-strip {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  background: #ffffff;
}

.energy-phase-cell {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 8px 20px;
  min-width: 0;
}

.energy-phase-cell + .energy-phase-cell {
  border-left: 1px solid #e9eff7;
}

.energy-phase-tag {
  flex: none;
  padding: 2px 8px;
  border-radius: 6px;
  background: #eaf1fb;
  color: var(--blue-ink);
  font-size: 12px;
  font-weight: 700;
}

.energy-phase-values {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex: 1;
  gap: 8px;
  font-size: 13px;
  color: #566b84;
  font-variant-numeric: tabular-nums;
}

.energy-phase-values b {
  color: var(--navy);
  font-size: 14px;
  font-weight: 650;
}

.energy-phase-values small {
  font-size: 12px;
  color: #72869e;
}

.energy-stats-panel {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.energy-toolbar {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 18px;
  border-bottom: 1px solid #e6eef8;
  background: #fafcfe;
  flex-shrink: 0;
}

.energy-toolbar .segmented button {
  min-height: 38px;
  height: 38px;
  padding-inline: 14px;
  font-size: 14px;
}

.energy-period-nav {
  display: flex;
  align-items: center;
  gap: 6px;
}

.energy-step-btn {
  min-width: 38px;
  width: 38px;
  min-height: 38px;
  height: 38px;
  padding: 0;
  font-size: 20px;
  line-height: 1;
}

.energy-period-title {
  min-width: 104px;
  text-align: center;
  font-size: 15px;
  font-weight: 700;
  color: var(--navy);
  font-variant-numeric: tabular-nums;
}

.energy-today-btn {
  min-height: 38px;
  height: 38px;
  padding-inline: 12px;
  font-size: 13px;
}

.energy-period-totals {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 18px;
  font-size: 13px;
  color: #536882;
  font-variant-numeric: tabular-nums;
}

.energy-period-totals b {
  font-size: 16px;
  font-weight: 700;
  color: var(--navy);
  margin-inline: 3px 2px;
}

.energy-period-totals small {
  font-size: 12px;
  color: #72869e;
}

.energy-error {
  margin: 6px 18px 0;
  color: var(--danger);
  font-size: 13px;
}

.energy-stats-body {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: minmax(0, 1.32fr) minmax(0, 1fr);
}

.energy-chart-pane {
  display: flex;
  flex-direction: column;
  padding: 10px 16px 10px 18px;
  min-width: 0;
  min-height: 0;
  border-right: 1px solid #e6eef8;
}

.energy-pane-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  min-height: 24px;
  margin-bottom: 4px;
  flex-shrink: 0;
}

.energy-pane-head strong {
  font-size: 14px;
  color: var(--navy);
}

.energy-active-tip {
  font-size: 13px;
  color: #465c78;
  font-variant-numeric: tabular-nums;
}

.energy-active-tip b {
  color: var(--blue-ink);
}

.energy-svg-wrap {
  position: relative;
  flex: 1;
  min-height: 0;
  display: flex;
  align-items: stretch;
}

.energy-svg {
  width: 100%;
  height: 100%;
  display: block;
}

.energy-grid line {
  stroke: #e4ecf6;
  stroke-dasharray: 3 3;
}

.energy-grid text,
.energy-x-label {
  fill: #6a7f98;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.energy-bar {
  fill: #6d9bf1;
  transition: fill 0.15s ease;
}

.energy-bar.active {
  fill: var(--blue);
}

.energy-bar-hit {
  cursor: pointer;
}

.energy-chart-empty {
  position: absolute;
  inset: 0 0 26px 48px;
  display: grid;
  place-items: center;
  font-size: 14px;
  font-weight: 500;
  color: var(--muted);
  pointer-events: none;
}

.energy-ledger-pane {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
}

.energy-ledger-table {
  width: 100%;
  table-layout: fixed;
  border-collapse: collapse;
  font-variant-numeric: tabular-nums;
}

.energy-ledger-table thead th {
  position: sticky;
  top: 0;
  z-index: 1;
  height: 36px;
  padding: 4px 10px;
  background: #eff4fb;
  border-bottom: 1px solid var(--line);
  font-size: 13px;
  font-weight: 600;
  color: #465c78;
  text-align: right;
}

.energy-ledger-table thead th:first-child {
  text-align: left;
  padding-left: 14px;
}

.energy-ledger-table tbody td {
  height: 40px;
  padding: 4px 10px;
  border-bottom: 1px solid #eef3f9;
  font-size: 13px;
  color: #2f4663;
  text-align: right;
}

.energy-ledger-table tbody td:first-child {
  text-align: left;
  padding-left: 14px;
  color: var(--navy);
}

.energy-ledger-table tbody tr {
  cursor: pointer;
}

.energy-ledger-table tbody tr.selected {
  background: #edf4ff;
}

.energy-consumed-cell {
  font-weight: 700;
  color: var(--blue-ink) !important;
}

.energy-consumed-cell small {
  font-weight: 400;
  font-size: 11px;
  color: #6f849d;
}

.energy-table-empty {
  flex: 1;
  display: grid;
  place-items: center;
  padding: 24px;
  font-size: 14px;
  color: var(--muted);
}

@media (max-width: 960px) {
  .energy-core-band { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .energy-phase-strip { grid-template-columns: 1fr; }
  .energy-phase-cell + .energy-phase-cell { border-left: 0; border-top: 1px solid #e9eff7; }
  .energy-stats-body { grid-template-columns: 1fr; }
  .energy-chart-pane { border-right: 0; border-bottom: 1px solid #e6eef8; min-height: 240px; }
  .energy-toolbar { flex-wrap: wrap; }
}
</style>
