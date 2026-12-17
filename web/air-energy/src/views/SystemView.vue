<script setup lang="ts">
import {onMounted,ref} from "vue";
import {api,backend,applyDeviceIdentity,messageOf,type DeviceIdentity} from "../console/backend";
import {preferences,savePreferences,saveRefreshSeconds,notify,homeLogo} from "../console/state";
import SerialPortSettings from "@ihmeng/touch-ui/components/SerialPortSettings.vue";
import type { SerialPort } from "@ihmeng/touch-ui/logic/serialPorts";
import { ApiError, devices, loadEquipment, serialPorts } from "../console/backend";
import ChangePasswordSetting from "@ihmeng/touch-ui/components/ChangePasswordSetting.vue";
import LogoModeSetting from "@ihmeng/touch-ui/components/LogoModeSetting.vue";
import SystemLogs from "@ihmeng/touch-ui/components/SystemLogs.vue";
import SoftwareActions from "@ihmeng/touch-ui/components/SoftwareActions.vue";
import SoftwareUpdate from "@ihmeng/touch-ui/components/SoftwareUpdate.vue";
import { updateClient } from "../console/updateHandoff";
const emit = defineEmits<{ exited: [] }>();
const updateCheckedAt = ref("");
function onExited(message: string) {
  backend.unlocked = false;
  emit("exited");
  notify(message);
}
const section=ref('identity'),loading=ref(true),saving=ref(false),error=ref('');
const sections=[{id:'identity',name:'设备信息'},{id:'serial',name:'串口设置'},{id:'lock',name:'控制与锁定'},{id:'scripts',name:'脚本'},{id:'version',name:'软件更新'},{id:'logs',name:'运行日志'}];
const refreshSeconds=ref(preferences.refreshSeconds),refreshError=ref('');
const acquisitionInterval=ref(backend.acquisitionIntervalSeconds),acquisitionRevision=ref(1),acquisitionError=ref(''),acquisitionSaving=ref(false);
function saveRefresh(){refreshError.value=saveRefreshSeconds(Number(refreshSeconds.value));if(!refreshError.value)notify('设置已保存');}
async function saveAcquisition(){
  const val = Number(acquisitionInterval.value);
  if (!Number.isInteger(val) || val < 1 || val > 3600) { acquisitionError.value = "历史记录保存间隔须为 1–3600 秒的整数"; return; }
  acquisitionSaving.value = true; acquisitionError.value = "";
  try {
    const saved = await api<{interval_seconds:number;revision:number}>("acquisition-settings", "PUT", { interval_seconds: val, revision: acquisitionRevision.value });
    acquisitionInterval.value = saved.interval_seconds; acquisitionRevision.value = saved.revision;
    backend.acquisitionIntervalSeconds = saved.interval_seconds;
    notify("历史保存间隔已保存");
  } catch (e) { acquisitionError.value = messageOf(e); }
  finally { acquisitionSaving.value = false; }
}
const identity=ref<DeviceIdentity>({name:'',code:'',lock_screen_name:'',revision:'',code_editable:true});
const scripts=ref<{id:string;name:string}[]>([]);
async function load(){
  loading.value=true;
  try{
    identity.value=await api('device-settings');
    scripts.value=(await api('maintenance-scripts')).items;
    const acq = await api<{interval_seconds:number;revision:number}>('acquisition-settings');
    acquisitionInterval.value = acq.interval_seconds; acquisitionRevision.value = acq.revision;
    error.value='';
  }catch(e){error.value=messageOf(e);}finally{loading.value=false;}
}
async function save(){saving.value=true;try{const {name,code,lock_screen_name,revision}=identity.value;identity.value=await api('device-settings','PUT',{name,code,lock_screen_name,revision});applyDeviceIdentity(identity.value);notify('设备信息已保存');error.value='';}catch(e){error.value=messageOf(e);}finally{saving.value=false;}}
function changePassword(oldPin: string, newPin: string) {
  return api("access/password", "POST", { old_password: oldPin, new_password: newPin });
}
function inUse(id: string) { return devices.some(device => device.access.bus === id); }
const adapterLabels = ref<Record<string, string>>({});
async function detect() {
  const { ports, adapters } = await api<{ports: string[]; adapters?: { path: string; label: string }[]}>("equipment/serial-ports");
  adapterLabels.value = Object.fromEntries((adapters || []).map(row => [row.path, row.label]));
  return ports;
}
async function persist(ports: SerialPort[], revision: number, password?: string) {
  await api("equipment/serial-settings", "PUT", {base_revision: revision, serial_ports: ports, password});
  await loadEquipment();
}
onMounted(load);
</script>
<template><div class="screen-page system-page"><nav class="settings-navigation" aria-label="设置分类"><button v-for="item in sections" :key="item.id" :class="{active:section===item.id}" :aria-current="section===item.id?'page':undefined" @click="section=item.id">{{item.name}}<span aria-hidden="true">›</span></button></nav><div class="settings-content">
<form v-if="section==='identity'" class="form-surface identity-settings" @submit.prevent="save"><h2>设备信息</h2><div class="identity-fields"><label class="field">顶部栏名称<input v-model="identity.name" maxlength="40" required :disabled="loading||saving" /></label><label class="field">锁屏名称<input v-model="identity.lock_screen_name" maxlength="40" required :disabled="loading||saving" /></label><label class="field">设备编码<input v-model.trim="identity.code" maxlength="64" pattern="[A-Za-z0-9][A-Za-z0-9_\-]{0,63}" required placeholder="例如：02" :disabled="loading||saving||!identity.revision" /></label></div><LogoModeSetting :mode="homeLogo.mode.value" :save="homeLogo.save" @saved="notify('Logo显示已保存')" /><div class="identity-actions"><button class="primary" :disabled="loading||saving||!identity.revision">保存设备信息</button></div></form>
<SystemLogs v-if="section === 'logs'" :load="api" :version="backend.version" :message-of="messageOf" />
<SerialPortSettings v-if="section==='serial'" live :adapter-labels="adapterLabels" :ports="serialPorts" :revision="backend.revision" :available="backend.unlocked && backend.healthy && backend.connected"
  :load="loadEquipment" :detect="detect" :persist="persist" :in-use="inUse" :message-of="messageOf"
  :needs-password="e => e instanceof ApiError && e.confirmationRequired" @saved="notify('串口配置已保存')" />
