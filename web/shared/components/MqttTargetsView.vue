<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref } from "vue";
import AppIcon from "./AppIcon.vue";
import TouchDialog from "./TouchDialog.vue";

export interface MqttTarget {
  id: string;
  server: string;
  topic: string;
  username: string;
  password_set: boolean;
  enabled: boolean;
  interval_seconds: number;
  revision: number;
  state: { connected: boolean; message: string; last_sent_at?: string };
}

const props = defineProps<{
  api: <T = any>(path: string, method?: string, body?: unknown) => Promise<T>;
  messageOf: (error: unknown) => string;
  notify: (message: string) => void;
  topicPlaceholder: string;
}>();

const targets = ref<MqttTarget[]>([]), loading = ref(true), error = ref(""), busy = ref(false);
const editing = ref(false), removing = ref<MqttTarget | null>(null), formError = ref("");
const form = ref({ id: "", server: "", topic: "", username: "", password: "", enabled: true, interval_seconds: 10, revision: 0, password_set: false });
const clearPassword = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined, stopped = false;

async function load() {
  try { targets.value = (await props.api<{ items: MqttTarget[] }>("mqtt-targets")).items; error.value = ""; }
  catch (e) { error.value = props.messageOf(e); } finally { loading.value = false; }
}
async function poll() { await load(); if (!stopped) timer = setTimeout(poll, 4000); }
function edit(row?: MqttTarget) {
  form.value = { id: row?.id || "", server: row?.server || "", topic: row?.topic || "", username: row?.username || "", password: "", enabled: row?.enabled ?? true, interval_seconds: row?.interval_seconds ?? 10, revision: row?.revision || 0, password_set: row?.password_set || false };
  clearPassword.value = false; formError.value = ""; editing.value = true;
}
async function save() {
  if (busy.value) return; busy.value = true; formError.value = "";
  const f = form.value;
  const body = { server: f.server.trim(), topic: f.topic, username: f.username, enabled: f.enabled, interval_seconds: f.interval_seconds,
    ...(f.id ? { revision: f.revision } : {}),
    ...(!f.id || f.password || clearPassword.value ? { password: clearPassword.value ? "" : f.password } : {}) };
  try { await props.api(`mqtt-targets${f.id ? "/" + f.id : ""}`, f.id ? "PUT" : "POST", body); editing.value = false; f.password = ""; await load(); props.notify("上传目标已保存"); }
  catch (e) { formError.value = props.messageOf(e); } finally { busy.value = false; }
}
async function remove() {
  if (!removing.value || busy.value) return; busy.value = true; formError.value = "";
  try { await props.api(`mqtt-targets/${removing.value.id}`, "DELETE", { revision: removing.value.revision }); removing.value = null; await load(); }
  catch (e) { formError.value = props.messageOf(e); } finally { busy.value = false; }
}
async function send(row: MqttTarget) {
  if (busy.value) return; busy.value = true;
  try { const result = await props.api<{ message: string }>(`mqtt-targets/${row.id}/send`, "POST", {}); props.notify(result.message); }
  catch (e) { props.notify(props.messageOf(e)); } finally { busy.value = false; }
}
function time(value?: string) { return value ? new Date(value).toLocaleTimeString("zh-CN", { hour12: false }) : "尚未发送"; }
onMounted(poll);
onBeforeUnmount(() => { stopped = true; clearTimeout(timer); form.value.password = ""; });
</script>
<template>
  <div class="screen-page upload-page">
    <div class="screen-toolbar"><div><h2>MQTT 上传目标</h2></div><button class="primary" :disabled="loading || busy || targets.length >= 16" @click="edit()">添加目标</button></div>
    <p v-if="error" class="error-text" role="alert">{{ error }} <button class="secondary" @click="load">重新载入</button></p>
    <section class="data-surface target-list" aria-label="上传目标列表" aria-live="polite">
      <div v-if="loading" class="empty-state">正在读取上传配置…</div>
      <div v-else-if="!targets.length" class="empty-state">暂无上传目标</div>
      <article v-for="(row, index) in targets" :key="row.id" class="target-row">
        <div class="target-content"><strong>{{ index + 1 }}. {{ row.server }}</strong><p class="target-topic">Topic：{{ row.topic }}</p><p>上传间隔 {{ row.interval_seconds }} s</p><p :class="{ 'green-text': row.enabled && row.state.connected }">{{ !row.enabled ? '已停用' : row.state.message }}<span class="subtle"> · 最近发送 {{ time(row.state.last_sent_at) }}</span></p></div>
        <div class="target-actions"><button class="secondary" :disabled="busy || !row.enabled || !row.state.connected" @click="send(row)">立即上传</button><button class="secondary" :disabled="busy" @click="edit(row)">编辑</button><button class="secondary" :disabled="busy" @click="removing = row; formError = ''">删除</button></div>
      </article>
    </section>
    <TouchDialog v-if="editing" title-id="mqtt-edit-title" @close="!busy && (editing = false)">
      <form class="modal mqtt-dialog" @submit.prevent="save">
        <div class="section-heading"><h2 id="mqtt-edit-title">{{ form.id ? '编辑上传目标' : '添加上传目标' }}</h2><button class="icon-button" type="button" :disabled="busy" aria-label="关闭" @click="editing = false"><AppIcon name="close" /></button></div>
        <div class="mqtt-fields">
          <label class="field mqtt-wide">服务器地址<input v-model="form.server" required maxlength="300" autocomplete="off" placeholder="mqtt://192.168.1.10:1883" :disabled="busy" /></label>
          <label class="field mqtt-wide">Topic<input v-model="form.topic" required maxlength="240" autocomplete="off" :placeholder="topicPlaceholder" :disabled="busy" /></label>
          <label class="field">账号<input v-model="form.username" maxlength="200" autocomplete="off" placeholder="无认证可留空" :disabled="busy" /></label>
          <label class="field">密码<input v-model="form.password" type="password" maxlength="500" autocomplete="new-password" :placeholder="form.password_set ? '已设置，留空保持原密码' : '无认证可留空'" :disabled="busy || clearPassword" /></label>
          <label class="field">上传间隔（s）<input v-model.number="form.interval_seconds" type="number" inputmode="numeric" min="1" max="86400" step="1" required :disabled="busy" /></label>
          <div class="mqtt-options"><label><input v-model="form.enabled" type="checkbox" :disabled="busy" /> 启用上传</label><label v-if="form.password_set"><input v-model="clearPassword" type="checkbox" :disabled="busy" /> 清除原密码</label></div>
        </div>
        <p v-if="formError" class="error-text" role="alert">{{ formError }}</p>
        <div class="dialog-actions"><button class="secondary" type="button" :disabled="busy" @click="editing = false">取消</button><button class="primary" :disabled="busy">{{ busy ? '保存中…' : '保存目标' }}</button></div>
      </form>
    </TouchDialog>
    <TouchDialog v-if="removing" title-id="mqtt-delete-title" @close="!busy && (removing = null)"><section class="modal"><h2 id="mqtt-delete-title">删除上传目标</h2><p class="target-topic">{{ removing.server }} · {{ removing.topic }}</p><p>删除后将停止向此目标上传数据。</p><p v-if="formError" class="error-text" role="alert">{{ formError }}</p><div class="dialog-actions"><button class="secondary" :disabled="busy" @click="removing = null">取消</button><button class="primary" :disabled="busy" @click="remove">确认删除</button></div></section></TouchDialog>
  </div>
