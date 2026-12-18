import assert from "node:assert/strict";
import { createServer } from "vite";
import { createSSRApp, h } from "vue";
import { renderToString } from "vue/server-renderer";

// 固定产品清单的展示与是否接入/在线无关；本测试不连接 API 或硬件。
const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false, watch: null } });
const originalFetch = globalThis.fetch;
globalThis.fetch = () => { throw new Error("设备总览测试禁止网络请求"); };
try {
  const { default: DevicesView } = await server.ssrLoadModule("/src/views/DevicesView.vue");
  const { backend, refreshAlarms } = await server.ssrLoadModule("/src/console/backend.ts");
  const { devices, applyEquipment } = await server.ssrLoadModule("/src/console/equipment.ts");
  const catalog = [
    ...["front", "rear"].flatMap(shed => ["一", "二", "三"].map((number, i) =>
      ({ id: `${shed}.sensor${i + 1}`, name: `温湿度传感器组${number}`, shed }))),
    { id: "front.valve", name: "电动球阀", shed: "front" },
    { id: "front.flow", name: "流量计", shed: "front" },
    { id: "front.water", name: "雾化供水电磁阀", shed: "front" },
    { id: "front.spray", name: "喷淋电磁阀", shed: "front" },
    { id: "rear.water", name: "电磁阀2", shed: "rear" },
    ...[1, 2].map(i => ({ id: `front.atomizer${i}`, name: `超声波雾化器${i}`, shed: "front" })),
    { id: "front.display", name: "LED屏", shed: "front" },
    { id: "rear.left.slow", name: "前行程开关", shed: "rear" },
    { id: "rear.left.stop", name: "行程开关2", shed: "rear" },
    { id: "rear.right.slow", name: "行程开关3", shed: "rear" },
    { id: "rear.right.stop", name: "后行程开关", shed: "rear" },
    { id: "rear.vfd1", name: "变频器", shed: "rear" },
    { id: "rear.vfd2", name: "变频器2", shed: "rear" },
  ].map(d => ({ kind: "temperature", connection: "RS-485", parent: null, shared: false,
    signal: null, protocol_hint: "", drivers: [], available_protocols: [], ...d }));
  const relayDrivers = [
    { id: "zhongsheng_8di8do_rtu", label: "中盛8路输入8路输出继电器", access: "rs485", channels: { input: [1,2,3,4,5,6,7,8], output: [1,2,3,4,5,6,7,8] } },
  ];
  const initialConfig = [
    ...catalog.map(d => ({ id: d.id, enabled: false, protocol: "", address: null })),
    { id: "front.relay3", name: "485继电器8路输入8路输出", enabled: true, protocol: "zhongsheng_8di8do_rtu", address: 9 },
  ];
  applyEquipment(catalog, initialConfig, relayDrivers);
  Object.assign(backend, { connected: true, healthy: true, simulation: false });
  const render = () => renderToString(createSSRApp({ render: () => h(DevicesView) }));
  const assertDevicesVisible = html => {
    assert.equal((html.match(/aria-label="[^"]*配置"/g) || []).length, 10);
    for (const d of catalog) {
      const shed = d.shared ? "系统" : d.shed === "front" ? "高温棚" : "低温棚";
      assert.equal(html.includes(`aria-label="${shed}${d.name}配置"`), d.kind !== "relay" && d.shed === "front", `设备分类不符：${d.id}`);
    }
    assert.ok(!html.includes("项设备"));
    assert.match(html, /role="tablist" aria-label="设备分类"/);
    assert.match(html, /aria-label="设备列表"/);
    assert.ok(!html.includes("列表分页"), "完整列表不应将设备藏到后续页");
  };
  assert.equal(devices.filter(d => d.shed === "rear").map(d => d.name).filter(n => n.includes("行程开关")).join(","), "前行程开关,后行程开关");
  assert.equal(devices.filter(d => d.shed === "rear" && d.id.startsWith("rear.vfd")).map(d => d.name).join(","), "变频器");
  let html = await render();
  assertDevicesVisible(html);
  assert.equal((html.match(/>未连通<\/span>/g) || []).length, 10);
  for (const d of devices) { d.enabled = true; d.online = false; }
  html = await render();
  assertDevicesVisible(html);
  assert.equal((html.match(/>未连通<\/span>/g) || []).length, 10);
  Object.assign(backend, { connected: false, healthy: false });
  assertDevicesVisible(await render());
  Object.assign(backend, { connected: true, healthy: true, simulation: true });
  html = await render();
  assertDevicesVisible(html);
  assert.doesNotMatch(html, /模拟|测试|待确认|待适配|预留|随485|不影响清单显示|未接入也保留/);
  assert.equal((html.match(/>连通<\/span>/g) || []).length, 0, '不得把内部模式改写成连通');
  const water = devices.find(d => d.id === "front.water");
  Object.assign(water, {signal: "output", access: {type: "electrical", module: "front.relay", channel: 1}});
  Object.assign(backend, {simulation: false, healthy: true, values: {"front.water": {quality: "good", values: {enabled: false}}}});
  assert.match(await render(), /class="connection device-connection"[^>]*>连通</);
  backend.values["front.water"].values.enabled = true;
  assert.match(await render(), /class="connection device-connection"[^>]*>连通</);
  backend.values["front.water"].stale = true;
  assert.doesNotMatch(await render(), />连通</);
  assert.doesNotMatch(await render(), /connection[^>]*unknown|>已触发<|>未触发</);
  const { default: AlarmsView } = await server.ssrLoadModule("/src/views/AlarmsView.vue");
  const { alarms } = await server.ssrLoadModule("/src/console/state.ts");
  const at = Date.now();
  globalThis.fetch = async () => new Response(JSON.stringify({items: [
    {id: 8, kind: "device_recovered", recorded_at: new Date(at + 6000).toISOString(), data: {shed: "front", device: "front.valve", device_name: "电动球阀", task_id: "t1"}},
    {id: 7, kind: "output_failure", recorded_at: new Date(at + 5000).toISOString(), data: {shed: "front", output: "front.valve", task_id: "t1", message: "高温棚电动球阀反馈持续不可用满 20 秒，自动控温暂停。"}},
    {id: 6, kind: "device_recovered", recorded_at: new Date(at + 4000).toISOString(), data: {shed: "front", device: "front.sensors", device_name: "高温棚温湿度传感器", task_id: "t1"}},
    {id: 5, kind: "sensor_loss", recorded_at: new Date(at + 3000).toISOString(), data: {shed: "front", task_id: "t1", message: "高温棚测点数据持续不完整达 60 秒，当前缺少有效湿度读数。"}},
    {id: 4, kind: "shutdown_output_executed", recorded_at: new Date(at + 2000).toISOString(), data: {shed: "front", output: "front.valve"}},
    {id: 3, kind: "shutdown_output_failed", recorded_at: new Date(at + 1000).toISOString(), data: {shed: "front", output: "front.valve"}},
    {id: 2, kind: "device_recovered", recorded_at: new Date(at).toISOString(), data: {device: "front.relay3"}},
    {id: 1, kind: "device_offline", recorded_at: new Date(at - 1000).toISOString(), data: {device: "front.relay3", quality: "offline"}},
  ]}), {status: 200});
  await refreshAlarms();
  assert.equal(alarms[0].shed, "front");
  assert.equal(alarms[0].device, "电动球阀");
  assert.equal(alarms[0].status, "已恢复");
  assert.equal(alarms[1].shed, "front");
  assert.equal(alarms[1].device, "温湿度测点");
  assert.equal(alarms[1].status, "已恢复");
  assert.equal(alarms[2].shed, "front");
  assert.equal(alarms[2].device, "电动球阀");
  assert.equal(alarms[2].status, "已恢复");
  assert.equal(alarms[3].shed, "system");
  assert.equal(alarms[3].status, "已恢复");
  assert.match(await renderToString(createSSRApp({render: () => h(AlarmsView)})), /系统 · 485继电器8路输入8路输出/);
  console.log("默认高温棚页显示 10 项设备，连接状态与输出开关独立。");
} finally {
  globalThis.fetch = originalFetch;
  await server.close();
}
