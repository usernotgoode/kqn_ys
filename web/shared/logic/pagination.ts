import { computed, ref, watch, type Ref } from "vue";
// 各页面按可视区域指定页大小；可选择保留后台刷新前的页码。
export function usePagination<T>(items: Ref<T[]>, size = 4, resetOnChange = true) {
  const page = ref(1);
  const pages = computed(() =>
    Math.max(1, Math.ceil(items.value.length / size)),
  );
  const rows = computed(() =>
    items.value.slice((page.value - 1) * size, page.value * size),
  );
  watch(items, () => {
    page.value = resetOnChange ? 1 : Math.min(page.value, pages.value);
  });
  return { page, pages, rows };
}
