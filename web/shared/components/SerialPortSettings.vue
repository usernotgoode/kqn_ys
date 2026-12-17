<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from "vue";
import { baudRates, defaultFormat, type SerialPort } from "../logic/serialPorts";
import EquipmentPassword from "./EquipmentPassword.vue";

const props = defineProps<{
  ports: SerialPort[];
  revision: number;
  available: boolean;
  load: () => Promise<void>;
  detect: () => Promise<string[]>;
  live?: boolean;
  adapterLabels?: Record<string, string>;
  persist: (ports: SerialPort[], revision: number, password?: string) => Promise<void>;
  inUse: (id: string) => boolean;
  validate?: (ports: SerialPort[]) => string;
  messageOf: (error: unknown) => string;
  needsPassword: (error: unknown) => boolean;
}>();
const emit = defineEmits<{ saved: [] }>();
const draft = ref<SerialPort[]>([]), detected = ref<string[]>([]);
const manualPorts = ref(new Set<string>());
const manualOption = ":manual:";
let scanTimer: ReturnType<typeof setInterval> | undefined;
let scanning = false;
const base = ref(0), busy = ref(false), refreshing = ref(false), confirm = ref(false);
const error = ref(""), scanError = ref(""), passwordError = ref("");
const changed = computed(() => JSON.stringify(draft.value) !== JSON.stringify(props.ports));
const stale = computed(() => !!base.value && base.value !== props.revision);
const conflict = computed(() => props.validate?.(draft.value) || "");
function selectPath(port: SerialPort, event: Event) {
  const value = (event.target as HTMLSelectElement).value;
  if (value === manualOption) {
    manualPorts.value.add(port.id);
  } else {
    manualPorts.value.delete(port.id);
    port.path = value;
  }
}
async function reload() {
  busy.value = true;
  error.value = "";
  try {
    await props.load();
    await nextTick();
    draft.value = props.ports.map(p => ({...p}));
    manualPorts.value.clear();
    base.value = props.revision;
  } catch (e) { error.value = props.messageOf(e); }
  finally { busy.value = false; }
}
async function scan(silent = false) {
  if (scanning) return;
  scanning = true;
  refreshing.value = !silent;
  try {
    const data = await props.detect();
    detected.value = data;
    scanError.value = "";
  } catch (e) { detected.value = []; scanError.value = props.messageOf(e); }
  finally { refreshing.value = false; scanning = false; }
}
function add() {
  let number = draft.value.length + 1;
  while (draft.value.some(p => p.name === "串口" + number)) number++;
  draft.value.push({id: Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, "0")).join(""), name: "串口" + number, path: "", ...defaultFormat});
}
async function save(password?: string) {
  if (!base.value || busy.value || conflict.value) return;
  if (stale.value) { confirm.value = false; return; }
  passwordError.value = "";
  busy.value = true;
  try {
    await props.persist(draft.value, base.value, password);
    await nextTick();
    draft.value = props.ports.map(p => ({...p}));
    manualPorts.value.clear();
    base.value = props.revision;
    confirm.value = false;
    emit("saved");
  } catch (e) {
    if (props.needsPassword(e)) confirm.value = true;
    else passwordError.value = props.messageOf(e);
  }
  finally { busy.value = false; }
}
onMounted(() => {
  void reload(); void scan();
  if (props.live) scanTimer = setInterval(() => { if (!document.hidden) void scan(true); }, 2000);
});
onBeforeUnmount(() => clearInterval(scanTimer));
</script>

