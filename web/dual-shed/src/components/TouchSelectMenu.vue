<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, shallowRef } from "vue";

// 保留 select 的 Vue 绑定和表单行为，用网页内选项替代桌面窗口系统的原生弹层。
const select = shallowRef<HTMLSelectElement | null>(null);
const menu = ref<HTMLDialogElement | null>(null);
const options = shallowRef<HTMLOptionElement[]>([]);
const position = ref<Record<string, string>>({});
let observer: MutationObserver | undefined;

function source(event: Event) {
  const field = event.target;
  return field instanceof HTMLSelectElement && !field.multiple && field.size <= 1 && !field.matches(":disabled") ? field : null;
}
function close() {
  observer?.disconnect();
  menu.value?.close();
  select.value = null;
  options.value = [];
}
function open(field: HTMLSelectElement) {
  if (!menu.value || menu.value.open) return;
  select.value = field;
  options.value = Array.from(field.options);
  const box = field.getBoundingClientRect();
  const below = window.innerHeight - box.bottom - 8;
  const above = box.top - 8;
  const upwards = below < Math.min(field.length * 48 + 12, 280) && above > below;
  const width = Math.min(Math.max(box.width, 180), window.innerWidth - 16);
  position.value = {
    left: Math.max(8, Math.min(box.left, window.innerWidth - width - 8)) + "px",
    width: width + "px", maxHeight: Math.max(48, upwards ? above : below) + "px",
    ...(upwards ? { bottom: window.innerHeight - box.top + "px" } : { top: box.bottom + "px" }),
  };
  field.focus({ preventScroll: true });
  menu.value.showModal();
  observer = new MutationObserver(() => { options.value = Array.from(field.options); });
  observer.observe(field, { childList: true, attributes: true, characterData: true, subtree: true });
  nextTick(() => {
    const selected = menu.value?.querySelector<HTMLButtonElement>('button[aria-selected="true"]:enabled');
    (selected ?? menu.value?.querySelector<HTMLButtonElement>("button:enabled"))?.focus();
  });
}
function preventNative(event: MouseEvent) {
  if (event.button === 0 && source(event)) event.preventDefault();
}
function click(event: MouseEvent) {
  const field = source(event);
  if (field && event.button === 0) { event.preventDefault(); open(field); }
}
function key(event: KeyboardEvent) {
  const field = source(event);
  if (field && (["Enter", " ", "F4"].includes(event.key) || (event.altKey && event.key === "ArrowDown"))) {
    event.preventDefault();
    open(field);
  }
}
function move(event: KeyboardEvent) {
  const items = Array.from(menu.value?.querySelectorAll<HTMLButtonElement>("button:enabled") ?? []);
  const index = items.indexOf(document.activeElement as HTMLButtonElement);
  const next = { ArrowDown: Math.min(items.length - 1, index + 1), ArrowUp: Math.max(0, index - 1),
    Home: 0, End: items.length - 1 }[event.key];
  if (next !== undefined) { event.preventDefault(); items[next]?.focus(); }
}
function choose(option: HTMLOptionElement) {
  const field = select.value;
  close();
  if (!field?.isConnected || !field.getClientRects().length || field.matches(":disabled") || option.closest("select") !== field ||
      option.matches(":disabled") || field.selectedIndex === option.index) return;
  field.selectedIndex = option.index;
  field.dispatchEvent(new Event("input", { bubbles: true }));
  field.dispatchEvent(new Event("change", { bubbles: true }));
}
onMounted(() => {
  document.addEventListener("mousedown", preventNative, true);
  document.addEventListener("pointerdown", preventNative, true);
  document.addEventListener("click", click, true);
  document.addEventListener("keydown", key, true);
  window.addEventListener("resize", close);
});
onBeforeUnmount(() => {
  close();
  document.removeEventListener("mousedown", preventNative, true);
  document.removeEventListener("pointerdown", preventNative, true);
  document.removeEventListener("click", click, true);
  document.removeEventListener("keydown", key, true);
  window.removeEventListener("resize", close);
});
</script>
<template>
  <dialog ref="menu" class="touch-select-menu" :style="position" aria-label="选择选项" @cancel.prevent="close"
    @click.self="close" @keydown="move">
    <div role="listbox" :aria-label="select?.getAttribute('aria-label') || '选项'">
      <button v-for="(option, index) in options" :key="index" type="button" role="option"
        :disabled="option.matches(':disabled')" :aria-selected="option.selected" @click="choose(option)">
        <span>{{ option.label }}</span><span v-if="option.selected" aria-hidden="true">✓</span>
      </button>
      <span v-if="!options.length">暂无选项</span>
    </div>
  </dialog>
</template>
<style scoped>
.touch-select-menu { position: fixed; inset: auto; margin: 0; box-sizing: border-box; padding: 4px;
  overflow: auto; overscroll-behavior: contain; border: 1px solid var(--line); border-radius: 6px;
  background: white; color: var(--navy); box-shadow: 0 6px 22px #24374630; }
.touch-select-menu::backdrop { background: transparent; }
.touch-select-menu button { display: flex; justify-content: space-between; align-items: center; gap: 8px;
  width: 100%; min-height: 48px; height: auto; padding: 8px 12px; text-align: left;
  border: 0; border-radius: 4px; background: transparent; color: inherit; overflow-wrap: anywhere; }
.touch-select-menu button[aria-selected="true"] { color: var(--blue-ink); background: #e8f1f6; }
.touch-select-menu button:disabled { opacity: .5; }
</style>