<section v-if="section==='lock'" class="form-surface security-settings"><h2>控制与锁定</h2><div class="setting-row"><strong>无操作自动锁定</strong><select v-model.number="preferences.lockSeconds" aria-label="无操作锁定时间" @change="savePreferences"><option :value="30">30 秒</option><option :value="60">1 分钟</option><option :value="300">5 分钟</option><option :value="600">10 分钟</option><option :value="1800">30 分钟</option><option :value="0">不自动锁定</option></select></div><ChangePasswordSetting :save="changePassword" @saved="notify('锁屏密码已修改')" /><form @submit.prevent="saveAcquisition"><div class="setting-row"><label for="air-acq-interval"><strong>历史记录保存间隔（秒）</strong></label><input id="air-acq-interval" v-model.number="acquisitionInterval" type="number" min="1" max="3600" step="1" required :disabled="loading||acquisitionSaving" /></div><p v-if="acquisitionError" class="error-text" role="alert">{{acquisitionError}}</p><div class="identity-actions"><button class="primary" :disabled="loading||acquisitionSaving">保存历史间隔</button></div></form><form @submit.prevent="saveRefresh"><div class="setting-row"><label for="air-refresh"><strong>页面刷新间隔（秒）</strong></label><input id="air-refresh" v-model.number="refreshSeconds" type="number" min="1" max="60" step="1" required /></div><p v-if="refreshError" class="error-text" role="alert">{{refreshError}}</p><div class="identity-actions"><button class="primary">保存设置</button></div></form></section>
<section v-if="section==='scripts'" class="form-surface"><h2>脚本</h2><div v-if="!scripts.length" class="empty-state">暂无脚本</div></section>
<section v-if="section==='version'" class="form-surface version-settings"><h2>软件更新</h2><dl class="detail-list"><dt>软件名称</dt><dd>{{backend.softwareName}}</dd><dt>软件版本</dt><dd>{{backend.version}}</dd><dt>最近检查</dt><dd>{{ updateCheckedAt ? new Date(updateCheckedAt).toLocaleString("zh-CN", {hour12: false}) : "尚未检查" }}</dd></dl>
<SoftwareActions v-slot="{ close }" :logout="() => api('access', 'DELETE')" exit-description="关闭当前控制台窗口，后台采集和水箱控制继续运行。" @exited="onExited">
  <SoftwareUpdate @confirmed="close" :client="updateClient" :unlocked="backend.unlocked" :version="backend.version"
    :install-reason="backend.connected && backend.healthy ? '' : '设备服务尚未就绪。'" @changed="updateCheckedAt = $event" />