<template>
  <form class="form-surface serial-settings" aria-label="串口设置" @submit.prevent="save()">
    <div class="section-heading"><h2>串口设置</h2>
      <button type="button" class="secondary" :disabled="refreshing" @click="scan()">{{ refreshing ? "正在查找…" : "刷新可用端口" }}</button>
    </div>
    <p v-if="scanError" role="alert" class="form-error">{{ scanError }}</p>
    <p v-else-if="!refreshing && !detected.length">{{ live ? "请插入 USB 转换器" : "未检测到串口，请确认转换器已接入后刷新。" }}</p>
    <fieldset v-for="(p, i) in draft" :key="p.id" :disabled="busy || !base" class="port-row">
      <legend>{{ p.name || "串口" }}</legend>
      <label class="field">显示名称<input v-model.trim="p.name" required maxlength="40" /></label>
      <label class="field">系统端口<select aria-label="系统端口" :value="manualPorts.has(p.id) ? manualOption : p.path" :required="!['primary','secondary'].includes(p.id)" @change="selectPath(p, $event)">
        <option value="">请选择端口</option>
        <option v-if="p.path && !detected.includes(p.path)" :value="p.path">{{ live ? "已绑定的转换器" : p.path }}{{ scanError || refreshing ? '' : (live ? '（已拔出）' : '（未检测到）') }}</option>
        <option v-for="path in detected" :key="path" :value="path">{{ adapterLabels?.[path] || path }}</option>
        <option v-if="!live" :value="manualOption">手动指定…</option>
      </select></label>
      <button v-if="live && detected.length === 1 && !p.path && !draft.some(other => other.path === detected[0])"
        type="button" class="secondary" @click="p.path = detected[0]!">使用 {{ adapterLabels?.[detected[0]!] || detected[0] }}</button>
      <label v-if="manualPorts.has(p.id)" class="field">端口路径<input v-model.trim="p.path" required maxlength="255" placeholder="COM3 或 /dev/ttyUSB0" autocomplete="off" spellcheck="false" /></label>
      <div class="serial-format">
        <label class="field">波特率<select v-model.number="p.baudrate" aria-label="波特率"><option v-for="n in baudRates" :key="n" :value="n">{{ n }}</option></select></label>
        <label class="field">数据位<select v-model.number="p.bytesize" aria-label="数据位"><option :value="7">7</option><option :value="8">8</option></select></label>
        <label class="field">校验位<select v-model="p.parity" aria-label="校验位"><option value="N">无校验</option><option value="E">偶校验</option><option value="O">奇校验</option></select></label>
        <label class="field">停止位<select v-model.number="p.stopbits" aria-label="停止位"><option :value="1">1</option><option :value="2">2</option></select></label>
      </div>
      <button type="button" class="secondary port-remove-btn" :disabled="inUse(p.id) || draft.length === 1" @click="draft.splice(i, 1)">{{ inUse(p.id) ? "设备已引用" : "移除" }}</button>
    </fieldset>
    <p v-if="passwordError && !confirm" role="alert" class="form-error">{{ passwordError }}</p>
    <p v-if="conflict" role="alert" class="form-error">{{ conflict }}</p>
    <p v-if="error || stale" role="alert" class="form-error">{{ error || "配置已被修改，请重新载入。" }}</p>
    <div class="dialog-actions">
      <button v-if="error || stale" type="button" class="secondary" :disabled="busy" @click="reload">重新载入</button>
      <button type="button" class="secondary" :disabled="busy || !base" @click="add">添加串口</button>
      <button class="primary" :disabled="busy || !base || stale || !!conflict || !changed || !available">保存并应用</button>
    </div>
  </form>
  <EquipmentPassword v-if="confirm" :busy="busy" :error="passwordError" @close="!busy && (confirm = false)" @change="passwordError = ''" @confirm="save" />
</template>

<style scoped>
.serial-settings { display: grid; gap: 16px; align-content: start; }
.serial-settings p { margin: 0; color: var(--muted); font-size: 14px; }
.port-row { display: flex; align-items: end; flex-wrap: wrap; gap: 12px; min-width: 0; background: #f8fafd; border: 1px solid var(--line); border-radius: 10px; padding: 14px 16px; }
.port-row legend { padding: 0 8px; font-weight: 650; color: var(--blue-ink); }
.port-row .field { flex: 1 1 160px; min-width: 0; margin: 0; }
.port-remove-btn { min-width: 112px; flex-shrink: 0; }
.serial-format { order: 1; flex-basis: 100%; display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; }
@media (max-width: 650px) { .serial-format { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