</template>
<style scoped>
.upload-page { display: flex; flex-direction: column; gap: 12px; min-height: 0; }
.screen-toolbar { justify-content: space-between; gap: 12px; }
h2 { font-size: 18px; margin: 0; }
p { margin: 6px 0 0; }
.target-list { overflow: auto; flex: 1; min-height: 0; display: flex; flex-direction: column; }
.target-list > .empty-state { flex: 1; }
.target-row { display: flex; align-items: center; gap: 16px; padding: 16px 20px; border-bottom: 1px solid var(--line, #dce3eb); }
.target-content { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.target-topic { overflow-wrap: anywhere; }
.target-actions { display: flex; flex-wrap: wrap; gap: 8px; justify-content: flex-end; }
.mqtt-dialog { width: min(640px, calc(100vw - 24px)); max-height: calc(100dvh - 24px); overflow: auto; }
.mqtt-fields { display: grid; grid-template-columns: 1fr 1fr; gap: 12px 18px; margin: 4px 0 12px; align-items: end; }
.mqtt-wide { grid-column: 1 / -1; }
.mqtt-fields .field { margin-bottom: 0; }
.mqtt-fields input { width: 100%; min-width: 0; }
.mqtt-options { display: flex; gap: 20px; flex-wrap: wrap; min-height: 48px; align-items: center; }
.mqtt-options label { min-height: 44px; display: flex; align-items: center; gap: 8px; font-weight: 500; }
.mqtt-options input { width: 20px; height: 20px; }
@media (max-width: 650px) { .target-row { align-items: stretch; flex-direction: column; } .mqtt-fields { grid-template-columns: 1fr; } }
</style>
