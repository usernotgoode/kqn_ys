<script setup lang="ts">
import { computed, ref } from "vue";
import TouchDialog from "@ihmeng/touch-ui/components/TouchDialog.vue";
import EquipmentPassword from "@ihmeng/touch-ui/components/EquipmentPassword.vue";
import AppIcon from "@ihmeng/touch-ui/components/AppIcon.vue";
import { autoRecipe, humidityLimits, coolingTarget, phaseNames, saveRecipe, atomizerTimings } from "../console/recipes";
import { backend, settingsPasswordConfirmed, messageOf, sendCommand, PasswordRequired } from "../console/backend";
import { sheds, notify } from "../console/state";

const passwordOpen = ref(false), open = ref(false), busy = ref(false), error = ref("");
const runningEditor = ref(false), activeTask = ref(""), baseDurations = ref<number[]>([]), hours = ref<(number | "")[]>([]);
const durationChanged = computed(() => hours.value.some((h, i) => h !== baseDurations.value[i]! / 3600));
const draft = ref(autoRecipe.map(p => ({ ...p })));
const temperature = ref<number | "">(autoRecipe[0]?.temperature ?? "");
const humidity = ref({ ...humidityLimits });
const cooling = ref(coolingTarget.temperature);
const timing = ref({a:{...atomizerTimings.a}, b:{...atomizerTimings.b}, spray:{...atomizerTimings.spray}});
const timingGroups = [["a", "A侧雾化器"], ["b", "B侧雾化器"], ["spray", "喷淋电磁阀"]] as const;
const total = computed(() => Number(draft.value.reduce((sum, p) => sum + (Number(p.hours) || 0), 0).toFixed(3)));
function request() {
  error.value = "";
  void unlock();
}
async function unlock(password?: string) {
  if (busy.value) return;
  busy.value = true; error.value = "";
  try {
    if (!await settingsPasswordConfirmed(password)) {
      passwordOpen.value = true;
      return;
    }
    if (sheds.front.running) {
      passwordOpen.value = false;
      const task = sheds.front;
      if (!task.taskId || task.taskRecipe?.stages.length !== 3 || task.recovery) {
        notify("请在养护循环正常运行时调整时长"); return;
      }
      activeTask.value = task.taskId;
      baseDurations.value = task.taskRecipe.stages.map(stage => stage.duration_seconds);
      hours.value = baseDurations.value.map(seconds => seconds / 3600);
      runningEditor.value = true;
      return;
    }
    draft.value = autoRecipe.map(p => ({ ...p })); temperature.value = autoRecipe[0]?.temperature ?? "";
    humidity.value = { ...humidityLimits }; cooling.value = coolingTarget.temperature;
    timing.value = {a:{...atomizerTimings.a}, b:{...atomizerTimings.b}, spray:{...atomizerTimings.spray}};
    passwordOpen.value = false; open.value = true;
  } catch (e) {
    if (password === undefined) notify(messageOf(e));
    else error.value = messageOf(e);
  } finally { busy.value = false; }
}
async function saveDurations() {
  if (busy.value || !durationChanged.value) return;
  const durations = hours.value.map((value, i) => value === baseDurations.value[i]! / 3600 ? baseDurations.value[i]! : Number(value) * 3600);
  if (!durations.every(n => Number.isFinite(n) && n > 0 && n <= 3600000)) {
    error.value = "各阶段时长须大于0且不超过1000小时"; return;
  }
  busy.value = true; error.value = "";
  try {
    await sendCommand("set_stage_durations", { shed: "front", task_id: activeTask.value,
      durations, expected_durations: baseDurations.value });
    runningEditor.value = false; notify("本轮时长已更新");
  } catch (e) {
    if (e instanceof PasswordRequired) { runningEditor.value = false; passwordOpen.value = true; }
    error.value = messageOf(e);
  } finally { busy.value = false; }
}
function save() {
  if (!backend.unlocked) { open.value = false; return; }
  if (!backend.healthy || sheds.front.running) return;
  error.value = saveRecipe(draft.value.map(p => ({ ...p, temperature: temperature.value })), humidity.value, cooling.value, timing.value);
  if (!error.value) { open.value = false; notify("工艺设置已保存"); }
}
</script>

