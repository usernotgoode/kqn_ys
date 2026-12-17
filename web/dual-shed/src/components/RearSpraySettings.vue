<script setup lang="ts">
import { computed, ref } from "vue";
import AppIcon from "@ihmeng/touch-ui/components/AppIcon.vue";
import EquipmentPassword from "@ihmeng/touch-ui/components/EquipmentPassword.vue";
import TouchDialog from "@ihmeng/touch-ui/components/TouchDialog.vue";
import { backend, settingsPasswordConfirmed, messageOf } from "../console/backend";
import { notify, sheds } from "../console/state";
import { rearNumericFields, rearSprayRecipe, rearVfdGears, saveRearSprayRecipe } from "../console/rearSpray";

const rear = sheds.rear;
const dialog = ref<"password" | "settings" | "running" | null>(null);
const busy = ref(false);
const error = ref("");
const draft = ref({ ...rearSprayRecipe.value });
const moving = computed(() => rear.running || rear.atom1 || backend.rearStopping);
const canEdit = computed(() => backend.healthy && backend.unlocked && !backend.updating);

function requestSettings() {
  error.value = "";
  if (moving.value) dialog.value = "running";
  else void unlock();
}

async function unlock(password?: string) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    if (!await settingsPasswordConfirmed(password)) {
      dialog.value = "password";
      return;
    }
    if (!canEdit.value) {
      notify("喷淋设置暂不可用。");
      dialog.value = null;
      return;
    }
    draft.value = { ...rearSprayRecipe.value };
    dialog.value = moving.value ? "running" : "settings";
  } catch (e) {
    if (password === undefined) notify(messageOf(e));
    else error.value = messageOf(e);
  } finally {
    busy.value = false;
  }
}

function save() {
  if (!canEdit.value || moving.value) return;
  error.value = saveRearSprayRecipe(draft.value);
  if (error.value) return;
  dialog.value = null;
  notify("低温棚喷淋工艺已保存");
}
</script>

<template>
  <button type="button" class="secondary recipe-settings-trigger" aria-label="工艺设置" aria-haspopup="dialog" :disabled="!canEdit || busy" @click="requestSettings"><AppIcon name="gear" /><span>工艺设置</span></button>
  <EquipmentPassword v-if="dialog === 'password'" :busy="busy" :error="error" confirm-label="确认" busy-label="正在验证…" @confirm="unlock" @close="dialog = null" @change="error = ''" />
  <TouchDialog v-if="dialog === 'running'" title-id="rear-spray-running-title" @close="dialog = null">
    <section class="modal rear-spray-notice">
      <div class="section-heading"><h2 id="rear-spray-running-title">喷淋设置</h2></div>
      <p class="dialog-copy">请先停止门架与当前养生，再修改低温棚工艺。</p>
      <div class="dialog-actions"><button type="button" class="primary" @click="dialog = null">知道了</button></div>
    </section>
  </TouchDialog>
  <TouchDialog v-if="dialog === 'settings'" title-id="rear-spray-settings-title" @close="dialog = null">
    <form class="modal rear-spray-modal" novalidate @submit.prevent="save" @input="error = ''">
      <div class="section-heading"><h2 id="rear-spray-settings-title">低温棚喷淋设置</h2><button type="button" class="icon-button" aria-label="关闭喷淋设置" @click="dialog = null"><AppIcon name="close" /></button></div>
      <div class="rear-spray-fields">
        <label class="field">{{ rearNumericFields[0].label }}
          <span class="recipe-unit"><input v-model.number="draft.totalMinutes" :aria-label="rearNumericFields[0].label" type="number" min="0" step="any" inputmode="decimal" placeholder="—" /><span>{{ rearNumericFields[0].unit }}</span></span>
        </label>
        <label class="field">行走速度档位
          <select v-model.number="draft.frequency" data-touch-native aria-label="行走速度档位" class="rear-gear-select">
            <option v-for="gear in rearVfdGears" :key="gear.key" :value="gear.frequency">{{ gear.label }}</option>
          </select>
        </label>
        <label class="field">{{ rearNumericFields[1].label }}
          <span class="recipe-unit"><input v-model.number="draft.dwellMinutes" :aria-label="rearNumericFields[1].label" type="number" min="0" step="any" inputmode="decimal" placeholder="—" /><span>{{ rearNumericFields[1].unit }}</span></span>
        </label>
        <label class="field">{{ rearNumericFields[2].label }}
          <span class="recipe-unit"><input v-model.number="draft.passTimeoutMinutes" :aria-label="rearNumericFields[2].label" type="number" min="0.1" max="120" step="any" inputmode="decimal" placeholder="—" /><span>{{ rearNumericFields[2].unit }}</span></span>
        </label>
      </div>
      <div v-if="backend.rearInstrumentsInstalled" class="setting-row rear-ball-valve-row">
        <strong>电动球阀（水循环保温）</strong>
        <button type="button" class="switch" role="switch" aria-label="电动球阀水循环保温"
          :aria-checked="draft.ballValveOpen" :class="{ on: draft.ballValveOpen }"
          @click="draft.ballValveOpen = !draft.ballValveOpen; error = ''"><i /></button>
      </div>
      <p v-if="moving || error" class="form-error" role="alert">{{ moving ? '请先停止门架与当前养生，再修改低温棚工艺。' : error }}</p>
      <div class="dialog-actions"><button type="button" class="secondary" @click="dialog = null">取消</button><button type="submit" class="primary" :disabled="!canEdit || moving">保存</button></div>
    </form>
  </TouchDialog>
</template>

<style scoped>
.rear-spray-modal { width: 512px; max-width: calc(100vw - 24px); max-height: calc(100dvh - 24px); overflow-y: auto; }
.rear-spray-notice { width: 400px; max-width: calc(100vw - 24px); }
.rear-spray-fields { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px 12px; }
.rear-spray-fields .field { margin: 0; }
.rear-gear-select { width: 100%; height: 48px; min-height: 48px; padding: 6px 12px; font-size: 17px; font-weight: 600; }
.rear-ball-valve-row { margin-top: 14px; padding-top: 12px; border-top: 1px solid var(--line); }
.rear-spray-modal .form-error { margin-top: 12px; }
.rear-spray-modal .dialog-actions button, .rear-spray-notice .dialog-actions button { flex: none; width: 112px; }
</style>
