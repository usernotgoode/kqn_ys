<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from "vue";
import TouchDialog from "@ihmeng/touch-ui/components/TouchDialog.vue";
import EquipmentPassword from "@ihmeng/touch-ui/components/EquipmentPassword.vue";
import AppIcon from "@ihmeng/touch-ui/components/AppIcon.vue";
import {
  api, ApiError, loadEquipment, relayDrivers, serialPorts, backend,
  readingValue, isDeviceConnected, deviceStatus, messageOf, type Device,
} from "../console/backend";
import { notify } from "../console/state";
import { displayDevices, meterMetricText, transmitterReading } from "../console/airControls";
import {
  channelOwner, deviceDrafts, editDeviceDraft, nextRelayId, nextRelayName,
  outputChannelList, relayBoundDevices, relayChannelSummary, relayChannelsFor,
  validateDeviceDraft, type DeviceDraft,
} from "../console/deviceDrafts";

const kinds: Record<string, string> = {
  pressure: "液位压力",
  temperature: "温度",
  pump: "循环泵",
  solenoid: "补水阀",
  purifier: "净水器",
  energy_meter: "智能电表",
  relay: "继电器",
};
const accessNames: Record<string, string> = { rs485: "RS-485", tcp: "TCP", electrical: "电控" };
const selected = ref<Device | null>(null), draft = ref<DeviceDraft | null>(null);
const isNewRelay = ref(false);
const deletingRelay = ref<Device | null>(null);
const baseRevision = ref(0);
const selectedPort = computed(() => serialPorts.find(port => port.id === draft.value?.serialPort));
const passwordOpen = ref(false), busy = ref(false), error = ref("");
const available = computed(() => backend.connected && backend.healthy && backend.unlocked);
const isRelay = computed(() => selected.value?.kind === "relay");
const conflict = computed(() => selected.value && draft.value ? validateDeviceDraft(selected.value.id, draft.value, isRelay.value) : "");
const modules = computed(() => displayDevices.value.filter(device => device.kind === "relay" && outputChannelList(device.id).length > 0));
const serialDraft = computed(() => draft.value?.accessType === "rs485");
const readUnavailable = computed(() => !isRelay.value && serialDraft.value && !draft.value?.enabled
  && (!backend.relayReadAvailable || !["jixun_liquid_pressure", "jixun_temperature", "din_rail_energy_meter_rtu"].includes(draft.value?.protocol || "")));
const meterSummary = computed(() => {
  if (!selected.value || selected.value.kind !== "energy_meter" || !isDeviceConnected(selected.value.id)) return "—";
  return `${meterMetricText("total_energy", 2)} kWh · ${meterMetricText("active_power", 2)} kW`;
});
const selectedRelaySpec = computed(() => isRelay.value && draft.value?.protocol
  ? relayChannelSummary(relayChannelsFor(draft.value.protocol))
  : "选择设备型号后自动匹配输入/输出接口数量");
const channelGroups = computed(() => [
  { name: "输入通道", metrics: selected.value?.metrics.filter(metric => metric.key.startsWith("input:")) ?? [] },
  { name: "输出通道", metrics: selected.value?.metrics.filter(metric => metric.key.startsWith("output:")) ?? [] },
].filter(group => group.metrics.length > 0));

let mounted = true;
onBeforeUnmount(() => { mounted = false; });

function edit(device: Device) {
  baseRevision.value = backend.revision;
  isNewRelay.value = false;
  deletingRelay.value = null;
  selected.value = device;
  draft.value = editDeviceDraft(device);
  error.value = "";
  passwordOpen.value = false;
}

