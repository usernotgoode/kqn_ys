import assert from "node:assert/strict";
import { createServer } from "vite";
import { createSSRApp, h, computed } from "vue";
import { renderToString } from "vue/server-renderer";

const server = await createServer({server: {middlewareMode: true, hmr: false, watch: null}});
const originalFetch = globalThis.fetch;
globalThis.fetch = () => { throw new Error("显示调整不得发起数据写入"); };
try {
  const adjustments = await server.ssrLoadModule("/src/console/displayAdjustments.ts");
  const { adjustedValue, displayValue, displaySensorValue, defaultDisplayAdjustments, adjustmentDraft,
    applyDisplaySettings, adjustmentError, legacyAdjustments, tripleClickTrigger, displayAdjustmentsKey } = adjustments;
  const store = new Map();
  const storage = {getItem: key => store.get(key) ?? null, setItem: (key, value) => store.set(key, value)};
  const defaults = defaultDisplayAdjustments();
  assert.ok(Math.abs(adjustedValue(25, {mode: "factor", value: 1.1}) - 27.5) < 1e-10);
  assert.equal(adjustedValue(25, {mode: "offset", value: -2}), 23);
  assert.equal(adjustedValue(25, {mode: "offset", value: 2}), 27);
  assert.equal(adjustedValue(0, {mode: "offset", value: -2}), -2);
  assert.equal(adjustedValue(99, {mode: "offset", value: 2}), 101); // 不截断或钳制显示值。
  for (const value of [null, undefined, NaN, Infinity]) assert.equal(adjustedValue(value, {mode: "offset", value: 2}), null);
  for (const value of ["", NaN, Infinity, 0, -1]) assert.equal(adjustedValue(25, {mode: "factor", value}), null);
  assert.equal(adjustedValue(Number.MAX_VALUE, {mode: "factor", value: 2}), null);
  assert.equal(legacyAdjustments(storage), null);
  for (const saved of ['broken', '{}', '{"schema":2,"sheds":{}}', '{"schema":1,"sheds":null}']) {
    store.set(displayAdjustmentsKey, saved);
    assert.equal(legacyAdjustments(storage), null);
  }
  assert.equal(legacyAdjustments({getItem() {throw new Error();}}), null);

  const draft = defaultDisplayAdjustments();
  draft.front.temperature = {mode: "factor", value: 1.1};
  draft.front.humidity = {mode: "offset", value: -2};
  draft.rear.temperature = {mode: "offset", value: 2};
  draft.rear.humidity = {mode: "factor", value: 0.5};
  assert.equal(displayValue("front", "temperature", 25), 25, "草稿尚未保存");
  store.set(displayAdjustmentsKey, JSON.stringify({schema: 1, sheds: draft}));
  assert.deepEqual(legacyAdjustments(storage), draft);
  const {saveDisplaySettings} = await server.ssrLoadModule("/src/console/backend.ts");
  globalThis.fetch = async (path, request) => {
    assert.equal(path, "/api/display-adjustments");
    assert.equal(request.method, "PUT");
    assert.deepEqual(JSON.parse(request.body), {revision: 0, sheds: draft});
    return {ok: true, json: async () => ({revision: 1, sheds: structuredClone(draft)})};
  };
  await saveDisplaySettings(draft, 0);
  assert.equal(displayValue("front", "temperature", 25).toFixed(1), "27.5");
  assert.equal(displayValue("front", "humidity", 60), 58);
  assert.equal(displayValue("rear", "temperature", 25), 27);
  assert.equal(displayValue("rear", "humidity", 60), 30);
  const before = adjustmentDraft();
  globalThis.fetch = async () => ({ok: false, status: 409, json: async () => ({message: "显示设置已改变"})});
  await assert.rejects(saveDisplaySettings(defaults, 0), /已改变/);
  applyDisplaySettings({revision: 0, sheds: defaults});
  assert.deepEqual(adjustmentDraft(), before, "存储失败不改变已应用设置");
  const invalid = defaultDisplayAdjustments(); invalid.front.temperature.value = 0;
  assert.match(adjustmentError(invalid), /大于0/);
  assert.deepEqual(adjustmentDraft(), before);
  draft.front.temperature.value = 99;
  assert.deepEqual(adjustmentDraft(), before, "保存后不保留草稿引用");

  const { shedSensorHistory, sampleMetric } = await server.ssrLoadModule("/src/console/telemetry.ts");
  const { numeric, backend } = await server.ssrLoadModule("/src/console/backend.ts");
  const { sheds } = await server.ssrLoadModule("/src/console/state.ts");
  const { frontRecipePayload } = await server.ssrLoadModule("/src/console/recipes.ts");
  const reading = {quality: "good", stale: false, values: {temperature: 25, humidity: 60}};
  const sample = {id: 1, recorded_at: "2026-11-02T00:00:00Z", devices: {
    "front.sensor1": structuredClone(reading), "rear.sensor1": structuredClone(reading),
    "front.sensor2": {quality: "offline", values: {temperature: 99, humidity: 99}},
  }};
  sample.telemetry = {devices: structuredClone(sample.devices)};
  const raw = JSON.stringify(sample), recipe = JSON.stringify(frontRecipePayload());
  const rows = computed(() => shedSensorHistory("front", [sample]));
  assert.equal(rows.value[0].sensors[0].temperature.toFixed(1), "27.5");
  assert.equal(rows.value[0].sensors[0].humidity, 58);
  assert.equal(rows.value[0].sensors[1].temperature, null);
  assert.equal(shedSensorHistory("rear", [sample])[0].sensors[0].temperature, 27);
  assert.equal(sampleMetric(sample, "front.sensor1", "temperature"), 25, "原始历史值不换算");
  assert.equal(displaySensorValue("front.sensor1", "temperature", sampleMetric(sample, "front.sensor1", "temperature")).toFixed(1), "27.5");
  assert.equal(displaySensorValue("front.valve", "opening", 25), 25);
  assert.equal(displaySensorValue("front.sensor1", "connected", false), false);
  assert.equal(displaySensorValue("rear.sensor1", "humidity", null), null);
  assert.equal(JSON.stringify(sample), raw, "查询响应/上传快照保持原值");
  Object.assign(sheds.front, {temperature: 25, humidity: 60});
  Object.assign(backend, {healthy: true, connected: true, values: {"front.sensor1": reading}});
  const {default: Realtime} = await server.ssrLoadModule("/src/views/RealtimeView.vue");
  const render = component => renderToString(createSSRApp({render: () => h(component)}));
  assert.match(await render(Realtime), /class="temperature-value">27\.5</);
  assert.match(await render(Realtime), /class="humidity-value">58\.0</);
  Object.assign(sheds.front, {temperature: null, humidity: null});
  const unavailable = await render(Realtime);
  assert.match(unavailable, /class="temperature-value">—</);
  assert.match(unavailable, /class="humidity-value">—</);
  Object.assign(sheds.front, {temperature: 25, humidity: 60});
  assert.equal(sheds.front.temperature, 25);
  assert.equal(numeric(backend.values["front.sensor1"], "temperature"), 25);
  assert.equal(JSON.stringify(frontRecipePayload()), recipe, "工艺下发值保持原值");
  applyDisplaySettings({revision: 2, sheds: defaults});
  assert.equal(rows.value[0].sensors[0].temperature, 25, "设置变化立即重绘");
  assert.match(await render(Realtime), /class="temperature-value">25\.0</);

  const click = tripleClickTrigger();
  assert.equal(click(0), false); assert.equal(click(500), false); assert.equal(click(1000), true);
  assert.equal(click(1100), false); assert.equal(click(3200), false); assert.equal(click(3500), false); assert.equal(click(4000), true);
  const slow = tripleClickTrigger();
  assert.equal(slow(0), false); assert.equal(slow(2100), false); assert.equal(slow(4200), false);
  console.log("显示调整：四项独立换算、持久化与失败回滚、实时/曲线/表格一致、原值与控制隔离、三连击时限通过。");
} finally { globalThis.fetch = originalFetch; await server.close(); }
