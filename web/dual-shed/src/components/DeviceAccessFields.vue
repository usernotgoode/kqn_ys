<script setup lang="ts">
import { computed } from "vue";
import {
  accessLabels, displayRegisters, type RegisterKey, defaultAccess, devices, relayDrivers,
  relayChannels, relayChannelSummary, serialPorts, channelLabel, channelOwner, bindingConflict,
  type ConfigRow, type Device, type Access,
} from "../console/equipment";

const props = defineProps<{ device: Device; disabled: boolean }>();
const row = defineModel<ConfigRow>({ required: true });
const isRelay = computed(() => props.device.kind === "relay");
const protocols = computed(() => {
  const source = isRelay.value && !props.device.drivers.length ? relayDrivers : props.device.drivers;
  return source.filter(p => p.id !== "simulated" && (p.access || "rs485") === row.value.access.type);
});
const selectedProtocol = computed(() => protocols.value.find(p => p.id === row.value.protocol));
const selectedRelaySpec = computed(() => isRelay.value && row.value.protocol ? relayChannelSummary(relayChannels(row.value.protocol)) : "选择设备型号后自动匹配输入/输出接口数量");
const zoneLabels = ["高温棚标题", "高温棚读数", "低温棚标题", "低温棚读数"];
function changeZone(index: number, event: Event) {
  const access = row.value.access;
  if (access.type !== "rs485") return;
  const input = event.target as HTMLInputElement;
  const zones = [...(access.display_zones ?? [null, null, null, null])];
  zones[index] = input.value === "" ? null : input.valueAsNumber;
  access.display_zones = zones;
}
function changeRegister(key: RegisterKey, event: Event) {
  if (row.value.access.type !== "rs485") return;
  const input = event.target as HTMLInputElement;
  row.value.access[key] = input.value === "" ? null : input.valueAsNumber;
}
const signalKey = computed(() => props.device.signal || "output");
const modules = computed(() => devices.filter(d => d.kind === "relay" && (d.io_channels?.[signalKey.value]?.length ?? 0) > 0));
const selectedModule = computed(() => row.value.access.type === "electrical" && row.value.access.module
  ? modules.value.find(m => row.value.access.type === "electrical" && m.id === row.value.access.module)
  : undefined);
const channels = computed(() => selectedModule.value?.io_channels?.[signalKey.value] || []);
const conflict = computed(() => bindingConflict(row.value, props.device.signal, props.device));
function changeModule() {
  if (row.value.access.type === "electrical" && (!selectedModule.value || !channels.value.includes(row.value.access.channel!))) {
    row.value.access.channel = null;
  }
}
function changeAccess(event: Event) {
  const type = (event.target as HTMLSelectElement).value as Access["type"];
  row.value.access = defaultAccess(type, props.device.signal);
  row.value.protocol = "";
  row.value.address = null;
}
function changeProtocol() {
  const p = selectedProtocol.value;
  const access = row.value.access;
  if (access.type !== "rs485") return;
  if (!p?.display_zones) delete access.display_zones;
  if (!p?.temperature_register) {
    for (const [key] of displayRegisters) delete access[key];
  }
}
</script>