function addRelay() {
  baseRevision.value = backend.revision;
  isNewRelay.value = true;
  deletingRelay.value = null;
  const id = nextRelayId();
  const name = nextRelayName();
  const defaultDriver = relayDrivers[0] ?? { id: "pqw_8do_rtu", label: "品全微8路输出继电器", channels: { input: [], output: [1, 2, 3, 4, 5, 6, 7, 8] } };
  const defaultBus = serialPorts[0]?.id || "primary";
  selected.value = {
    id,
    name,
    kind: "relay",
    protocol: defaultDriver.id,
    protocol_id: defaultDriver.id,
    protocol_label: defaultDriver.label,
    enabled: true,
    address: null,
    access: { type: "rs485", bus: defaultBus },
    io_channels: defaultDriver.channels,
    metrics: [],
  };
  draft.value = {
    name,
    enabled: true,
    accessType: "rs485",
    protocol: defaultDriver.id,
    address: "",
    serialPort: defaultBus,
    host: "",
    port: "",
    module: "",
    channel: "",
  };
  error.value = "";
  passwordOpen.value = false;
}

function askDeleteRelay(device: Device) {
  const activeOwners = relayBoundDevices(device.id, true);
  if (activeOwners.length) {
    const names = activeOwners.map(item => item.access.channel ? `${item.name}（B${item.access.channel}）` : item.name).join("、");
    notify(`「${device.name}」正在被 ${names} 使用，请先停用对应设备或更换继电器`);
    return;
  }
  baseRevision.value = backend.revision;
  selected.value = null;
  draft.value = null;
  isNewRelay.value = false;
  deletingRelay.value = device;
  error.value = "";
  passwordOpen.value = false;
}

function close() {
  if (!busy.value) {
    selected.value = null;
    draft.value = null;
    isNewRelay.value = false;
    deletingRelay.value = null;
    passwordOpen.value = false;
    error.value = "";
  }
}

function changeAccess() {
  if (!draft.value) return;
  draft.value.enabled = false;
  Object.assign(draft.value, {
    protocol: selected.value?.protocol_options ? "" : selected.value?.protocol_id || "",
    address: "",
    serialPort: serialPorts[0]?.id || "primary",
    host: "",
    port: "",
    module: "",
    channel: "",
  });
}

async function submitSave(password?: string) {
  if (!available.value || busy.value) return;
  if (!deletingRelay.value && (!selected.value || !draft.value || conflict.value)) return;
  busy.value = true;
  error.value = "";
  try {
    const authField = password !== undefined ? { password } : {};
    if (deletingRelay.value) {
      const targetName = deletingRelay.value.name;
      await api("equipment/serial-settings", "PUT", {
        base_revision: baseRevision.value,
        delete_relay: deletingRelay.value.id,
        ...authField,
      });
      await loadEquipment();
      if (!mounted) return;
      passwordOpen.value = false;
      busy.value = false;
      close();
      notify(`已删除「${targetName}」`);
      return;
    }
    const current = selected.value!;
    const currentDraft = draft.value!;
    if (current.kind === "relay") {
      await api("equipment/serial-settings", "PUT", {
        base_revision: baseRevision.value,
        upsert_relay: {
          id: current.id,
          name: (currentDraft.name || current.name).trim(),
          protocol: currentDraft.protocol,
          address: currentDraft.address === "" ? null : Number(currentDraft.address),
          bus: currentDraft.serialPort,
        },
        ...authField,
      });
      delete deviceDrafts[current.id];
      await loadEquipment();
      if (!mounted) return;
      const added = isNewRelay.value;
      passwordOpen.value = false;
      busy.value = false;
      close();
      notify(added ? "继电器已添加并生效" : "继电器配置已保存");
      return;
    }
    if (currentDraft.accessType === "electrical") {
      await api("equipment/serial-settings", "PUT", {
        base_revision: baseRevision.value,
        device_id: current.id,
        enabled: currentDraft.enabled,
        module: currentDraft.module || "",
        channel: currentDraft.channel === "" ? null : Number(currentDraft.channel),
        ...authField,
      });
      delete deviceDrafts[current.id];
      await loadEquipment();
      if (!mounted) return;
      passwordOpen.value = false;
      busy.value = false;
      close();
      notify("设备配置已保存");
      return;
    }
    if (serialDraft.value) {
      const { protocol, address, serialPort } = currentDraft;
      await api("equipment/serial-settings", "PUT", {
        base_revision: baseRevision.value,
        device_id: current.id,
        protocol,
        address: address === "" ? null : Number(address),
        bus: serialPort,
        enabled: currentDraft.enabled,
        ...authField,
      });
      delete deviceDrafts[current.id];
      await loadEquipment();
      if (!mounted) return;
      passwordOpen.value = false;
      busy.value = false;
      close();
      notify("设备配置已保存");
      return;
    }
    deviceDrafts[current.id] = { ...currentDraft };
    passwordOpen.value = false;
    busy.value = false;
    close();
  } catch (e) {
    if (e instanceof ApiError && e.confirmationRequired) {
      error.value = password !== undefined ? messageOf(e) : "";
      passwordOpen.value = true;
    } else {
      error.value = messageOf(e);
    }
  } finally {
    busy.value = false;
  }
}

