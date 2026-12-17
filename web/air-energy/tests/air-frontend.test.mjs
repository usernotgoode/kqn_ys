import assert from "node:assert/strict";
import { createServer } from "vite";
import { createSSRApp } from "vue";
import { renderToString } from "vue/server-renderer";

const server = await createServer({ optimizeDeps: { noDiscovery: true, include: [] }, server: { middlewareMode: true, hmr: false, ws: false, watch: null } });
const originalFetch = globalThis.fetch;
let requests = 0;
globalThis.fetch = async () => { requests++; throw new Error("Unexpected request"); };
try {
  const { backend, devices, isDeviceConnected } = await server.ssrLoadModule("/src/console/backend.ts");
  const { displayDevices, controlDrafts, sensorNumber, waterLevel, waterLevelState, transmitterReading, refillThresholds, validateRefillSettings, outputFeedback } = await server.ssrLoadModule("/src/console/airControls.ts");
  const { editDeviceDraft, deviceDrafts, validateDeviceDraft, resetDeviceDrafts } = await server.ssrLoadModule("/src/console/deviceDrafts.ts");
  assert.equal(displayDevices.value.length, 14);
  const { default: DevicesView } = await server.ssrLoadModule("/src/views/DevicesView.vue");
  const devicePage = await renderToString(createSSRApp(DevicesView));
  assert.match(devicePage, /role="tablist" aria-label="设备分类"/);
  for (const device of displayDevices.value) {
    assert.equal(devicePage.includes('aria-label="' + device.name + '配置"'), device.kind !== "relay", device.id);
  }
  assert.equal(Object.keys(controlDrafts).length, 6);
  assert.equal(devices.length, 0);
  assert.equal(sensorNumber("cabinet.temperature3", "temperature"), null);
  for (const value of [0, 0.19]) assert.equal(waterLevelState(value), "低水位");
  for (const value of [0.2, 0.99]) assert.equal(waterLevelState(value), "水位偏低");
  for (const value of [1, 1.2, 1.49]) assert.equal(waterLevelState(value), "中水位");
  for (const value of [1.5, 2]) assert.equal(waterLevelState(value), "高水位");
  assert.equal(waterLevelState(0.25, 0.3, 0.9, 1.6), "低水位");
  assert.equal(waterLevelState(0.6, 0.3, 0.9, 1.6), "水位偏低");
  assert.equal(waterLevelState(1.2, 0.3, 0.9, 1.6), "中水位");
  assert.equal(waterLevelState(1.6, 0.3, 0.9, 1.6), "高水位");
  for (const value of [null, -0.01, 2.01, NaN, Infinity]) assert.equal(waterLevelState(value), "");
  assert.ok(validateRefillSettings({ low: "", mid: "", high: "", delay_minutes: 2 }));
  assert.equal(validateRefillSettings({ low: 0.2, mid: 1.0, high: 1.5, delay_minutes: 2 }), "");
  for (const [low, mid, high] of [[0.5, 0.5, 1.5], [0.2, 1.5, 1.5], [0.8, 0.6, 1.5], [-0.01, 1.0, 1.5], [0.2, 1.0, 2.01], [NaN, 1.0, 1.5]]) {
    assert.ok(validateRefillSettings({ low, mid, high, delay_minutes: 2 }));
  }
  const history = await server.ssrLoadModule("/src/views/HistoryView.vue");
  const emptyChart = await renderToString(createSSRApp(history.default));
  assert.match(emptyChart, /<svg[^>]+aria-label="水箱温度曲线/);
  assert.match(emptyChart, /class="temperature-axis"/);
  assert.equal((emptyChart.match(/<line /g) || []).length, 6);
  assert.match(emptyChart, /所选时间范围内暂无温度数据/);
  assert.match(emptyChart, /近24小时/);
  const { tankSensorHistory } = await server.ssrLoadModule("/src/console/history.ts");
  const chartRows = tankSensorHistory([
    { id: 2, recorded_at: "2026-11-04T02:00:01Z", devices: { "cabinet.temperature1": { quality: "good", values: { temperature: 50 } } } },
    { id: 1, recorded_at: "2026-11-04T02:00:00Z", devices: { "cabinet.temperature1": { quality: "good", stale: true, values: { temperature: 40 } } } },
  ]);
  assert.ok(chartRows[0].at < chartRows[1].at);
  assert.equal(chartRows[0].sensors[0].temperature, null);
  assert.equal(chartRows[1].sensors[0].temperature, 50);
  assert.equal(chartRows[1].sensors[2].temperature, null);

  const source = { id: "cabinet.pump1", name: "热源泵1", kind: "pump", protocol_label: "", enabled: true,
    address: null, access: { type: "electrical", module: "cabinet.relay1", channel: 1 },
    metrics: [{ key: "running", label: "反馈", unit: null }] };
  devices.push(source);
  backend.connected = backend.healthy = backend.unlocked = true;
  backend.values = { "cabinet.pump1": { quality: "good", stale: false, values: { running: false } } };
  assert.equal(isDeviceConnected(source.id), true);
  assert.equal(outputFeedback(source.id), "关");
  const levelDevice = { ...displayDevices.value.find(device => device.id === "cabinet.pressure1"), enabled: true };
  devices.push(levelDevice);
  backend.values[levelDevice.id] = { quality: "good", values: { pressure: 1.2 } };
  assert.equal(waterLevel(levelDevice.id), null);
  backend.values[levelDevice.id].values = { level: 1, pressure: 1.5 };
  assert.equal(waterLevel(levelDevice.id), 1);
  backend.values[levelDevice.id].values = { level: null, pressure: 1.5 };
  assert.equal(waterLevel(levelDevice.id), null);
  for (const value of [-0.01, 2.01, NaN, Infinity]) {
    backend.values[levelDevice.id].values = { level: value };
    assert.equal(waterLevel(levelDevice.id), null);
  }
  backend.values[levelDevice.id] = { quality: "good", values: { measurement: 7.5, unit_code: 5, decimals: 2 } };
  assert.equal(transmitterReading(levelDevice.id), "7.50 kPa");
  assert.equal(waterLevel(levelDevice.id), null);
  const { default: RealtimeView } = await server.ssrLoadModule("/src/views/RealtimeView.vue");
  const tankPage = await renderToString(createSSRApp(RealtimeView));
  assert.match(tankPage, /仪表 7.50 kPa/);
  assert.doesNotMatch(tankPage, /低水位/);
  assert.match(tankPage, /air-tank-fault/);
  const reading = backend.values[levelDevice.id];
  reading.values = { measurement: 0.01, unit_code: 3, decimals: 3 };
  const mpaPage = await renderToString(createSSRApp(RealtimeView));
  assert.match(mpaPage, /aria-label="1号水箱水位连通"[^>]*><\/i><b>1\.00<\/b>/);
  assert.match(mpaPage, /data-level-state="中水位"/);
  // 验证新版控件结构：3个补水阀有控制方式下拉；两台循环泵无模式下拉、仅单开关；净水器仅只读显示状态、无模式下拉且无开关
  assert.equal((mpaPage.match(/控制方式"/g) || []).length, 3);
  assert.match(mpaPage, /aria-label="热源循环泵手动开关"/);
  assert.match(mpaPage, /aria-label="热水循环泵手动开关"/);
  assert.doesNotMatch(mpaPage, /aria-label="热源循环泵控制方式"/);
  assert.doesNotMatch(mpaPage, /aria-label="热水循环泵控制方式"/);
  assert.doesNotMatch(mpaPage, /aria-label="净水器控制方式"/);
  assert.doesNotMatch(mpaPage, /aria-label="净水器手动开关"/);
  assert.match(mpaPage, /aria-label="净水器实际反馈"/);
  assert.match(mpaPage, /液位正常/);
  assert.equal(transmitterReading(levelDevice.id), "0.010 MPa");
  assert.equal(reading.values.level, undefined);
  for (const [pressure, expected] of [[0, "0.00"], [0.009, "0.90"], [0.012, "1.20"], [0.015, "1.50"],
    [0.020, "2.00"], [0.021, null], [-0.001, null], [NaN, null], [Infinity, null]]) {
    reading.values.measurement = pressure;
    assert.equal(waterLevel(levelDevice.id)?.toFixed(2) ?? null, expected);
  }
  reading.values = { measurement: 0.01, unit_code: 3, decimals: 4 };
  assert.equal(waterLevel(levelDevice.id), null);
  reading.values.decimals = 3;
  reading.quality = "offline";
  assert.equal(waterLevel(levelDevice.id), null);
  reading.quality = "good";
  backend.values[levelDevice.id].stale = true;
  assert.equal(transmitterReading(levelDevice.id), null);
  assert.equal(waterLevel(levelDevice.id), null);
  const before = JSON.stringify(backend.values);
  controlDrafts[source.id].mode = "manual";
  controlDrafts[source.id].enabled = true;
  assert.equal(outputFeedback(source.id), "关");
  assert.equal(JSON.stringify(backend.values), before);
  backend.values[source.id].stale = true;
  assert.equal(isDeviceConnected(source.id), false);
  assert.equal(outputFeedback(source.id), "—");
  backend.values[source.id].stale = false;
  backend.healthy = false;
  assert.equal(isDeviceConnected(source.id), false);

  const relay1 = { id: "cabinet.relay1", name: "继电器1", kind: "relay", protocol: "pqw_8do_rtu", protocol_label: "品全微8路输出继电器",
    enabled: true, address: 10, access: { type: "rs485", bus: "primary" }, io_channels: { input: [], output: [1,2,3,4,5,6,7,8] }, metrics: [] };
  devices.push(relay1);
  const other = displayDevices.value.find(device => device.id === "cabinet.hotPump1");
  const draft = editDeviceDraft(other);
  draft.module = "cabinet.relay1";
  draft.channel = 1;
  assert.match(validateDeviceDraft(other.id, draft), /占用/);
  draft.channel = 7;
  assert.equal(validateDeviceDraft(other.id, draft), "");
  deviceDrafts[other.id] = { ...draft };
  const reopened = editDeviceDraft(other);
  reopened.channel = 8;
  assert.equal(deviceDrafts[other.id].channel, 7);
  assert.equal(source.access.channel, 1);
  assert.equal(devices.length, 3);
  const { applyTankSettings, tankSettings } = await server.ssrLoadModule("/src/console/tankState.ts");
  applyTankSettings({ tank_id: 1, low: 0.2, mid: 1, high: 1.5, delay_minutes: 2, mode: "manual", device_mode: "manual", revision: 2 });
  applyTankSettings({ tank_id: 1, low: 0.1, mid: .9, high: 1.4, delay_minutes: 5, mode: "auto", device_mode: "auto", revision: 1 });
  assert.equal(tankSettings[1].mid, 1);
  assert.equal(tankSettings[1].revision, 2);
  resetDeviceDrafts();
  assert.equal(controlDrafts[source.id].mode, "manual");
  assert.equal(controlDrafts[source.id].enabled, true);
  assert.equal(Object.keys(deviceDrafts).length, 0);
  assert.deepEqual({ ...refillThresholds["cabinet.valve1"] }, { low: 0.2, mid: 1, high: 1.5, start: 1, stop: 1.5, delay_minutes: 2 });
  assert.equal(requests, 0);
  console.log("空气能水位/补水参数、空曲线、反馈隔离、版本保护及配置保留回归通过");
} finally {
  globalThis.fetch = originalFetch;
  await server.close();
}
