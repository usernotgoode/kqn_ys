<script setup lang="ts">
import { computed, ref } from "vue";
import DeviceAccessFields from "../components/DeviceAccessFields.vue";
import TouchDialog from "@ihmeng/touch-ui/components/TouchDialog.vue";
import AppIcon from "@ihmeng/touch-ui/components/AppIcon.vue";
import EquipmentPassword from "@ihmeng/touch-ui/components/EquipmentPassword.vue";
import { notify } from "../console/state";
import {
  devices, relayDrivers, defaultAccess, nextRelayId, nextRelayName, relayBoundDevices,
  relayChannelSummary, shedLabel, protocolLabel, endpointLabel, accessLabels, bindingConflict,
  channelLabel, type ConfigRow, type Device,
} from "../console/equipment";
import {
  backend, loadEquipment, saveDevice, deleteRelay, saveEquipmentConfiguration,
  PasswordRequired, messageOf, isDeviceConnected,
} from "../console/backend";

const busy = ref(false);
const passwordOpen = ref(false), passwordError = ref("");
const editing = ref<Device | null>(null), draft = ref<ConfigRow | null>(null), baseRevision = ref(0);
const isNewRelay = ref(false);
const deletingRelay = ref<Device | null>(null);
const pendingInstalled = ref<boolean | null>(null);
const saveBlockReason = computed(() => {
  if (backend.updating) return "软件更新尚未完成，暂时无法应用配置。";
  if (!backend.connected || !backend.healthy) return "设备服务不可用，暂时无法应用配置。";
  return "";
});
const canConfigure = computed(() => !saveBlockReason.value && !!editing.value);
const conflict = computed(() => draft.value && editing.value ? bindingConflict(draft.value, editing.value.signal, editing.value) : "");

function edit(d: Device) {
  isNewRelay.value = false;
  deletingRelay.value = null;
  editing.value = d;
  draft.value = {
    id: d.id,
    ...(d.kind === "relay" ? { name: d.name } : {}),
    enabled: d.kind === "relay" ? true : d.enabled,
    protocol: d.protocol === "simulated" ? "" : d.protocol,
    address: d.address,
    access: { ...d.access },
  };
  baseRevision.value = backend.revision;
  passwordOpen.value = false;
  passwordError.value = "";
}

function addRelay() {
  const id = nextRelayId(backend.configuration.length ? backend.configuration : devices);
  const name = nextRelayName(devices);
  const defaultProtocol = relayDrivers[0]?.id ?? "pqw_8do_rtu";
  const access = defaultAccess("rs485");
  isNewRelay.value = true;
  deletingRelay.value = null;
  editing.value = {
    id,
    name,
    shed: "front",
    kind: "relay",
    access_methods: ["rs485"],
    protocol_hint: "",
    shared: true,
    signal: null,
    drivers: [...relayDrivers],
    available_protocols: [...relayDrivers],
    io_channels: relayDrivers[0]?.channels ?? { input: [], output: [] },
    enabled: true,
    protocol: defaultProtocol,
    address: null,
    access,
    online: null,
  };
  draft.value = { id, name, enabled: true, protocol: defaultProtocol, address: null, access: { ...access } };
  baseRevision.value = backend.revision;
  passwordOpen.value = false;
  passwordError.value = "";
}

function askDeleteRelay(d: Device) {
  const activeOwners = relayBoundDevices(d.id, true);
  if (activeOwners.length) {
    const summary = activeOwners
      .map(item => item.access.type === "electrical" && item.access.channel !== null
        ? `${item.name}（${channelLabel(item.signal, item.access.channel)}）`
        : item.name)
      .join("、");
    notify(`「${d.name}」正在被 ${summary} 使用，请先停用对应设备或更换继电器`);
    return;
  }
  editing.value = null;
  isNewRelay.value = false;
  deletingRelay.value = d;
  baseRevision.value = backend.revision;
  passwordOpen.value = false;
  passwordError.value = "";
}

function close() {
  if (!busy.value) {
    editing.value = null;
    isNewRelay.value = false;
    deletingRelay.value = null;
    passwordOpen.value = false;
    pendingInstalled.value = null;
  }
}

async function reload() {
  try { await loadEquipment(); } catch (e) { notify(messageOf(e)); }
}

