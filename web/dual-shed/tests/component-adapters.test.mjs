import assert from "node:assert/strict";
import { createServer } from "vite";
import { createSSRApp, h } from "vue";
import { renderToString } from "vue/server-renderer";

const server = await createServer({ server: { middlewareMode: true, hmr: false, watch: null } });
const render = (component, props, slots) => renderToString(createSSRApp({
  render: () => h(component, props, slots),
}));

try {
  const sharedCases = [
    ["AppIcon", { name: "gear", class: "adapter-icon" }, /<svg[^>]+adapter-icon[\s\S]+<path d="M10 2/],
    ["CompanyLogo", {}, /<img[^>]+company-logo[^>]+alt="艾环梦公司标志"/],
    ["PinPad", { modelValue: "12", disabled: true }, /<button[^>]+disabled[^>]+aria-label="1"/],
    ["PageControl", { modelValue: 2, pages: 3, total: 17, pageSize: 8 }, /9–16 \/ 共 17 条/],
    ["EquipmentPassword", { busy: false, error: "密码不正确。", confirmLabel: "确认" }, /密码不正确。[\s\S]+disabled[^>]*>确认/],
    ["TouchDialog", { titleId: "adapter-title" }, /aria-labelledby="adapter-title"[\s\S]+窗口内容/],
    ["TouchInput", { locked: true }, /<!---->/],
  ];
  for (const [name, props, expected] of sharedCases) {
    const { default: shared } = await server.ssrLoadModule(`@ihmeng/touch-ui/components/${name}.vue`);
    const slots = { default: () => h("p", "窗口内容") };
    assert.match(await render(shared, props, slots), expected, `${name}保留参数、属性及插槽`);
  }
  const { default: LockScreen } = await server.ssrLoadModule("/src/components/LockScreen.vue");
  const { default: SharedLock } = await server.ssrLoadModule("@ihmeng/touch-ui/components/LockScreen.vue");
  const lockProps = { now: new Date("2026-12-06T12:00:00Z") };
  assert.ok((await render(LockScreen, lockProps)).includes("售后电话"));
  const sharedHtml = await render(SharedLock, { ...lockProps, name: "控制屏", logoMode: "dual", authenticate: async () => {}, errorMessage: String });
  const prev = { render: LockScreen.render, ssrRender: LockScreen.ssrRender };
  try {
    LockScreen.render = () => null;
    LockScreen.ssrRender = () => {};
    assert.equal(await render(SharedLock, { ...lockProps, name: "控制屏", logoMode: "dual", authenticate: async () => {}, errorMessage: String }), sharedHtml);
  } finally {
    Object.assign(LockScreen, prev);
  }
  console.log("公共组件与本地业务适配：渲染、参数/属性/插槽及热更新隔离通过。");
} finally {
  await server.close();
}
