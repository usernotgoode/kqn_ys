import assert from "node:assert/strict";
import { createServer } from "vite";

const server = await createServer({ server: { middlewareMode: true, hmr: false, watch: null } });
try {
  const { messageOf } = await server.ssrLoadModule("/src/console/backend.ts");
  assert.equal(messageOf(new Error("配置已被修改，请重新载入")), "配置已被修改，请重新载入");
  for (const error of [new TypeError("Failed to fetch"), new SyntaxError("Unexpected end of JSON input")]) {
    assert.equal(messageOf(error), "服务连接异常，请稍后重试");
  }
  assert.equal(messageOf(new DOMException("signal timed out", "TimeoutError")), "请求超时，请重试");
  assert.equal(messageOf(new DOMException("The operation was aborted", "AbortError")), "请求超时，请重试");
  assert.equal(messageOf(new Error("Internal Server Error")), "操作失败，请重试");
  assert.equal(messageOf(undefined), "操作失败，请重试");
  console.log("操作错误文案回归通过（业务、网络、超时、解析及未知异常）。");
} finally {
  await server.close();
}