<template>
  <fieldset class="device-access-fields" :disabled="disabled">
    <div class="form-grid">
      <template v-if="isRelay">
        <label class="field">继电器名称<input v-model.trim="row.name" maxlength="40" required placeholder="如：继电器1" /></label>
        <label class="field">设备型号<select v-model="row.protocol" required @change="changeProtocol">
          <option value="">选择设备型号</option>
          <option v-for="p in protocols" :key="p.id" :value="p.id">{{ p.label }}</option>
        </select></label>
        <template v-if="row.access.type === 'rs485'">
          <label class="field">串口<select v-model="row.access.bus" aria-label="串口"><option v-for="p in serialPorts" :key="p.id" :value="p.id">{{ p.name }}{{ p.path ? `（${p.path}）` : "" }}</option></select></label>
          <label class="field">设备地址<input v-model.number="row.address" type="number" min="1" max="247" inputmode="numeric" required /></label>
        </template>
        <div class="relay-spec-banner"><span>接口规格</span><strong>{{ selectedRelaySpec }}</strong></div>
      </template>
      <template v-else>
        <label class="field">接入方式<select :value="row.access.type" @change="changeAccess">
          <option v-for="method in device.access_methods" :key="method" :value="method">{{ accessLabels[method] }}</option>
        </select></label>
        <template v-if="row.access.type !== 'electrical'">
          <label class="field">协议<select v-model="row.protocol" :required="row.enabled" @change="changeProtocol">
            <option value="">{{ protocols.length ? '选择协议' : '—' }}</option>
            <option v-for="p in protocols" :key="p.id" :value="p.id">{{ p.label }}</option>
          </select></label>
          <template v-if="row.access.type === 'rs485'">
            <label class="field">串口<select v-model="row.access.bus" aria-label="串口"><option v-for="p in serialPorts" :key="p.id" :value="p.id">{{ p.name }}{{ p.path ? `（${p.path}）` : "" }}</option></select></label>
            <label class="field">设备地址<input v-model.number="row.address" type="number" min="1" max="247" inputmode="numeric" :required="row.enabled && row.protocol !== 'simulated'"/></label>
            <template v-if="selectedProtocol?.temperature_register">
              <label v-for="[key, label] in displayRegisters" :key="key" class="field">{{ label }}寄存器
                <input :value="row.access[key] ?? ''" @input="changeRegister(key, $event)" type="number" min="0" max="65534" step="1" inputmode="numeric" />
              </label>
            </template>
            <div v-if="selectedProtocol?.display_zones" class="display-zone-fields">
              <label v-for="(label, i) in zoneLabels" :key="label" class="field">{{ label }}分区号
                <input type="number" min="0" max="255" step="1" inputmode="numeric" :required="row.enabled"
                  :value="row.access.display_zones?.[i] ?? ''" @input="changeZone(i, $event)" />
              </label>
            </div>
          </template>
          <template v-else-if="row.access.type === 'tcp'">
            <label class="field">IP 地址<input v-model.trim="row.access.host" :required="row.enabled" autocapitalize="off" :spellcheck="false"/></label>
            <label class="field">端口<input v-model.number="row.access.port" type="number" min="1" max="65535" inputmode="numeric" required/></label>
            <label class="field">设备地址<input v-model.number="row.address" type="number" min="1" max="247" inputmode="numeric" :required="row.enabled"/></label>
          </template>
        </template>
        <template v-else>
          <label class="field">继电器<select v-model="row.access.module" :required="row.enabled" @change="changeModule">
            <option value="">{{ modules.length ? "选择继电器" : "请先添加继电器" }}</option>
            <option v-for="m in modules" :key="m.id" :value="m.id">{{ m.name }}</option>
          </select></label>
          <label class="field">{{ device.signal === 'input' ? '输入通道' : '输出通道' }}<select v-model="row.access.channel" :required="row.enabled" :disabled="!selectedModule"><option :value="null">选择通道</option><option v-for="channel in channels" :key="channel" :value="channel" :disabled="!!channelOwner(row, device.signal, channel)">{{ channelLabel(device.signal, channel) }}{{ channelOwner(row, device.signal, channel) ? ` · ${channelOwner(row, device.signal, channel)!.name}已占用` : '' }}</option></select></label>
        </template>
      </template>
    </div>
    <p v-if="conflict" class="form-error" role="alert">{{ conflict }}</p>
  </fieldset>
</template>

<style scoped>
.device-access-fields { border: 0; padding: 0; margin: 0; min-width: 0; }
.form-grid { gap: 14px 20px; }
.display-zone-fields { grid-column: 1 / -1; display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 14px; }
.display-zone-fields .field { margin-bottom: 0; }
.relay-spec-banner { grid-column: 1 / -1; display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 10px 14px; background: #f4f7fb; border: 1px solid var(--line); border-radius: 10px; font-size: 14px; }
.relay-spec-banner span { color: var(--muted); }
.relay-spec-banner strong { color: var(--navy); font-weight: 650; }
@media (max-width: 600px) { .display-zone-fields { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
