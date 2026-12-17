<script setup lang="ts">
import { ref } from "vue";
import CompanyLogo from "@ihmeng/touch-ui/components/CompanyLogo.vue";
import EquipmentPassword from "@ihmeng/touch-ui/components/EquipmentPassword.vue";
import { settingsPasswordConfirmed, saveDisplaySettings, refreshStatus, PasswordRequired, messageOf } from "../console/backend";
import TouchDialog from "@ihmeng/touch-ui/components/TouchDialog.vue";
import AppIcon from "@ihmeng/touch-ui/components/AppIcon.vue";
import { notify } from "../console/state";
import { adjustmentDraft, defaultDisplayAdjustments, adjustmentError, displayRevision, legacyAdjustments,
  tripleClickTrigger, displaySheds, displayMetrics, type DisplayAdjustment, type DisplayMetric } from "../console/displayAdjustments";

const open = ref(false), draft = ref(adjustmentDraft()), error = ref("");
const passwordOpen = ref(false), busy = ref(false);
const editingRevision = ref(0);
const trigger = tripleClickTrigger();
const metricName = (metric: DisplayMetric) => metric === "temperature" ? "温度" : "湿度";
const unit = (metric: DisplayMetric) => metric === "temperature" ? "°C" : "%RH";
function clickLogo() {
  if (!open.value && !passwordOpen.value && trigger(performance.now())) {
    error.value = ""; passwordOpen.value = true;
  }
}
async function unlock(password: string) {
  if (busy.value || !passwordOpen.value) return;
  busy.value = true;
  error.value = "";
  try {
    if (await settingsPasswordConfirmed(password)) {
      if (!open.value) {
        await refreshStatus();
        editingRevision.value = displayRevision.value;
        draft.value = editingRevision.value ? adjustmentDraft() : legacyAdjustments() ?? adjustmentDraft();
      }
      passwordOpen.value = false;
      open.value = true;
    }
  } catch (e) { error.value = messageOf(e); }
  finally { busy.value = false; }
}
function changeMode(rule: DisplayAdjustment, event: Event) {
  const mode = (event.target as HTMLSelectElement).value as DisplayAdjustment["mode"];
  if (mode === rule.mode) return;
  rule.mode = mode; rule.value = mode === "factor" ? 1 : 0; error.value = "";
}
function reset() { draft.value = defaultDisplayAdjustments(); error.value = ""; }
async function save() {
  if (busy.value) return;
  error.value = adjustmentError(draft.value);
  if (error.value) return;
  busy.value = true;
  try {
    await saveDisplaySettings(draft.value, editingRevision.value);
    open.value = false; notify("显示设置已保存");
  } catch (e) {
    if (e instanceof PasswordRequired) passwordOpen.value = true;
    error.value = messageOf(e);
  } finally { busy.value = false; }
}
</script>

<template>
  <button type="button" class="logo-trigger" aria-label="艾环梦公司标志" @click="clickLogo"><CompanyLogo /></button>
  <EquipmentPassword v-if="passwordOpen" :busy="busy" :error="error" confirm-label="确认" busy-label="正在验证…" @confirm="unlock" @close="!busy && (passwordOpen = false)" @change="error = ''" />
  <TouchDialog v-if="open && !passwordOpen" title-id="display-adjustment-title" @close="!busy && (open = false)">
    <form class="modal display-adjustment-modal" @submit.prevent="save">
      <div class="section-heading"><h2 id="display-adjustment-title">温湿度显示调整</h2><button type="button" class="icon-button" aria-label="关闭" :disabled="busy" @click="open = false"><AppIcon name="close" /></button></div>
      <div class="shed-adjustments">
        <fieldset v-for="shed in displaySheds" :key="shed" :disabled="busy">
          <legend>{{ shed === 'front' ? '高温棚' : '低温棚' }}</legend>
          <div v-for="metric in displayMetrics" :key="metric" class="metric-adjustment">
            <label :for="`display-${shed}-${metric}-mode`">{{ metricName(metric) }}</label>
            <select :id="`display-${shed}-${metric}-mode`" :value="draft[shed][metric].mode" data-touch-native :aria-label="`${shed === 'front' ? '高温棚' : '低温棚'}${metricName(metric)}调整方式`" @change="changeMode(draft[shed][metric], $event)"><option value="factor">系数模式</option><option value="offset">固定增减值</option></select>
            <input v-model.number="draft[shed][metric].value" type="number" step="any" :min="draft[shed][metric].mode === 'factor' ? 0 : undefined" :aria-label="`${shed === 'front' ? '高温棚' : '低温棚'}${metricName(metric)}${draft[shed][metric].mode === 'factor' ? '系数' : '增减值'}`" inputmode="decimal" required />
            <span class="adjustment-unit">{{ draft[shed][metric].mode === 'factor' ? '倍' : unit(metric) }}</span>
          </div>
        </fieldset>
      </div>
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
      <div class="adjustment-actions"><button type="button" class="secondary" :disabled="busy" @click="reset">恢复默认</button><div class="dialog-actions"><button type="button" class="secondary" :disabled="busy" @click="open = false">取消</button><button class="primary" :disabled="busy">{{ busy ? "正在保存…" : "保存并应用" }}</button></div></div>
    </form>
  </TouchDialog>
</template>

<style scoped>
.logo-trigger { display: inline-flex; align-items: center; justify-content: center; flex-shrink: 0; padding: 0; width: 64px; height: 48px; border: 0; background: transparent; touch-action: manipulation; user-select: none; }
.logo-trigger:focus-visible { outline: 2px solid var(--blue); outline-offset: 2px; }
.display-adjustment-modal { width: 424px; max-width: calc(100vw - 24px); max-height: calc(100dvh - 24px); overflow-y: auto; color: var(--navy); }
.shed-adjustments { display: flex; flex-direction: column; gap: 24px; }
fieldset { border: 0; padding: 0; margin: 0; min-width: 0; }
legend { padding: 0; margin-bottom: 12px; font-size: 17px; font-weight: 700; }
.metric-adjustment { display: grid; grid-template-columns: 40px 144px 112px 40px; align-items: center; gap: 8px; }
.metric-adjustment + .metric-adjustment { margin-top: 10px; }
.metric-adjustment label { font-size: 15px; }
.metric-adjustment select, .metric-adjustment input { width: 100%; min-width: 0; padding-inline: 8px; }
.adjustment-unit { display: inline; color: var(--muted); font-size: 14px; }
.adjustment-actions { display: flex; justify-content: space-between; align-items: center; gap: 8px; margin-top: 24px; padding-top: 18px; border-top: 1px solid var(--line); }
.adjustment-actions .dialog-actions { margin: 0; gap: 8px; }
.adjustment-actions button { min-width: 0; padding-inline: 12px; }
@media(max-width:440px) {
  .display-adjustment-modal { padding: 16px; max-width: calc(100vw - 16px); }
  .metric-adjustment { grid-template-columns: 36px 132px 100px 32px; gap: 6px; }
}
@media(max-width:390px) {
  .metric-adjustment { grid-template-columns: 30px 112px 82px 28px; gap: 4px; }
  .metric-adjustment select { font-size: 14px; padding-inline: 6px; }
  .metric-adjustment input { font-size: 16px; padding-inline: 6px; }
}
</style>
