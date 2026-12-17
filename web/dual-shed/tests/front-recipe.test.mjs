import assert from "node:assert/strict";
import { createServer } from "vite";
const data = new Map();
const original = globalThis.localStorage;
globalThis.localStorage = { getItem: key => data.get(key) ?? null, setItem: (key, value) => data.set(key, value) };
const server = await createServer({ server: { middlewareMode: true, hmr: false, watch: null } });
try {
  const { autoRecipe, humidityLimits, coolingTarget, saveRecipe, frontRecipePayload } = await server.ssrLoadModule("/src/console/recipes.ts");
  assert.deepEqual(autoRecipe.map(p => p.hours), [4, 16, 4]);
  assert.equal(autoRecipe[0].temperature, 50);
  assert.equal(humidityLimits.lower, 90);
  assert.equal(coolingTarget.temperature, 20);
  assert.ok(!("upper" in humidityLimits));
  const before = JSON.stringify(autoRecipe);
  assert.match(saveRecipe(autoRecipe, humidityLimits, -1), /不能小于0/);
  assert.match(saveRecipe(autoRecipe, humidityLimits, 50), /低于最高目标温度/);
  assert.match(saveRecipe(autoRecipe, { lower: 101 }, 20), /目标湿度/);
  assert.equal(JSON.stringify(autoRecipe), before);
  assert.equal(data.size, 0);
  assert.equal(saveRecipe(autoRecipe, { lower: 88 }, 22), "");
  const stored = JSON.parse(data.get("curing-ui-front-recipe-v3"));
  assert.deepEqual(stored, {
    hours: [4, 16, 4],
    maximumTemperature: 50,
    targetCoolingTemperature: 22,
    humidityLower: 88,
    atomizers: {
      a: { runMinutes: 5, stopMinutes: 5 },
      b: { runMinutes: 5, stopMinutes: 5 },
      spray: { runMinutes: 5, stopMinutes: 5 },
    },
  });
  const payload = frontRecipePayload();
  assert.deepEqual(payload.thermal, { maximum_temperature: 50, target_cooling_temperature: 22 });
  assert.deepEqual(payload.humidity, { lower: 88 });
  assert.deepEqual(payload.atomizers, stored.atomizers);
  assert.ok(!("switching" in payload), "前端不暴露也不提交防抖参数");
  assert.equal(payload.stages.reduce((sum, p) => sum + p.duration_seconds, 0), 86400);
  assert.ok(payload.stages.every(p => !("temperature" in p)));
  console.log("高温棚默认值、目标降温温度、目标湿度、隐藏防抖及启动载荷验证通过");
} finally {
  await server.close();
  globalThis.localStorage = original;
}