async function save(password?: string) {
  if (busy.value || saveBlockReason.value) return;
  passwordError.value = "";
  busy.value = true;
  try {
    if (pendingInstalled.value !== null) {
      await saveEquipmentConfiguration(backend.configuration, baseRevision.value, password, undefined, pendingInstalled.value);
      notify("设备配置已生效");
    } else if (deletingRelay.value) {
      const targetName = deletingRelay.value.name;
      await deleteRelay(deletingRelay.value.id, baseRevision.value, password);
      notify(`已删除「${targetName}」`);
    } else {
      if (!draft.value || !canConfigure.value || conflict.value) return;
      const row = JSON.parse(JSON.stringify(draft.value)) as ConfigRow;
      if ((row.address as unknown) === "") row.address = null;
      if (editing.value?.kind === "relay") {
        row.enabled = true;
        row.name = (row.name || "").trim();
      } else {
        delete row.name;
      }
      if (row.access.type === "electrical" && (row.access.channel as unknown) === "") row.access.channel = null;
      await saveDevice(row, baseRevision.value, password);
      notify(isNewRelay.value ? "继电器已添加并生效" : "设备配置已生效");
    }
    passwordOpen.value = false;
    editing.value = null;
    isNewRelay.value = false;
    deletingRelay.value = null;
    pendingInstalled.value = null;
  } catch (e) {
    if (e instanceof PasswordRequired) passwordOpen.value = true;
    else if (editing.value || deletingRelay.value || passwordOpen.value) passwordError.value = messageOf(e);
    else { pendingInstalled.value = null; notify(messageOf(e)); }
  } finally { busy.value = false; }
}

function isConnected(d: Device) {
  return isDeviceConnected(d.id);
}

function toggleInstallation() {
  baseRevision.value = backend.revision;
  pendingInstalled.value = !backend.rearInstrumentsInstalled;
  void save();
}
const tabs = [{ id: "front", label: "高温棚" }, { id: "rear", label: "低温棚" }, { id: "relays", label: "继电器" }] as const;
const activeTab = ref<(typeof tabs)[number]["id"]>("front");
const visibleDevices = computed(() => devices.filter(d => (d.kind === "relay" ? "relays" : d.shed) === activeTab.value));

function navigateTabs(event: KeyboardEvent) {
  const index = tabs.findIndex(tab => tab.id === activeTab.value);
  const next = { ArrowLeft: (index + tabs.length - 1) % tabs.length, ArrowRight: (index + 1) % tabs.length,
    Home: 0, End: tabs.length - 1 }[event.key];
  if (next === undefined) return;
  event.preventDefault();
  activeTab.value = tabs[next]!.id;
  (event.currentTarget as HTMLElement).querySelectorAll<HTMLButtonElement>('[role="tab"]')[next]?.focus();
}
</script>

