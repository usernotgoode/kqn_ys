import assert from "node:assert/strict";
import { createServer } from "vite";
import { createSSRApp, h } from "vue";
import { renderToString } from "vue/server-renderer";

const server = await createServer({server: {middlewareMode: true, hmr: false, watch: null}});
const originalFetch = globalThis.fetch;
try {
  const {backend, saveDevice, PasswordRequired} = await server.ssrLoadModule("/src/console/backend.ts");
  const row = {id: "front.sensor1", enabled: false, protocol: "reference_th_rtu", address: 50,
    access: {type: "rs485", bus: "primary", baudrate: 9600, bytesize: 8, parity: "N", stopbits: 1}};
  const catalog = [{id: row.id, name: "温湿度传感器组一", kind: "temperature", shed: "front", shared: false,
    signal: null, access_methods: ["rs485"], protocol_hint: "", drivers: [], available_protocols: []}];
  Object.assign(backend, {revision: 1, maintenance: false, configuration: [row], catalog});
  const calls = [];
  let revision = 1, maintenance = false, recent = false;
  globalThis.fetch = async (url, init) => {
    const path = url.replace("/api/", "").split("?")[0];
    const body = init.body ? JSON.parse(init.body) : null;
    calls.push({path, body});
    let result;
    if (path === "equipment" && init.method === "POST") {
      if (!("password" in body) && !recent) return new Response(JSON.stringify({code: "password_required", message: "请重新输入密码。"}), {status: 403});
      if ("password" in body && body.password !== "123456") return new Response(JSON.stringify({message: "密码不正确。"}), {status: 403});
      recent = true; result = {revision: 2};
    } else if (path === "commands") {
      assert.ok(!("password" in body));
      if (body.action === "enter_maintenance") maintenance = true;
      if (body.action === "exit_maintenance") maintenance = false;
      if (body.action === "activate_configuration") revision = 2;
      result = {...body, status: "executed", result: {}};
    } else if (path === "equipment") result = {revision, devices: [row], catalog, simulation: true};
    else if (path === "status") result = {healthy: true, unlocked: true, csrf_token: "token", state: {
      sheds: {}, outputs: {}, devices: {}, maintenance, configuration_revision: revision}};
    else throw new Error(`Unexpected request ${path}`);
    return new Response(JSON.stringify(result), {status: 200});
  };
  await assert.rejects(saveDevice(row, 1), PasswordRequired);
  assert.equal(calls.length, 1); calls.splice(0);
  await assert.rejects(saveDevice(row, 1, "000000"), /密码不正确/);
  assert.equal(calls.length, 1, "密码错误不进入维护/激活流程");
  calls.splice(0);
  await saveDevice(row, 1, "123456");
  assert.deepEqual(calls.filter(c => c.path === "commands").map(c => c.body.action), ["activate_configuration"]);
  assert.equal(calls.find(c => c.path === "equipment" && c.body).body.password, "123456");
  assert.ok(!JSON.stringify(calls.filter(c => c.path === "commands")).includes("123456"));
  assert.ok(!("password" in backend.configuration[0]));
  calls.splice(0);
  await saveDevice(row, 2);
  assert.ok(!("password" in calls.find(c => c.path === "equipment" && c.body).body));
  const {default: Password} = await server.ssrLoadModule("@ihmeng/touch-ui/components/EquipmentPassword.vue");
  const html = await renderToString(createSSRApp({render: () => h(Password, {busy: false, error: "密码不正确。"})}));
  assert.match(html, /输入密码/); assert.match(html, /已输入0位/); assert.match(html, /密码不正确/);
  assert.match(html, /disabled[^>]*>确认并应用/);
  assert.doesNotMatch(html, /type="text"|123456/);
  console.log("设备密码确认：错误不保存/维护/应用，密码不进入命令/配置，正确后按原流程激活，密码窗口遮蔽通过。");
} finally {globalThis.fetch = originalFetch; await server.close();}