function protocolLabel(device: Device) {
  if (device.kind === "relay") {
    return relayDrivers.find(d => d.id === device.protocol)?.label || device.protocol_label || "—";
  }
  const row = editDeviceDraft(device);
  if (row.accessType === "electrical") {
    if (!row.module) return "未绑定继电器";
    return displayDevices.value.find(module => module.id === row.module)?.name || "—";
  }
  return row.protocol ? device.protocol_options?.[row.protocol] || device.protocol_label || "—" : "—";
}

function endpointLabel(device: Device) {
  if (device.kind === "relay") {
    const portName = serialPorts.find(p => p.id === device.access.bus)?.name || device.access.bus || "—";
    return device.address === null ? portName : `${portName} · 地址 ${device.address}`;
  }
  const row = editDeviceDraft(device);
  if (row.accessType === "electrical") {
    return !row.module || row.channel === "" ? "—" : `B${row.channel} 输出`;
  }
  if (row.accessType === "tcp") return `${row.host || "—"} / ${row.port || "—"}`;
  const portName = serialPorts.find(p => p.id === row.serialPort)?.name || row.serialPort || "";
  const addrText = `地址 ${row.address === "" ? "—" : row.address}`;
  return portName ? `${portName} · ${addrText}` : addrText;
}

const tabs = [{ id: "devices", label: "设备" }, { id: "relays", label: "继电器" }] as const;
const activeTab = ref<(typeof tabs)[number]["id"]>("devices");
const visibleDevices = computed(() => displayDevices.value.filter(device => (device.kind === "relay") === (activeTab.value === "relays")));