<template>
  <div class="screen-page equipment-page">
    <div class="screen-toolbar">
      <div class="subtabs" role="tablist" aria-label="设备分类" @keydown="navigateTabs">
        <button v-for="tab in tabs" :id="'equipment-tab-' + tab.id" :key="tab.id" type="button" role="tab"
          aria-controls="equipment-list" :aria-selected="activeTab === tab.id" :tabindex="activeTab === tab.id ? 0 : -1"
          :class="{ selected: activeTab === tab.id }" @click="activeTab = tab.id">{{ tab.label }}</button>
      </div>
      <label v-if="activeTab === 'rear'" class="instrument-option">
        电动球阀和流量计
        <button type="button" class="switch" role="switch" aria-label="电动球阀和流量计"
          :aria-checked="backend.rearInstrumentsInstalled" :class="{ on: backend.rearInstrumentsInstalled }"
          :disabled="busy || !!saveBlockReason || !backend.revision" @click="toggleInstallation"><i/></button>
      </label>
      <button v-if="activeTab === 'relays'" type="button" class="primary toolbar-add-button"
        :disabled="busy || !!saveBlockReason || !backend.revision" @click="addRelay">添加继电器</button>
    </div>
    <div id="equipment-list" :key="activeTab" class="data-surface equipment-surface" tabindex="0" role="tabpanel"
      :aria-labelledby="'equipment-tab-' + activeTab">
      <div v-if="!devices.length" class="equipment-empty">
        <p class="dialog-copy">{{ backend.connected ? "正在加载设备清单" : "设备清单暂未加载，请检查本机服务" }}</p>
        <button class="secondary" @click="reload">重新加载</button>
      </div>
      <template v-else-if="activeTab === 'relays'">
        <table v-if="visibleDevices.length" class="equipment-table" aria-label="继电器列表">
          <colgroup><col style="width:18%"/><col style="width:23%"/><col style="width:23%"/><col style="width:14%"/><col style="width:9%"/><col style="width:13%"/></colgroup>
          <thead><tr><th>继电器名称</th><th>设备型号</th><th>接口规格</th><th>串口 / 地址</th><th>状态</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="d in visibleDevices" :key="d.id">
              <td><b>{{ d.name }}</b></td>
              <td>{{ protocolLabel(d) }}</td>
              <td><small>{{ relayChannelSummary(d.io_channels) }}</small></td>
              <td><small>{{ endpointLabel(d) }}</small></td>
              <td><span class="connection device-connection" :class="{offline:!isConnected(d)}">{{ isConnected(d) ? "连通" : "未连通" }}</span></td>
              <td class="relay-actions">
                <button class="secondary" :aria-label="`${d.name}设置`" @click="edit(d)">设置</button>
                <button class="secondary danger-text" :aria-label="`删除${d.name}`" @click="askDeleteRelay(d)">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
        <div v-else class="equipment-empty" role="status">
          <p class="dialog-copy">当前未添加继电器，请点击右上角“添加继电器”按现场设备型号添加。</p>
        </div>
      </template>
      <template v-else>
        <table class="equipment-table" aria-label="设备列表">
          <colgroup><col style="width:27%"/><col style="width:9%"/><col style="width:18%"/><col style="width:24%"/><col style="width:11%"/><col style="width:11%"/></colgroup>
          <thead><tr><th>设备名称</th><th>棚位</th><th>接入方式</th><th>协议 / 地址</th><th>状态</th><th>配置</th></tr></thead>
          <tbody>
            <tr v-for="d in visibleDevices" :key="d.id">
              <td><b>{{ d.name }}</b></td><td>{{ shedLabel(d) }}</td>
              <td>{{ accessLabels[d.access.type] }}</td>
              <td><span>{{ protocolLabel(d) }}</span><small>{{ endpointLabel(d) }}</small></td>
              <td><span class="connection device-connection" :class="{offline:!isConnected(d)}">{{ isConnected(d) ? "连通" : "未连通" }}</span></td>
              <td><button class="secondary" :aria-label="`${shedLabel(d)}${d.name}配置`" @click="edit(d)">设置</button></td>
            </tr>
          </tbody>
        </table>
        <p v-if="!visibleDevices.length" class="equipment-empty" role="status">暂无设备</p>
      </template>
    </div>
    <TouchDialog v-if="editing && draft" title-id="device-title" @close="close">
      <form class="modal equipment-modal" @submit.prevent="save()">
        <div class="section-heading">
          <h2 id="device-title">{{ editing.kind === "relay" ? (isNewRelay ? "添加继电器" : `继电器 · ${editing.name}`) : `${shedLabel(editing)} · ${editing.name}` }}</h2>
          <button type="button" class="icon-button" aria-label="关闭" :disabled="busy" @click="close"><AppIcon name="close"/></button>
        </div>
        <p v-if="saveBlockReason" class="form-error" role="status">{{ saveBlockReason }}</p>
        <div v-if="editing.kind !== 'relay'" class="setting-row">
          <strong>接入设备</strong>
          <button type="button" class="switch" role="switch" aria-label="接入设备" :aria-checked="draft.enabled" :class="{on:draft.enabled}" :disabled="busy" @click="draft.enabled = !draft.enabled"><i/></button>
        </div>
        <p v-if="passwordError && !passwordOpen" class="form-error" role="alert">{{ passwordError }}</p>
        <DeviceAccessFields v-model="draft" :device="editing" :disabled="busy"/>
        <div class="dialog-actions">
          <button type="button" class="secondary" :disabled="busy" @click="close">取消</button>
          <button class="primary" :disabled="busy || !canConfigure || !!conflict">{{ busy ? "正在应用…" : (isNewRelay ? "添加并应用" : "保存并应用") }}</button>
        </div>
      </form>
    </TouchDialog>
    <TouchDialog v-if="deletingRelay" title-id="delete-relay-title" @close="close">
      <div class="modal equipment-modal">
        <div class="section-heading">
          <h2 id="delete-relay-title">删除继电器</h2>
          <button type="button" class="icon-button" aria-label="关闭" :disabled="busy" @click="close"><AppIcon name="close"/></button>
        </div>
        <p class="dialog-copy">确认删除「{{ deletingRelay.name }}」？删除后如需使用可重新添加。</p>
        <p v-if="passwordError && !passwordOpen" class="form-error" role="alert">{{ passwordError }}</p>
        <div class="dialog-actions">
          <button type="button" class="secondary" :disabled="busy" @click="close">取消</button>
          <button type="button" class="primary danger-button" :disabled="busy || !!saveBlockReason" @click="save()">{{ busy ? "正在删除…" : "确认删除" }}</button>
        </div>
      </div>
    </TouchDialog>
    <EquipmentPassword v-if="passwordOpen" :busy="busy" :error="passwordError" @confirm="save" @change="passwordError = ''"
      @close="passwordOpen = false; pendingInstalled = null" />
  </div>
</template>

<style scoped>
.subtabs button { min-width: 88px; }
.instrument-option { display: inline-flex; align-items: center; gap: 12px; margin-inline-start: auto; padding: 0 14px; height: 48px; background: #fff; border: 1px solid var(--line); border-radius: 10px; font-size: 14px; font-weight: 650; color: var(--navy); }
.toolbar-add-button { margin-inline-start: auto; height: 46px; padding: 0 18px; }
.equipment-table td { height: 52px; padding: 5px 16px; }
.equipment-modal { width: min(720px, calc(100vw - 40px)); max-height: calc(100dvh - 40px); overflow-y: auto; }
.equipment-modal .dialog-actions { margin-top: 20px; padding-top: 16px; border-top: 1px solid var(--line); }
.equipment-table small { overflow-wrap: anywhere; }
.relay-actions { display: flex; align-items: center; gap: 8px; }
.relay-actions button { padding: 0 12px; min-width: 58px; }
.danger-text { color: #b42318; }
.danger-button { background: #b42318; border-color: #b42318; }
</style>
