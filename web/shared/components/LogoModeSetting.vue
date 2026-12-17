<script setup lang="ts">
import { ref } from "vue";
import type { LogoMode } from "../logic/logoPreference";

const props = defineProps<{ mode: LogoMode; save: (value: LogoMode) => string }>();
const emit = defineEmits<{ saved: [] }>();
const error = ref("");
function change(event: Event) {
  const select = event.target as HTMLSelectElement;
  error.value = props.save(select.value as LogoMode);
  if (error.value) select.value = props.mode;
  else emit("saved");
}
</script>

<template>
  <div class="logo-mode-setting">
    <label class="logo-mode-field">
      <strong>Logo显示</strong>
      <select :value="mode" aria-label="Logo显示" data-touch-native @change="change">
        <option value="single">单Logo（艾环梦）</option>
        <option value="dual">双Logo（东风＋艾环梦）</option>
      </select>
    </label>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
  </div>
</template>

<style scoped>
.logo-mode-field { display: grid; grid-template-columns: 120px minmax(0, 1fr); align-items: center; gap: 20px; }
.logo-mode-field strong { font-size: 16px; font-weight: 400; }
.logo-mode-field select { min-width: 0; width: 100%; }
.form-error { margin: 8px 0 0; color: var(--danger); }
@media (max-width: 760px) {
  .logo-mode-field { grid-template-columns: 1fr; gap: 8px; }
}
</style>
