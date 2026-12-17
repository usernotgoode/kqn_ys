<script setup lang="ts">
import { computed } from "vue";
import SoftwareUpdate from "@ihmeng/touch-ui/components/SoftwareUpdate.vue";
import { updateClient } from "../console/updateHandoff";
import { backend } from "../console/backend";
import { preferences, sheds } from "../console/state";
const emit = defineEmits<{ changed: [checkedAt: string]; confirmed: [] }>();
const installReason = computed(() => {
  if (!backend.unlocked) return "请先解锁屏幕。";
  if (!backend.connected || !backend.healthy) return "设备服务尚未就绪。";
  if (preferences.allowRemote) return "请先切回本地控制。";
  if (Object.values(sheds).some(shed => shed.running)) return "请先停止两棚养护并关闭输出。";
  return "";
});
</script>
<template><SoftwareUpdate :client="updateClient" :unlocked="backend.unlocked" :version="backend.version" :install-reason="installReason" @changed="emit('changed', $event)" @confirmed="emit('confirmed')" /></template>
