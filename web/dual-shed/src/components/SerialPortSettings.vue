<script setup lang="ts">
import { ref } from "vue";
import SerialPortSettings from "@ihmeng/touch-ui/components/SerialPortSettings.vue";
import { api, backend, loadEquipment, messageOf, PasswordRequired, saveEquipmentConfiguration } from "../console/backend";
import { devices, portConflict, serialPorts, type SerialPort } from "../console/equipment";
import { notify } from "../console/state";

function inUse(id: string) {
  return devices.some(d => d.access.type === "rs485" && d.access.bus === id);
}
function validate(ports: SerialPort[]) {
  for (const port of ports) {
    for (const device of devices) {
      if (device.enabled && device.access.type === "rs485" && device.access.bus === port.id) {
        const error = portConflict(port, device, device.protocol);
        if (error) return error;
      }
    }
  }
  return "";
}
const adapterLabels = ref<Record<string, string>>({});
async function detect() {
  const data = await api<{ports: string[]; adapters?: {path: string; label: string}[]}>("equipment/serial-ports");
  adapterLabels.value = Object.fromEntries((data.adapters ?? []).map(row => [row.path, row.label]));
  return data.ports;
}
const persist = (ports: SerialPort[], revision: number, password?: string) =>
  saveEquipmentConfiguration(backend.configuration, revision, password, ports);
</script>

<template>
  <SerialPortSettings live :adapter-labels="adapterLabels" :ports="serialPorts" :revision="backend.revision" :available="backend.healthy && !backend.updating"
    :load="loadEquipment" :detect="detect" :persist="persist" :in-use="inUse" :validate="validate"
    :message-of="messageOf" :needs-password="e => e instanceof PasswordRequired" @saved="notify('串口配置已生效')" />
</template>
