<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from "vue";
import type { SensorSample } from "../console/history";
import { tanks } from "../console/airControls";
import { sampleIndexAtTime } from "@ihmeng/touch-ui/logic/chartSelection";
const props = defineProps<{ rows: SensorSample[]; label: string; from: number; to: number }>();
const temperatureColors = ["#1850a8", "#d95d24", "#0d8a5e"];
const series = temperatureColors.map((color, index) => ({ index, color }));
const svg = ref<SVGSVGElement>();
const width = ref(360), height = ref(220), active = ref<number | null>(null);
const cursorTime = ref<number | null>(null);
function clearSelection() { active.value = null; cursorTime.value = null; }
const clipId = `history-clip-${Math.random().toString(36).slice(2)}`;
let observer: ResizeObserver | undefined;
onMounted(() => {
  observer = new ResizeObserver(([entry]) => {
    if (entry && entry.contentRect.width > 0 && entry.contentRect.height > 0) {
      width.value = entry.contentRect.width; height.value = entry.contentRect.height;
    }
  });
  if (svg.value) observer.observe(svg.value);
});
onBeforeUnmount(() => observer?.disconnect());
watch(() => [props.rows, props.from, props.to, props.label], clearSelection);
const hasData = computed(() => props.rows.some(r => r.sensors.some(s => s.temperature !== null)));
const yBounds = computed(() => {
  let min = 0, max = 100;
  for (const row of props.rows) {
    for (const s of row.sensors) {
      const v = s.temperature;
      if (v !== null && v !== undefined && Number.isFinite(v)) {
        if (v < min) min = Math.floor(v / 20) * 20;
        if (v > max) max = Math.ceil(v / 20) * 20;
      }
    }
  }
  return { min, max: Math.max(min + 20, max) };
});
const yTicks = computed(() => {
  const { min, max } = yBounds.value;
  const step = (max - min) / 5;
  return [0, 1, 2, 3, 4, 5].map(i => Math.round((min + step * i) * 10) / 10);
});
const bottom = computed(() => Math.max(60, height.value - 40));
const plotWidth = computed(() => Math.max(1, width.value - 96));
const x = (at: number) => 48 + (at - props.from) / Math.max(1, props.to - props.from) * plotWidth.value;
const y = (value: number) => {
  const { min, max } = yBounds.value;
  return bottom.value - (value - min) / Math.max(1, max - min) * (bottom.value - 24);
};
function path(index: number) {
  const parts: string[] = [];
  let pen = false;
  let segmentLen = 0;
  let lastCoords = "";
  const flushIsolated = () => {
    if (pen && segmentLen === 1 && lastCoords) parts.push(`L${lastCoords}`);
  };
  for (const row of props.rows) {
    const value = row.sensors[index]?.temperature;
    if (value === null || value === undefined || !Number.isFinite(value)) {
      flushIsolated();
      pen = false;
      segmentLen = 0;
      continue;
    }
    const px = x(row.at);
    const py = y(value);
    parts.push(`${pen ? "L" : "M"}${px},${py}`);
    lastCoords = `${(px + 0.01).toFixed(2)},${py}`;
    pen = true;
    segmentLen++;
  }
  flushIsolated();
  return parts.join(" ");
}
function sparsePoints(index: number) {
  if (props.rows.length > 60) return [];
  const pts: { key: number; cx: number; cy: number }[] = [];
  for (const row of props.rows) {
    const value = row.sensors[index]?.temperature;
    if (value !== null && value !== undefined && Number.isFinite(value)) {
      pts.push({ key: row.at, cx: x(row.at), cy: y(value) });
    }
  }
  return pts;
}
const selected = computed(() => active.value === null ? null : (props.rows[active.value] ?? null));
const legendReadings = computed(() => tanks.map((_, index) => {
  if (selected.value) return selected.value.sensors[index]?.temperature ?? null;
  for (let i = props.rows.length - 1; i >= 0; i--) {
    const val = props.rows[i]!.sensors[index]?.temperature;
    if (val !== null && val !== undefined && Number.isFinite(val)) return val;
  }
  return null;
}));
const tooltipLeft = computed(() => Math.max(8, Math.min(width.value - 304, cursorTime.value !== null ? x(cursorTime.value) + 16 : 8)));
function inspect(event: MouseEvent) {
  const matrix = svg.value?.getScreenCTM();
  if (!matrix) return;
  const point = new DOMPoint(event.clientX, event.clientY).matrixTransform(matrix.inverse());
  const fraction = Math.max(0, Math.min(1, (point.x - 48) / plotWidth.value));
  const rawTime = props.from + fraction * (props.to - props.from);
  const snapWindow = Math.max(600_000, (props.to - props.from) * 0.08);
  const matched = sampleIndexAtTime(props.rows, rawTime, snapWindow);
  active.value = matched;
  cursorTime.value = matched !== null ? props.rows[matched]!.at : rawTime;
}
function inspectKey(event: KeyboardEvent) {
  if (event.key === "Escape") { clearSelection(); return; }
  if (!["ArrowLeft", "ArrowRight", "Enter", " "].includes(event.key) || !props.rows.length) return;
  event.preventDefault();
  active.value = active.value === null ? props.rows.length - 1 : Math.max(0, Math.min(props.rows.length - 1, active.value + (event.key === "ArrowLeft" ? -1 : event.key === "ArrowRight" ? 1 : 0)));
  cursorTime.value = props.rows[active.value]!.at;
}
const number = (value: number | null | undefined) => typeof value === "number" && Number.isFinite(value) ? value.toFixed(1) : "—";
const axisTime = (at: number) => new Date(at).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
const axisDate = (at: number) => new Date(at).toLocaleDateString("zh-CN", { month: "2-digit", day: "2-digit" });
const sampleTime = (at: number) => new Date(at).toLocaleString("zh-CN", { hour12: false });
</script>
<template>
  <div class="history-chart">
    <div class="history-chart-legend">
      <div class="metric-legend temperature-legend">
        <b>温度 · °C</b>
        <span v-for="(color, i) in temperatureColors" :key="color">
          <i :style="{background:color}" />{{ tanks[i]!.name }}
          <em v-if="hasData" class="legend-reading">{{ legendReadings[i] !== null ? `${number(legendReadings[i])}°C` : '—' }}</em>
        </span>
      </div>
    </div>
    <div class="history-chart-body">
      <svg ref="svg" :viewBox="`0 0 ${width} ${height}`" role="img" tabindex="0" :aria-label="`${label}温度曲线，纵轴${yBounds.min}到${yBounds.max}，点击查看采样数值`" @click="inspect" @keydown="inspectKey">
        <defs><clipPath :id="clipId"><rect x="46" y="20" :width="plotWidth + 4" :height="bottom - 16" /></clipPath></defs>
        <g v-for="value in yTicks" :key="value">
          <line x1="48" :x2="width - 48" :y1="y(value)" :y2="y(value)" stroke="#e8edf4" />
          <text x="36" :y="y(value) + 4" text-anchor="end" class="temperature-axis">{{ value }}</text>
        </g>
        <text x="36" y="12" text-anchor="end" class="temperature-axis">°C</text>
        <g :clip-path="`url(#${clipId})`">
          <path v-for="s in series" :key="s.index" :d="path(s.index)" :stroke="s.color" fill="none" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" />
          <template v-for="s in series" :key="`pts-${s.index}`">
            <circle v-for="pt in sparsePoints(s.index)" :key="`${s.index}-${pt.key}`" :cx="pt.cx" :cy="pt.cy" r="3" :fill="s.color" />
          </template>
          <g v-if="cursorTime !== null">
            <line :x1="x(cursorTime)" :x2="x(cursorTime)" y1="24" :y2="bottom" stroke="#7c8da5" />
          </g>
          <g v-if="selected">
            <template v-for="s in series" :key="s.index"><circle v-if="selected.sensors[s.index]?.temperature != null" :cx="x(selected.at)" :cy="y(selected.sensors[s.index]!.temperature!)" r="4.5" :fill="s.color" stroke="white" stroke-width="2" /></template>
          </g>
        </g>
        <g v-for="fraction in [0,.25,.5,.75,1]" :key="fraction">
          <text :x="48 + fraction * plotWidth" :y="height - 21" text-anchor="middle">{{ axisTime(from + fraction * (to - from)) }}</text>
          <text :x="48 + fraction * plotWidth" :y="height - 5" text-anchor="middle">{{ axisDate(from + fraction * (to - from)) }}</text>
        </g>
      </svg>
      <div v-if="!hasData" class="chart-empty">所选时间范围内暂无温度数据</div>
      <div v-if="cursorTime !== null" class="sample-tooltip" role="status" :style="{left:`${tooltipLeft}px`}">
        <div class="sample-tooltip-heading"><time>{{ sampleTime(cursorTime) }}</time><button type="button" aria-label="关闭采样详情" @click="clearSelection">关闭</button></div>
        <table><thead><tr><th>水箱</th><th>温度 °C</th></tr></thead><tbody><tr v-for="(tank, i) in tanks" :key="tank.name"><th>{{ tank.name }}</th><td class="temperature-value">{{ number(selected?.sensors[i]?.temperature) }}</td></tr></tbody></table>
      </div>
    </div>
  </div>
