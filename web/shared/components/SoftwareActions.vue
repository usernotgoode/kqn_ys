<script setup lang="ts">
import { ref } from "vue";
import AppIcon from "./AppIcon.vue";
import TouchDialog from "./TouchDialog.vue";

const props = defineProps<{ logout: () => Promise<unknown>; exitDescription: string }>();
const emit = defineEmits<{ exited: [message: string] }>();
const dialog = ref<"update" | "exit" | null>(null);
const exiting = ref(false);
function closeDialog() { dialog.value = null; }
async function exitSoftware() {
  if (exiting.value) return;
  exiting.value = true;
  let message = "已锁屏，可关闭当前页面";
  try { await props.logout(); }
  catch { message = "本机已锁屏，服务端会话注销未确认"; }
  emit("exited", message);
  window.close();
}
</script>
<template>
  <div class="version-actions">
    <button class="primary" @click="dialog = 'update'">检查更新</button>
    <button class="secondary" @click="dialog = 'exit'">退出软件</button>
  </div>
  <TouchDialog v-if="dialog === 'exit'" title-id="exit-title" @close="!exiting && (dialog = null)">
    <section class="modal">
      <h2 id="exit-title">退出软件？</h2><p>{{ exitDescription }}</p>
      <div class="dialog-actions">
        <button class="secondary" :disabled="exiting" @click="dialog = null">取消</button>
        <button class="primary" :disabled="exiting" @click="exitSoftware">{{ exiting ? "正在退出…" : "确认退出" }}</button>
      </div>
    </section>
  </TouchDialog>
  <TouchDialog v-if="dialog === 'update'" title-id="update-title" @close="dialog = null">
    <section class="modal">
      <div class="section-heading"><h2 id="update-title">软件更新</h2><button class="icon-button" aria-label="关闭" @click="dialog = null"><AppIcon name="close" /></button></div>
      <slot :close="closeDialog" />
    </section>
  </TouchDialog>
</template>
<style scoped>
.version-actions { display: flex; flex-wrap: wrap; gap: 12px; }
</style>
