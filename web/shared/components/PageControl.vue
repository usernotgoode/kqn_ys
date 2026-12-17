<script setup lang="ts">
import { computed } from "vue";
const props = defineProps<{
  modelValue: number;
  pages: number;
  total: number;
  pageSize?: number;
}>();
const emit = defineEmits<{ "update:modelValue": [value: number] }>();
const current = computed(() =>
  Math.max(1, Math.min(props.modelValue, props.pages)),
);
function change(event: Event) {
  emit("update:modelValue", Number((event.target as HTMLSelectElement).value));
}
</script>
<template>
  <div v-if="total" class="page-control">
    <span>{{
      pageSize
        ? `${(current - 1) * pageSize + 1}–${Math.min(current * pageSize, total)} / `
        : ""
    }}共 {{ total }} 条</span>
    <nav aria-label="列表分页">
      <button
        class="secondary"
        :disabled="current <= 1"
        @click="emit('update:modelValue', current - 1)"
      >
        上一页
      </button>
      <label class="page-select">
        <span class="sr-only">页码</span>
        <select :value="current" aria-label="页码" @change="change">
          <option v-for="n in pages" :key="n" :value="n">第 {{ n }} 页</option>
        </select>
      </label>
      <span class="page-count">共 {{ pages }} 页</span>
      <button
        class="secondary"
        :disabled="current >= pages"
        @click="emit('update:modelValue', current + 1)"
      >
        下一页
      </button>
    </nav>
  </div>
</template>
