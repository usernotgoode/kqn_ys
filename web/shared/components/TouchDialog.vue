<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";

defineProps<{ titleId: string }>();
defineEmits<{ close: [] }>();
const dialog = ref<HTMLDialogElement | null>(null);

// 原生模态窗口阻止背景交互，约束键盘焦点，并在关闭后归还焦点。
onMounted(() => dialog.value?.showModal());
onBeforeUnmount(() => dialog.value?.close());
</script>

<template>
  <dialog
    ref="dialog"
    class="modal-backdrop"
    :aria-labelledby="titleId"
    @cancel.prevent="$emit('close')"
    @click.self="$emit('close')"
  >
    <slot />
  </dialog>
</template>
