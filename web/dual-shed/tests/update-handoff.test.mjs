import assert from "node:assert/strict";
import { createServer } from "vite";

const server = await createServer({ optimizeDeps: { noDiscovery: true, include: [] },
  server: { middlewareMode: true, hmr: false, watch: null } });
try {
  const { installResult } = await server.ssrLoadModule("/src/console/updateHandoff.ts");
  const request = { requestId: "install-one", version: "2.0" };
  const success = { available: true, operation: "install", request_id: "install-one", phase: "succeeded",
    target_version: "2.0", installed_version: "2.0", version: "2.0", busy: false, updating: false, recovery_required: false };
  assert.equal(installResult(request, success), "succeeded");
  for (const delta of [{available: false}, {operation: "check"}, {request_id: "previous"},
    {phase: "verifying"}, {installed_version: null}, {version: "1.0"}, {target_version: "3.0"},
    {busy: true}, {updating: true}, {recovery_required: true}]) {
    assert.equal(installResult(request, {...success, ...delta}), "waiting", JSON.stringify(delta));
  }
  assert.equal(installResult(request, {...success, phase: "failed", recovery_required: true}), "failed");
  const { createUpdateClient } = await server.ssrLoadModule("@ihmeng/touch-ui/logic/softwareUpdate");
  async function resume(status) {
    const client = createUpdateClient("isolated-install", { read: async () => status });
    await client.resumeInstall();
    return client.updateHandoff.value;
  }
  assert.equal(await resume(success), null);
  assert.deepEqual(await resume({...success, busy: true, updating: true, phase: "verifying"}), request);
  assert.equal(await resume({...success, operation: "check", phase: "current"}), null);
  assert.equal(await resume({...success, rebooted_after_install: true}), null);
  assert.equal(await resume({...success, version: "1.0"}), null);
  assert.equal(await resume({...success, phase: "failed", recovery_required: true}), null);
  console.log("安装结果与本次请求、版本和恢复状态校验通过。");
} finally { await server.close(); }