<template>
  <button type="button" class="secondary recipe-settings-trigger" aria-label="工艺设置" aria-haspopup="dialog" :disabled="!backend.healthy || backend.updating || busy" @click="request">
    <AppIcon name="gear" /><span>工艺设置</span>
  </button>
  <TouchDialog v-if="runningEditor" title-id="running-recipe-title" @close="!busy && (runningEditor = false)">
    <form class="modal front-recipe-modal" @submit.prevent="saveDurations">
      <div class="section-heading"><h2 id="running-recipe-title">调整本轮时长</h2></div>
      <div class="front-recipe-grid">
        <label v-for="(name, i) in phaseNames" :key="name"><span>{{ name }}时长</span><div class="recipe-unit">
          <input v-model.number="hours[i]" type="number" min="0" max="1000" step="any" inputmode="decimal" required
            :disabled="busy || i < sheds.front.stageIndex" :aria-label="name + '持续时间'" /><span>h</span></div></label>
      </div>
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
      <div class="dialog-actions"><button type="button" class="secondary" :disabled="busy" @click="runningEditor = false">取消</button>
        <button class="primary" :disabled="busy || !durationChanged || !backend.healthy || !backend.unlocked || activeTask !== sheds.front.taskId">应用到本轮</button></div>
    </form>
  </TouchDialog>
  <EquipmentPassword v-if="passwordOpen" :busy="busy" :error="error" confirm-label="确认" busy-label="正在验证…" @confirm="unlock" @close="passwordOpen = false" @change="error = ''" />
  <TouchDialog v-if="open" title-id="front-recipe-title" @close="open = false">
    <form class="modal front-recipe-modal" @submit.prevent="save">
      <div class="section-heading"><h2 id="front-recipe-title">高温棚工艺设置</h2><button type="button" class="icon-button" aria-label="关闭工艺设置" @click="open = false"><AppIcon name="close" /></button></div>
      <div class="front-recipe-grid">
        <label v-for="(phase, i) in draft" :key="i"><span>{{ phaseNames[i] }}时长</span><div class="recipe-unit"><input v-model.number="phase.hours" type="number" min="0" max="1000" step="any" inputmode="decimal" required :aria-label="`${phaseNames[i]}持续时间`" /><span>h</span></div></label>
        <label><span>最高目标温度</span><div class="recipe-unit"><input v-model.number="temperature" type="number" step="any" inputmode="decimal" required aria-label="最高目标温度" /><span>°C</span></div></label>
        <label><span>目标湿度</span><div class="recipe-unit"><input v-model.number="humidity.lower" type="number" min="0" max="100" step="any" inputmode="decimal" required aria-label="目标湿度" /><span>%RH</span></div></label>
        <label><span>目标降温温度</span><div class="recipe-unit"><input v-model.number="cooling" type="number" min="0" step="any" inputmode="decimal" required aria-label="目标降温温度" /><span>°C</span></div></label>
      </div>
      <div class="atomizer-settings">
        <fieldset v-for="[side, label] in timingGroups" :key="side"><legend>{{ label }}</legend>
          <div class="atomizer-pair">
            <label><span>单次运行</span><div class="recipe-unit"><input v-model.number="timing[side].runMinutes" type="number" min="0" step="any" inputmode="decimal" placeholder="—" :aria-label="`${label}单次运行`" /><span>min</span></div></label>
            <label><span>停止间隔</span><div class="recipe-unit"><input v-model.number="timing[side].stopMinutes" type="number" min="0" step="any" inputmode="decimal" placeholder="—" :aria-label="`${label}停止间隔`" /><span>min</span></div></label>
          </div>
        </fieldset>
      </div>
      <div class="recipe-modal-total">本轮时长 <b>{{ total }}</b> h</div>
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
      <div class="dialog-actions"><button type="button" class="secondary" @click="open = false">取消</button><button class="primary" :disabled="sheds.front.running || !backend.healthy || !backend.unlocked">保存</button></div>
    </form>
  </TouchDialog>
</template>

<style scoped>
.recipe-running-notice { width: 400px; max-width: calc(100vw - 24px); }
.recipe-running-notice .dialog-actions button { flex: none; width: 112px; }
.front-recipe-modal { width: 560px; max-width: calc(100vw - 24px); max-height: calc(100dvh - 24px); overflow-y: auto; color: var(--navy); }
.front-recipe-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 14px; }
.front-recipe-grid label { display: flex; flex-direction: column; gap: 6px; font-size: 14px; }
.front-recipe-grid label > span, .atomizer-pair label > span { text-align: center; }
.recipe-modal-total { margin-top: 16px; color: var(--muted); font-size: 14px; }
.recipe-modal-total b { color: var(--navy); margin-left: 8px; }
.atomizer-settings { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px 20px; margin-top: 16px; padding-top: 16px; border-top: 1px solid var(--line); }
.atomizer-settings fieldset { border: 0; padding: 0; margin: 0; min-width: 0; }
.atomizer-settings legend { padding: 0; margin-bottom: 8px; font-size: 15px; font-weight: 650; }
.atomizer-pair { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
.atomizer-pair label { display: flex; flex-direction: column; gap: 6px; font-size: 14px; }
.atomizer-pair .recipe-unit { grid-template-columns: minmax(0, 1fr) 36px; }
.atomizer-pair input { font-size: 18px; }
.front-recipe-modal .dialog-actions button { flex: none; width: 112px; }
@media(max-width:530px) { .front-recipe-modal { width: 360px; padding: 18px; } .front-recipe-grid { grid-template-columns: repeat(2, 144px); } .atomizer-settings { grid-template-columns: 300px; } .atomizer-pair { grid-template-columns: repeat(2,144px); } }
@media(max-width:370px) { .front-recipe-grid,.atomizer-pair { grid-template-columns: repeat(2, 120px); } .atomizer-settings { grid-template-columns: 252px; } }
</style>