</template>
<style scoped>
.history-chart { flex: 1; display: flex; flex-direction: column; min-height: 0; gap: 20px; padding: 12px 8px 4px; }
.history-chart-legend { display: flex; align-items: center; justify-content: center; gap: 48px; flex-wrap: wrap; }
.metric-legend { display: flex; align-items: center; gap: 20px; font-size: 14px; }
.metric-legend b { font-weight: 600; }
.metric-legend span { display: flex; align-items: center; gap: 6px; color: var(--navy); }
.metric-legend i { width: 10px; height: 10px; border-radius: 50%; }
.legend-reading { font-style: normal; font-weight: 700; font-variant-numeric: tabular-nums; color: #a3293c; margin-left: 2px; }
.temperature-legend { color: var(--navy); }
.history-chart-body { flex: 1; min-height: 240px; position: relative; display: flex; }
svg { display: block; flex: 1; width: 100%; height: 100%; min-height: 240px; touch-action: manipulation; outline: none; }
svg text { font-size: 12px; fill: var(--muted); }
svg .temperature-axis { fill: #4a607a; font-weight: 500; }
svg:focus-visible { outline: 2px solid var(--blue); outline-offset: 2px; }
.chart-empty { position: absolute; inset: 24px 48px 40px; display: grid; place-items: center; color: var(--muted); pointer-events: none; }
.chart-empty { font-size: 15px; font-weight: 500; }
.sample-tooltip { position: absolute; top: 36px; width: 288px; padding: 12px; background: #fff; border: 1px solid #c8d4e4; border-radius: 10px; z-index: 2; }
.sample-tooltip-heading { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding-bottom: 8px; }
.sample-tooltip time { font-size: 14px; color: var(--navy); font-variant-numeric: tabular-nums; }
.sample-tooltip button { min-width: 48px; min-height: 44px; padding: 0 6px; background: var(--selection); color: var(--blue-ink); }
.sample-tooltip table { width: 100%; border-collapse: collapse; table-layout: auto; }
.sample-tooltip th, .sample-tooltip td { padding: 8px 4px; text-align: right; font-size: 14px; border: 0; background: transparent; height: auto; }
.sample-tooltip th:first-child { text-align: left; }
.sample-tooltip tbody td { font-size: 18px; font-weight: 600; font-variant-numeric: tabular-nums; }
.sample-tooltip .temperature-value { color: #a3293c; }
.sample-tooltip tbody tr + tr { border-top: 1px solid var(--line); }
.sample-tooltip tbody tr, .sample-tooltip tbody tr:hover { background: transparent; }
@media(max-width:760px) { .history-chart-legend { gap: 12px; } .metric-legend { gap: 12px; } }
</style>
