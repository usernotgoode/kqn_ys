import assert from "node:assert/strict";
import { createServer } from "vite";
import { createSSRApp, h } from "vue";
import { renderToString } from "vue/server-renderer";

const server = await createServer({ server: { middlewareMode: true, hmr: false, watch: null } });
const originalFetch = globalThis.fetch;
globalThis.fetch = () => { throw new Error("禁止网络请求"); };
try {
  const { default: Fields } = await server.ssrLoadModule("/src/components/DeviceAccessFields.vue");
  const { devices, defaultAccess, bindingConflict, endpointLabel } = await server.ssrLoadModule("/src/console/equipment.ts");
  const device = { id: "front.sensor1", kind: "temperature", access_methods: ["rs485", "tcp"], drivers: [
    { id: "reference_th_rtu", label: "兆泰盛温湿度", access: "rs485" },
    { id: "reference_th_rtu_tcp", label: "兆泰盛温湿度（RTU透传）", access: "tcp" },
    { id: "simulated", label: "默认", access: "rs485" },
  ] };
  const row = { id: device.id, enabled: true, protocol: "reference_th_rtu", address: 1, access: defaultAccess("rs485") };
  const render = (device, modelValue) => renderToString(createSSRApp({ render: () => h(Fields, { device, modelValue, disabled: false }) }));
  let html = await render(device, row);
  assert.doesNotMatch(html, /波特率|数据位|校验位|停止位/); assert.match(html, /设备地址/);
  assert.doesNotMatch(html, /IP 地址|RTU透传|默认|simulated/);
  assert.match(html, /value="primary"[^>]*>串口1/);
  assert.match(html, /value="secondary"[^>]*>串口2/);
  row.access.bus = "secondary";
  html = await render(device, row);
  assert.match(html, /value="secondary"[^>]*\bselected\b[^>]*>串口2/);
  row.access = defaultAccess("tcp"); row.protocol = "reference_th_rtu_tcp";
  html = await render(device, row);
  assert.match(html, /IP 地址/); assert.match(html, /端口/); assert.match(html, /RTU透传/);
  assert.doesNotMatch(html, /波特率|数据位|停止位/);
  devices.push({ id: "relay.1", kind: "relay", name: "继电器1", enabled: true, protocol: "pqw_8do_rtu", io_channels: { input: [], output: [1,2,3,4,5,6,7,8] }, access: defaultAccess("rs485") });
  devices.push({ id: "relay.2", kind: "relay", name: "继电器2", enabled: true, protocol: "zhongsheng_4di4do_rtu", io_channels: { input: [1,2,3,4], output: [1,2,3,4] }, access: defaultAccess("rs485") });
  devices.push({ id: "relay.3", kind: "relay", name: "继电器3", enabled: true, protocol: "zhongsheng_8di8do_rtu", io_channels: { input: [1,2,3,4,5,6,7,8], output: [1,2,3,4,5,6,7,8] }, access: defaultAccess("rs485") });
  row.access = defaultAccess("electrical"); row.protocol = ""; row.address = null;
  for (const signal of ["input", "output"]) {
    row.access.module = signal === "input" ? "relay.2" : "relay.1";
    html = await render({ ...device, kind: signal === "input" ? "switch" : "solenoid", signal, access_methods: ["electrical"] }, row);
    assert.match(html, signal === "input" ? />A1</ : />B1</);
    if (signal === "input") {
      assert.doesNotMatch(html, />A[5-8]</);
      // 8路纯输出继电器不包含输入口，不应出现在输入设备候选继电器中
      assert.doesNotMatch(html, /value="relay\.1"[^>]*>继电器1</);
    }
    assert.match(html, /继电器/); assert.doesNotMatch(html, /控制模块|关联设备/);
    assert.ok(html.includes(signal === "input" ? "输入通道" : "输出通道"));
    assert.doesNotMatch(html, /设备地址|波特率|IP 地址|<option value="reference/);
  }
  devices.push({ id: "front.water", name: "雾化供水电磁阀", signal: "output", enabled: false, access: { type: "electrical", module: "relay.3", channel: 1 } });
  row.access = { type: "electrical", module: "relay.3", channel: 1 };
  assert.match(bindingConflict(row, "output"), /B1.*雾化供水电磁阀/);
  assert.equal(bindingConflict(row, "input"), "");
  html = await render({ ...device, signal: "output", access_methods: ["electrical"] }, row);
  assert.match(html, /disabled[^>]*>B1 · 雾化供水电磁阀已占用/);
  assert.match(html, />B8</);
  assert.equal(endpointLabel({ ...row, signal: "output" }), "B1 输出");
  assert.equal(endpointLabel({ ...row, signal: "input" }), "A1 输入");
  // 继电器编辑表单：显示继电器名称、设备型号与自动计算的接口规格
  const relayDrivers = [
    { id: "pqw_8do_rtu", label: "品全微8路输出继电器", access: "rs485", channels: { input: [], output: [1,2,3,4,5,6,7,8] } },
    { id: "zhongsheng_4di4do_rtu", label: "中盛4路输入4路输出继电器", access: "rs485", channels: { input: [1,2,3,4], output: [1,2,3,4] } },
    { id: "zhongsheng_8di8do_rtu", label: "中盛8路输入8路输出继电器", access: "rs485", channels: { input: [1,2,3,4,5,6,7,8], output: [1,2,3,4,5,6,7,8] } },
  ];
  const { relayDrivers: storeRelayDrivers } = await server.ssrLoadModule("/src/console/equipment.ts");
  storeRelayDrivers.splice(0, storeRelayDrivers.length, ...relayDrivers);
  const relayDevice = { id: "relay.new", name: "主柜继电器", kind: "relay", access_methods: ["rs485"], drivers: relayDrivers };
  const relayRow = { id: "relay.new", name: "主柜继电器", enabled: true, protocol: "zhongsheng_8di8do_rtu", address: 9, access: defaultAccess("rs485") };
  const relayHtml = await render(relayDevice, relayRow);
  assert.match(relayHtml, /继电器名称/);
  assert.match(relayHtml, /设备型号/);
  assert.match(relayHtml, /8路输入（A1–A8） · 8路输出（B1–B8）/);
  assert.doesNotMatch(html, /模拟|测试|待确认|待适配|预留|随485/);
  const display = { id: "front.display", kind: "display", access_methods: ["rs485"], drivers: [
    { id: "zhongliang_float_rtu", label: "中量科技 · Float/CDAB", temperature_register: true, humidity_register: true },
    { id: "zhongliang_font_serial", label: "中量科技 · 自定义字库", display_zones: true },
  ] };
  const ledRow = { id: display.id, enabled: true, protocol: "zhongliang_float_rtu", address: 10,
    access: { ...defaultAccess("rs485"), temperature_register: 14, humidity_register: 16 } };
  html = await render(display, ledRow);
  assert.match(html, /高温温度寄存器/);
  assert.match(html, /value="14"/);
  assert.match(html, /高温湿度寄存器/);
  assert.match(html, /value="16"/);
  assert.doesNotMatch(html, /分区号/);
  ledRow.protocol = "zhongliang_font_serial";
  html = await render(display, ledRow);
  assert.match(html, /高温棚读数分区号/);
  assert.doesNotMatch(html, /高温温度寄存器|高温湿度寄存器/);
  delete ledRow.access.humidity_register;
  ledRow.protocol = "zhongliang_float_rtu";
  html = await render(display, ledRow);
  assert.match(html, /高温湿度寄存器/); assert.doesNotMatch(html, /value="16"/);
  console.log("设备表单：串口、TCP、通道与LED协议独立字段通过；未发送网络请求。");
} finally { globalThis.fetch = originalFetch; await server.close(); }