</SoftwareActions></section>
<p v-if="error" class="error-text air-settings-error" role="alert">{{error}}<button class="secondary" @click="load">重新载入</button></p>
</div></div></template>
<style scoped>
.system-page { display: grid; grid-template-columns: 204px minmax(0, 1fr); gap: 18px; min-height: 0; }
.settings-navigation { display: flex; flex-direction: column; gap: 6px; padding: 8px; background: #fff; border: 1px solid var(--line); border-radius: 12px; align-self: start; box-shadow: 0 1px 3px rgba(18, 42, 76, 0.04); }
.settings-navigation button { display: flex; justify-content: space-between; align-items: center; min-height: 50px; padding: 0 16px; color: #4f637d; background: transparent; border: 1px solid transparent; border-radius: 8px; text-align: left; font-size: 15px; }
.settings-navigation button:hover:not(.active) { background: #f4f8fd; color: var(--navy); }
.settings-navigation button.active { color: var(--blue-ink); background: var(--selection); border-color: #cfe0fb; font-weight: 700; }
.settings-content { min-width: 0; overflow-y: auto; background: #fff; border: 1px solid var(--line); border-radius: 12px; box-shadow: 0 1px 3px rgba(18, 42, 76, 0.04); }
.settings-content > .form-surface { padding: 28px; border: 0; box-shadow: none; background: transparent; }
.settings-content h2 { font-size: 20px; margin: 0; }
.identity-settings { display: flex; flex-direction: column; gap: 28px; }
.identity-fields { display: flex; flex-direction: column; gap: 22px; }
.identity-fields .field { display: grid; grid-template-columns: 120px minmax(0, 1fr); align-items: center; gap: 20px; }
.identity-fields input { min-width: 0; width: 100%; }
.identity-actions { display: flex; justify-content: flex-end; gap: 10px; padding-top: 24px; border-top: 1px solid var(--line); }
.security-settings .setting-row { min-height: 92px; border-bottom: 1px solid var(--line); }
.security-settings select { min-width: 200px; }
.security-settings input { width: 200px; }
.version-settings { display: flex; flex-direction: column; gap: 28px; align-items: flex-start; }
.version-settings .detail-list { width: 100%; }
@media (max-width: 760px) {
 .system-page { grid-template-columns: 1fr; grid-template-rows: auto minmax(0, 1fr); gap: 12px; }
 .settings-navigation { flex-direction: row; gap: 4px; }
 .settings-navigation button { flex: 1; padding: 8px; font-size: 14px; justify-content: center; }
 .settings-navigation span { display: none; }
 .settings-content > .form-surface { padding: 20px; }
 .identity-fields .field { grid-template-columns: 1fr; gap: 8px; }
}
</style>
