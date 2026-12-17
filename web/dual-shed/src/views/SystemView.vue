<script setup lang="ts">
import { onMounted, ref } from "vue";
import SystemLogs from "@ihmeng/touch-ui/components/SystemLogs.vue";
import SoftwareActions from "@ihmeng/touch-ui/components/SoftwareActions.vue";
import SerialPortSettings from "../components/SerialPortSettings.vue";
import SoftwareUpdate from "../components/SoftwareUpdate.vue";
import MaintenanceScripts from "../components/MaintenanceScripts.vue";
import ChangePasswordSetting from "@ihmeng/touch-ui/components/ChangePasswordSetting.vue";
import LogoModeSetting from "@ihmeng/touch-ui/components/LogoModeSetting.vue";
import { preferences, savePreferences, notify, homeLogo } from "../console/state";
import { api, backend, sendCommand, messageOf, applyDeviceIdentity, type DeviceIdentity } from "../console/backend";

const section = ref("identity");
const sections = [{ id: "identity", name: "设备信息" }, { id: "control", name: "控制与锁定" }, { id: "serial", name: "串口设置" }, { id: "scripts", name: "脚本" }, { id: "version", name: "软件更新" }, { id: "logs", name: "运行日志" }];
const updateCheckedAt = ref("");
const emit = defineEmits<{ exited: [] }>();
function onExited(message: string) {
  backend.unlocked = false;
  emit("exited");
  notify(message);
}
const identity = ref<DeviceIdentity>({ lock_screen_name: "", name: "", code: "", revision: "", code_editable: true });
const loading = ref(true), saving = ref(false), error = ref("");
const acquisition = ref({ interval_seconds: 60, revision: 0 });
const acquisitionLoading = ref(true), acquisitionSaving = ref(false), acquisitionError = ref("");
async function loadAcquisition() {
  acquisitionLoading.value = true; acquisitionError.value = "";
  try { acquisition.value = await api("acquisition-settings"); }
  catch (e) { acquisitionError.value = messageOf(e); }
  finally { acquisitionLoading.value = false; }
}
async function saveAcquisition() {
  if (acquisitionSaving.value || !acquisition.value.revision) return;
  acquisitionSaving.value = true; acquisitionError.value = "";
  try {
    acquisition.value = await api("acquisition-settings", "PUT", { ...acquisition.value });
    notify("采集设置已保存");
  } catch (e) { acquisitionError.value = messageOf(e); }
  finally { acquisitionSaving.value = false; }
}
async function loadIdentity() {
  loading.value = true; error.value = "";
  try { identity.value = await api<DeviceIdentity>("device-settings"); }
  catch (e) { error.value = messageOf(e); }
  finally { loading.value = false; }
}
async function saveIdentity() {
  if (saving.value) return;
  saving.value = true; error.value = "";
  try {
    const { name, code, revision, lock_screen_name } = identity.value;
    identity.value = await api<DeviceIdentity>("device-settings", "PUT", { name, code, revision, lock_screen_name });
    applyDeviceIdentity(identity.value);
    notify("显示名称和设备编码已保存");
  } catch (e) { error.value = messageOf(e); }
  finally { saving.value = false; }
}
async function changeAuthority() {
  try { await sendCommand("set_authority", { authority: preferences.allowRemote ? "local" : "remote" }); }
  catch (e) { notify(messageOf(e)); }
}
function changePassword(oldPin: string, newPin: string) {
  return api("access/password", "POST", { old_password: oldPin, new_password: newPin });
}
onMounted(() => { void loadIdentity(); void loadAcquisition(); });
</script>
<template>
  <div class="screen-page system-page">
    <nav class="settings-navigation" aria-label="设置分类">
      <button v-for="item in sections" :key="item.id" :class="{ active: section === item.id }" :aria-current="section === item.id ? 'page' : undefined" @click="section = item.id">{{ item.name }}<span aria-hidden="true">›</span></button>
    </nav>
    <div class="settings-content">
      <form v-show="section === 'identity'" class="form-surface identity-settings" aria-label="设备信息" @submit.prevent="saveIdentity">
        <div class="section-heading"><h2>设备信息</h2></div>
        <div class="identity-fields">
          <label class="field">顶部栏名称<input v-model="identity.name" name="device-name" maxlength="40" required autocomplete="off" placeholder="例如：一号生产线" :disabled="loading || saving || !identity.revision" /></label>
          <label class="field">锁屏名称<input v-model="identity.lock_screen_name" name="lock-screen-name" maxlength="40" required autocomplete="off" :disabled="loading || saving || !identity.revision" /></label>
          <label class="field">设备编码<input v-model.trim="identity.code" name="device-code" maxlength="64" pattern="[A-Za-z0-9][A-Za-z0-9_\-]{0,63}" required autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="例如：02" :disabled="loading || saving || !identity.revision" /></label>
        </div>
        <LogoModeSetting :mode="homeLogo.mode.value" :save="homeLogo.save" @saved="notify('Logo显示已保存')" />
        <p v-if="error" class="error-text" role="alert">{{ error }}</p>
        <div class="identity-actions">
          <button v-if="error" class="secondary" type="button" :disabled="loading || saving" @click="loadIdentity">重新载入</button>
          <button class="primary" :disabled="loading || saving || !identity.revision || !backend.connected || backend.updating">{{ loading ? "正在读取…" : saving ? "保存中…" : "保存设备信息" }}</button>
        </div>
      </form>
      <section v-show="section === 'control'" class="form-surface security-settings" aria-label="控制与锁定">
        <div class="section-heading"><h2>控制与锁定</h2></div>
        <div class="setting-row"><strong>接受远程控制</strong><button class="switch" role="switch" aria-label="接受远程控制" :aria-checked="preferences.allowRemote" :class="{ on: preferences.allowRemote }" @click="changeAuthority"><i></i></button></div>
        <div class="setting-row">
          <strong>无操作自动锁定</strong>
          <select v-model.number="preferences.lockSeconds" aria-label="无操作锁定时间" @change="savePreferences">
            <option :value="30">30 秒</option><option :value="60">1 分钟</option><option :value="300">5 分钟</option><option :value="600">10 分钟</option><option :value="1800">30 分钟</option><option :value="0">不自动锁定</option>
          </select>
        </div>
        <ChangePasswordSetting v-if="section === 'control'" :save="changePassword" @saved="notify('锁屏密码已修改')" />
        <form class="acquisition-settings" aria-label="采集设置" @submit.prevent="saveAcquisition">
          <div class="setting-row">
            <label for="poll-interval"><strong>历史记录间隔（秒）</strong></label>
            <input id="poll-interval" v-model.number="acquisition.interval_seconds" type="number" min="1" max="3600" step="1" required inputmode="numeric" :disabled="acquisitionLoading || acquisitionSaving || !acquisition.revision" />
          </div>
          <div class="setting-row"><strong>离线报警去重间隔</strong><span>5 分钟</span></div>
          <p v-if="acquisitionError" class="form-error" role="alert">{{ acquisitionError }}</p>
          <div class="acquisition-actions">
            <button v-if="acquisitionError" type="button" class="secondary" :disabled="acquisitionLoading || acquisitionSaving" @click="loadAcquisition">重新载入</button>
            <button class="primary" :disabled="acquisitionLoading || acquisitionSaving || !acquisition.revision || !backend.healthy || backend.updating">{{ acquisitionSaving ? "保存中…" : "保存采集设置" }}</button>
          </div>
        </form>
      </section>
      <SystemLogs v-if="section === 'logs'" :load="api" :version="backend.version" :message-of="messageOf" />
      <SerialPortSettings v-if="section === 'serial'" />
      <MaintenanceScripts v-show="section === 'scripts'" />
      <section v-show="section === 'version'" class="form-surface version-settings" aria-label="软件更新">
        <div class="section-heading"><h2>软件更新</h2></div>
        <dl class="detail-list"><dt>当前设备</dt><dd>{{ backend.deviceName }}{{ backend.deviceCode ? `（${backend.deviceCode}）` : "" }}</dd><dt>软件版本</dt><dd>{{ backend.version }}</dd><dt>上次检查</dt><dd>{{ updateCheckedAt ? new Date(updateCheckedAt).toLocaleString("zh-CN", { hour12: false }) : "尚未检查" }}</dd></dl>
        <SoftwareActions v-slot="{ close }" :logout="() => api('access', 'DELETE')" exit-description="关闭当前控制台窗口，后台采集和养护任务继续运行。" @exited="onExited">
          <SoftwareUpdate @confirmed="close" @changed="updateCheckedAt = $event" />
        </SoftwareActions>
      </section>
    </div>
  </div>
</template>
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
.acquisition-settings input { width: 200px; }
.acquisition-actions { display: flex; justify-content: flex-end; gap: 12px; margin-top: 20px; }
.version-settings { display: flex; flex-direction: column; gap: 28px; align-items: flex-start; }
.version-settings .detail-list { width: 100%; }
.version-actions { display: flex; flex-wrap: wrap; gap: 12px; }
@media (min-width: 761px) and (max-height: 775px) {
 .settings-navigation button { min-height: 46px; }
 .settings-content > .form-surface { padding: 18px 24px; }
 .identity-settings { gap: 18px; }
 .identity-fields { gap: 14px; }
 .identity-actions { padding-top: 16px; }
 .security-settings .setting-row { min-height: 64px; padding: 8px 0; }
}
@media (max-width: 760px) {
 .system-page { grid-template-columns: 1fr; grid-template-rows: auto minmax(0, 1fr); gap: 12px; }
 .settings-navigation { flex-direction: row; gap: 4px; }
 .settings-navigation button { flex: 1; padding: 8px; font-size: 14px; justify-content: center; }
 .settings-navigation span { display: none; }
 .settings-content > .form-surface { padding: 20px; }
 .identity-fields .field { grid-template-columns: 1fr; gap: 8px; }
}
</style>
