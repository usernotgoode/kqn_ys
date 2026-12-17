<script setup lang="ts">
import { ref } from "vue";
import EquipmentPassword from "./EquipmentPassword.vue";

const props = defineProps<{ save: (oldPin: string, newPin: string) => Promise<unknown> }>();
const emit = defineEmits<{ saved: [] }>();
const step = ref<"closed" | "old" | "new">("closed");
const oldPin = ref("");
const busy = ref(false);
const error = ref("");

function close() {
  step.value = "closed";
  oldPin.value = "";
  error.value = "";
}

async function confirm(pin: string) {
  if (busy.value) return;
  if (step.value === "old") {
    oldPin.value = pin;
    step.value = "new";
    error.value = "";
    return;
  }
  busy.value = true;
  try {
    await props.save(oldPin.value, pin);
    close();
    emit("saved");
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : "修改失败，请重试。";
    step.value = "old";
  } finally {
    oldPin.value = "";
    busy.value = false;
  }
}
</script>

<template>
  <div class="setting-row">
    <strong>锁屏密码</strong>
    <button type="button" class="secondary" @click="step = 'old'">修改锁屏密码</button>
  </div>
  <EquipmentPassword v-if="step !== 'closed'" :key="step" :busy="busy" :error="error"
    :title="step === 'old' ? '输入旧密码' : '输入六位新密码'"
    :confirm-label="step === 'old' ? '下一步' : '保存新密码'" busy-label="正在保存…"
    @change="error = ''" @confirm="confirm" @close="close" />
</template>
