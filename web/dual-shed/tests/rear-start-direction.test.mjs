import assert from 'node:assert/strict';
import { createServer } from 'vite';

const storage = new Map();
const originalStorage = globalThis.localStorage;
globalThis.localStorage = { getItem: key => storage.get(key) ?? null, setItem: (key, value) => storage.set(key, value) };
const server = await createServer({ server: { middlewareMode: true, hmr: false, watch: null } });
try {
  const { resolveRearStartContext, rearRecipePayload, saveRearSprayRecipe } = await server.ssrLoadModule('/src/console/rearSpray.ts');

  // 1. 实时后行程有车 -> 默认向前且锁定
  const onRear = resolveRearStartContext(false, true, null);
  assert.equal(onRear.defaultDirection, 'forward');
  assert.equal(onRear.lockedDirection, 'forward');
  assert.equal(onRear.positionTone, 'overtravel');
  assert.match(onRear.positionLabel, /后越位区/);

  // 2. 实时前行程有车 -> 默认向后且锁定
  const onFront = resolveRearStartContext(true, false, null);
  assert.equal(onFront.defaultDirection, 'backward');
  assert.equal(onFront.lockedDirection, 'backward');
  assert.equal(onFront.positionTone, 'overtravel');
  assert.match(onFront.positionLabel, /前越位区/);

  // 3. 上次停在后越位区（双开关均无车） -> 默认向前，允许手动改向
  const rearOver = resolveRearStartContext(false, false, {
    zone: 'rear_overtravel',
    last_direction: 'backward',
    next_direction: 'forward',
  });
  assert.equal(rearOver.defaultDirection, 'forward');
  assert.equal(rearOver.lockedDirection, null);
  assert.equal(rearOver.positionTone, 'overtravel');
  assert.match(rearOver.positionLabel, /后越位区/);

  // 4. 上次停在前越位区（双开关均无车） -> 默认向后，允许手动改向
  const frontOver = resolveRearStartContext(false, false, {
    zone: 'front_overtravel',
    last_direction: 'forward',
    next_direction: 'backward',
  });
  assert.equal(frontOver.defaultDirection, 'backward');
  assert.equal(frontOver.lockedDirection, null);
  assert.equal(frontOver.positionTone, 'overtravel');

  // 5. 两行程之间中途停机 -> 延续上次方向，允许手动改向
  const midForward = resolveRearStartContext(false, false, {
    zone: 'between',
    last_direction: 'forward',
    next_direction: 'forward',
  });
  assert.equal(midForward.defaultDirection, 'forward');
  assert.equal(midForward.lockedDirection, null);
  assert.equal(midForward.positionTone, 'normal');
  assert.match(midForward.sourceHint, /上次向前运行未到行程开关，默认继续向前/);

  const midBackward = resolveRearStartContext(false, false, {
    zone: 'between',
    last_direction: 'backward',
    next_direction: 'backward',
  });
  assert.equal(midBackward.defaultDirection, 'backward');
  assert.match(midBackward.sourceHint, /上次向后运行未到行程开关，默认继续向后/);

  // 6. 无上次运行记录 -> 默认向后，允许手动改向
  const empty = resolveRearStartContext(false, false, null);
  assert.equal(empty.defaultDirection, 'backward');
  assert.equal(empty.lockedDirection, null);
  assert.equal(empty.positionTone, 'unknown');

  // 7. 启动配方 payload 正确携带 initial_direction
  assert.equal(saveRearSprayRecipe({
    totalMinutes: 60,
    dwellMinutes: 5,
    passTimeoutMinutes: 3,
    frequency: 30,
    ballValveOpen: false,
  }), '');
  const fwdPayload = rearRecipePayload(false, 'forward');
  assert.equal(fwdPayload.motion.initial_direction, 'forward');
  const bwdPayload = rearRecipePayload(false, 'backward');
  assert.equal(bwdPayload.motion.initial_direction, 'backward');

  console.log('低温棚启动默认方向、越位区推导与手动改向载荷测试通过。');
} finally {
  globalThis.localStorage = originalStorage;
  await server.close();
}
