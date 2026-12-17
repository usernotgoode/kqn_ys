<script setup lang="ts">
const props = defineProps<{ modelValue: string; disabled?: boolean }>();
const emit = defineEmits<{ "update:modelValue": [value: string] }>();
const keys = ["1", "2", "3", "4", "5", "6", "7", "8", "9", "清空", "0", "退格"] as const;
let handledByPointer = false;

function apply(key: string) {
  if (props.disabled) return;
  emit(
    "update:modelValue",
    key === "清空"
      ? ""
      : key === "退格"
        ? props.modelValue.slice(0, -1)
        : (props.modelValue + key).slice(0, 6),
  );
}

function onPointerDown(key: string, event: PointerEvent) {
  if (props.disabled || (event.pointerType === "mouse" && event.button !== 0)) return;
  handledByPointer = true;
  apply(key);
}

function onClick(key: string, event: MouseEvent) {
  if (handledByPointer && event.detail !== 0) {
    handledByPointer = false;
    return;
  }
  handledByPointer = false;
  apply(key);
}
</script>
<template>
  <div class="pin-pad">
    <button
      v-for="key in keys"
      :key="key"
      :disabled="disabled"
      type="button"
      :aria-label="key"
      @pointerdown="onPointerDown(key, $event)"
      @click="onClick(key, $event)"
    >
      {{ key }}
    </button>
  </div>
</template>
