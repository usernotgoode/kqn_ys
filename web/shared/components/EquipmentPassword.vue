<script setup lang="ts">
import { ref } from "vue";
import TouchDialog from "./TouchDialog.vue";
import PinPad from "./PinPad.vue";
import AppIcon from "./AppIcon.vue";
withDefaults(defineProps<{ busy: boolean; error: string; title?: string; confirmLabel?: string; busyLabel?: string }>(), {
  title: "输入密码", confirmLabel: "确认并应用", busyLabel: "正在应用…",
});
const emit = defineEmits<{ confirm: [password: string]; close: []; change: [] }>();
const password = ref("");
function change(value: string) { password.value = value; emit("change"); }
function confirm() {
  if (!/^\d{6}$/.test(password.value)) return;
  const value = password.value; password.value = "";
  emit("confirm", value);
}
</script>
<template>
  <TouchDialog title-id="equipment-password-title" @close="!busy && emit('close')">
    <form class="modal equipment-password" @submit.prevent="confirm">
      <div class="section-heading"><h2 id="equipment-password-title">{{ title }}</h2><button type="button" class="icon-button" aria-label="关闭密码窗口" :disabled="busy" @click="emit('close')"><AppIcon name="close" /></button></div>
      <div class="pin-indicator" role="status" :aria-label="`已输入${password.length}位`"><i v-for="n in 6" :key="n" :class="{filled:n <= password.length}" /></div>
      <PinPad :model-value="password" :disabled="busy" @update:model-value="change" />
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
      <div class="dialog-actions"><button type="button" class="secondary" :disabled="busy" @click="emit('close')">取消</button><button class="primary" :disabled="busy || password.length !== 6">{{ busy ? busyLabel : confirmLabel }}</button></div>
    </form>
  </TouchDialog>
</template>
<style scoped>
.equipment-password { width: 360px; max-width: calc(100vw - 24px); color: var(--navy); contain: content; }
.pin-indicator { display: flex; justify-content: center; gap: 16px; padding: 16px 0 24px; }
.pin-indicator i { width: 14px; height: 14px; border: 1px solid var(--muted); border-radius: 50%; }
.pin-indicator i.filled { background: var(--blue); border-color: var(--blue); }
.equipment-password .dialog-actions { margin-top: 20px; }
.equipment-password .form-error { margin: 14px 0 0; }
</style>