function navigateTabs(event: KeyboardEvent) {
  const index = tabs.findIndex(tab => tab.id === activeTab.value);
  const next = { ArrowLeft: 1 - index, ArrowRight: 1 - index, Home: 0, End: tabs.length - 1 }[event.key];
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
      <button v-if="activeTab === 'relays'" type="button" class="primary toolbar-add-button"
        :disabled="busy || !available" @click="addRelay">添加继电器</button>
    </div>
    <div id="equipment-list" :key="activeTab" class="data-surface equipment-surface" tabindex="0" role="tabpanel"
      :aria-labelledby="'equipment-tab-' + activeTab">
      <template v-if="activeTab === 'relays'">
        <table v-if="visibleDevices.length" class="equipment-table" aria-label="继电器列表">
          <colgroup><col style="width:18%" /><col style="width:23%" /><col style="width:23%" /><col style="width:14%" /><col style="width:9%" /><col style="width:13%" /></colgroup>
          <thead><tr><th>继电器名称</th><th>设备型号</th><th>接口规格</th><th>串口 / 地址</th><th>状态</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="device in visibleDevices" :key="device.id">
              <td><b>{{ device.name }}</b></td>
              <td>{{ protocolLabel(device) }}</td>
              <td><small>{{ relayChannelSummary(relayChannelsFor(device.protocol || '', device.io_channels)) }}</small></td>
              <td><small>{{ endpointLabel(device) }}</small></td>
              <td><span class="connection device-connection" :class="{ offline: !isDeviceConnected(device.id) }">{{ deviceStatus(device) }}</span></td>
              <td class="relay-actions">
                <button class="secondary" :aria-label="`${device.name}配置`" @click="edit(device)">设置</button>
                <button class="secondary danger-text" :aria-label="`删除${device.name}`" @click="askDeleteRelay(device)">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
        <p v-else class="equipment-empty" role="status">当前未添加继电器，请点击右上角“添加继电器”按现场设备型号添加。</p>
      </template>
      <template v-else>
        <table class="equipment-table" aria-label="设备列表">
          <colgroup><col style="width:24%" /><col style="width:12%" /><col style="width:13%" /><col style="width:26%" /><col style="width:14%" /><col style="width:11%" /></colgroup>
          <thead><tr><th>设备名称</th><th>类型</th><th>接入方式</th><th>协议 / 地址</th><th>状态</th><th>配置</th></tr></thead>
          <tbody>
            <tr v-for="device in visibleDevices" :key="device.id">
              <td><b>{{ device.name }}</b></td>
              <td>{{ kinds[device.kind] }}</td>
              <td>{{ accessNames[editDeviceDraft(device).accessType] || '—' }}</td>
              <td><span>{{ protocolLabel(device) }}</span><small>{{ endpointLabel(device) }}</small></td>
              <td><span class="connection device-connection" :class="{ offline: !isDeviceConnected(device.id) }">{{ deviceStatus(device) }}</span></td>
              <td><button class="secondary" :aria-label="`${device.name}配置`" @click="edit(device)">设置</button></td>
            </tr>
          </tbody>
        </table>
        <p v-if="!visibleDevices.length" class="equipment-empty" role="status">暂无设备</p>
      </template>
    </div>

    <TouchDialog v-if="selected && draft" title-id="air-device-title" @close="close">
      <form class="modal air-device-settings" :class="{ 'relay-settings': isRelay }" @submit.prevent="submitSave()">
        <div class="section-heading">
          <h2 id="air-device-title">{{ isRelay ? (isNewRelay ? "添加继电器" : `继电器 · ${selected.name}`) : selected.name }}</h2>
          <button type="button" class="icon-button" aria-label="关闭设备设置" :disabled="busy" @click="close"><AppIcon name="close" /></button>
        </div>
        <div v-if="!isRelay" class="setting-row">
          <strong>接入设备</strong>
          <button type="button" class="switch" role="switch" aria-label="接入设备" :aria-checked="draft.enabled"
            :class="{ on: draft.enabled }" :disabled="!available || busy || readUnavailable"
            @click="draft.enabled = !draft.enabled"><i /></button>
        </div>
        <div v-if="selected.kind === 'pressure'" class="setting-row">
          <strong>仪表读数</strong><span>{{ transmitterReading(selected.id) ?? "—" }}</span>
        </div>
        <div v-if="selected.kind === 'energy_meter'" class="setting-row">
          <strong>电表读数</strong><span>{{ meterSummary }}</span>
        </div>

        <fieldset class="air-access-fields" :disabled="!available || busy">
          <template v-if="isRelay">
            <label class="field">继电器名称<input v-model.trim="draft.name" maxlength="40" required placeholder="如：继电器1" /></label>
            <label class="field">设备型号<select v-model="draft.protocol" required>
              <option value="">选择设备型号</option>
              <option v-for="driver in relayDrivers" :key="driver.id" :value="driver.id">{{ driver.label }}</option>
            </select></label>
            <label class="field">串口<select v-model="draft.serialPort" required>
              <option value="">请选择串口</option>
              <option v-for="port in serialPorts" :key="port.id" :value="port.id">{{ port.name }}</option>
            </select></label>
            <label class="field">设备地址<input v-model.number="draft.address" type="number" min="1" max="247" step="1" required placeholder="1–247" /></label>
            <div class="relay-spec-banner"><span>接口规格</span><strong>{{ selectedRelaySpec }}</strong></div>
            <div v-if="selectedPort" class="field relay-port-format">
              <span>通信参数</span>
              <span>{{ selectedPort.path || '未指定端口' }} · {{ selectedPort.baudrate }} / {{ selectedPort.bytesize }}{{ selectedPort.parity }}{{ selectedPort.stopbits }}</span>
            </div>
          </template>
          <template v-else>
            <label class="field">接入方式<select v-model="draft.accessType" @change="changeAccess">
              <template v-if="['pump','solenoid','purifier'].includes(selected.kind)"><option value="electrical">电控</option></template>
              <template v-else><option value="rs485">RS-485</option><option value="tcp">TCP</option></template>
            </select></label>
            <template v-if="draft.accessType === 'electrical'">
              <label class="field">继电器<select v-model="draft.module" aria-label="继电器模块" :required="draft.enabled" @change="draft.channel = ''">
                <option value="">{{ modules.length ? "选择继电器" : "请先添加继电器" }}</option>
                <option v-for="module in modules" :key="module.id" :value="module.id">{{ module.name }}</option>
              </select></label>
              <label class="field">输出通道<select v-model="draft.channel" aria-label="输出通道" :required="draft.enabled" :disabled="!draft.module">
                <option value="">选择通道</option>
                <option v-for="channel in outputChannelList(draft.module)" :key="channel" :value="channel"
                  :disabled="!!channelOwner(selected.id, draft.module, channel)">
                  B{{ channel }}{{ channelOwner(selected.id, draft.module, channel) ? ` · ${channelOwner(selected.id, draft.module, channel)!.name}已占用` : "" }}
                </option>
              </select></label>
            </template>
            <template v-else>
              <label v-if="selected.protocol_options && draft.accessType === 'rs485'" class="field">温度计型号<select v-model="draft.protocol" @change="draft.enabled = false">
                <option value="">—</option>
                <option v-for="(label, id) in selected.protocol_options" :key="id" :value="id">{{ label }}</option>
              </select></label>
              <label v-else class="field">通信协议<select v-model="draft.protocol">
                <option value="">—</option>
                <option v-if="selected.protocol_options && selected.protocol_id" :value="selected.protocol_id">{{ selected.protocol_options[selected.protocol_id] }}</option>
                <option v-else-if="selected.protocol_id" :value="selected.protocol_id">{{ selected.protocol_label }}</option>
              </select></label>
              <label class="field">设备地址<input v-model.number="draft.address" type="number" min="1" :max="['jixun_temperature', 'jixun_liquid_pressure'].includes(draft.protocol) ? 255 : 247" step="1" placeholder="—" /></label>
              <template v-if="draft.accessType !== 'tcp'">
                <label class="field">串口<select v-model="draft.serialPort" :required="draft.address !== ''">
                  <option value="">请选择串口</option>
                  <option v-for="port in serialPorts" :key="port.id" :value="port.id">{{ port.name }}</option>
                </select></label>
                <div v-if="selectedPort" class="field">
                  <span>通信参数</span>
                  <span>{{ selectedPort.path || '未指定端口' }} · {{ selectedPort.baudrate }} / {{ selectedPort.bytesize }}{{ selectedPort.parity }}{{ selectedPort.stopbits }}</span>
                </div>
              </template>
              <template v-else>
                <label class="field">设备IP<input v-model="draft.host" type="text" maxlength="253" placeholder="—" /></label>
                <label class="field">端口<input v-model.number="draft.port" type="number" min="1" max="65535" step="1" placeholder="—" /></label>
              </template>
            </template>
          </template>
        </fieldset>

        <details v-if="isRelay && !isNewRelay && channelGroups.length" class="relay-readings">
          <summary>输入与输出状态</summary>
          <section v-for="group in channelGroups" :key="group.name" class="relay-io-group" :aria-label="group.name">
            <h3>{{ group.name }}</h3>
            <ul><li v-for="metric in group.metrics" :key="metric.key"><span>{{ metric.label }}</span><b>{{ isDeviceConnected(selected.id) ? readingValue(selected, metric) : "—" }}</b></li></ul>
          </section>
        </details>

        <p v-if="conflict" class="form-error" role="alert">{{ conflict }}</p>
        <p v-if="error && !passwordOpen" class="form-error" role="alert">{{ error }}</p>
        <p v-if="!available" class="form-error" role="alert">设备服务不可用，无法确认配置。</p>
        <div class="dialog-actions">
          <button type="button" class="secondary" :disabled="busy" @click="close">取消</button>
          <button class="primary" :disabled="busy || !available || !!conflict">{{ busy ? "正在应用…" : (isNewRelay ? "添加并应用" : "保存并应用") }}</button>
        </div>
      </form>
    </TouchDialog>

    <TouchDialog v-if="deletingRelay" title-id="delete-air-relay-title" @close="close">
      <div class="modal air-device-settings">
        <div class="section-heading">
          <h2 id="delete-air-relay-title">删除继电器</h2>
          <button type="button" class="icon-button" aria-label="关闭" :disabled="busy" @click="close"><AppIcon name="close" /></button>
        </div>
        <p class="dialog-copy">确认删除「{{ deletingRelay.name }}」？删除后如需使用可重新添加。</p>
        <p v-if="error && !passwordOpen" class="form-error" role="alert">{{ error }}</p>
        <div class="dialog-actions">
          <button type="button" class="secondary" :disabled="busy" @click="close">取消</button>
          <button type="button" class="primary danger-button" :disabled="busy || !available" @click="submitSave()">{{ busy ? "正在删除…" : "确认删除" }}</button>
        </div>
      </div>
    </TouchDialog>

    <EquipmentPassword v-if="passwordOpen" :busy="busy" :error="error" confirm-label="确认" busy-label="正在确认…"
      @confirm="submitSave" @change="error = ''" @close="passwordOpen = false" />
  </div>
</template>

<style scoped>
.subtabs button { min-width: 88px; }
.toolbar-add-button { margin-inline-start: auto; height: 46px; padding: 0 18px; }
.equipment-table td { height: 52px; padding: 5px 16px; }
.equipment-table td > span { display: block; }
.equipment-table small { display: block; margin-top: 2px; color: #52667a; overflow-wrap: anywhere; }
.air-device-settings { width: 640px; max-width: calc(100vw - 24px); max-height: calc(100dvh - 40px); overflow-y: auto; }
.air-access-fields { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px 20px; border: 0; padding: 16px 0; margin: 0; min-width: 0; }
.air-device-settings .dialog-actions { justify-content: flex-end; margin-top: 16px; padding-top: 16px; border-top: 1px solid var(--line); }
.air-device-settings .form-error { margin-top: 12px; }
.relay-settings { width: 720px; }
.relay-settings .air-access-fields { padding: 16px 0; gap: 12px 20px; }
.relay-settings .field { margin: 0; min-width: 0; }
.relay-spec-banner { grid-column: 1 / -1; display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 10px 14px; background: #f4f7fb; border: 1px solid var(--line); border-radius: 10px; font-size: 14px; }
.relay-spec-banner span { color: #52667a; }
.relay-spec-banner strong { color: var(--navy); font-weight: 650; }
.relay-port-format { grid-column: 1 / -1; display: flex; flex-direction: row; flex-wrap: wrap; align-items: baseline; gap: 8px; overflow-wrap: anywhere; }
.relay-readings { border-block: 1px solid var(--line); }
.relay-readings summary { min-height: 44px; padding: 12px 0; cursor: pointer; font-weight: 600; }
.relay-io-group { margin: 0 0 12px; }
.relay-io-group h3 { margin: 0 0 4px; font-size: 14px; color: var(--navy); }
.relay-io-group ul { display: grid; grid-template-columns: repeat(8, minmax(0, 1fr)); padding: 0; margin: 0; list-style: none; background: #f1f5f7; border-radius: 6px; }
.relay-io-group li { display: grid; justify-items: center; padding: 5px 2px; gap: 2px; }
.relay-io-group li span { color: #52667a; font-size: 14px; }
.relay-io-group li b { font-size: 15px; color: var(--navy); }
.relay-actions { display: flex; align-items: center; gap: 8px; }
.relay-actions button { padding: 0 12px; min-width: 58px; }
.danger-text { color: #b42318; }
.danger-button { background: #b42318; border-color: #b42318; }
@media(max-width:600px) { .relay-io-group ul { grid-template-columns: repeat(4, minmax(0, 1fr)); } }
@media(max-width:600px) { .equipment-surface { overflow-x: auto; }.equipment-table { min-width: 950px; }.air-access-fields { grid-template-columns: minmax(0,1fr); } }
</style>
