<script setup lang="ts">
import { backend, numeric } from "../console/backend";

function frequency(id: string) {
  const value = backend.connected && backend.healthy ? numeric(backend.values[id], "frequency") : null;
  return value === null ? "—" : value.toFixed(1);
}
</script>

<template>
  <dl class="vfd-feedback" aria-label="变频器输出频率">
    <div v-for="index in [1, 2]" :key="index">
      <dt>变频器{{ index }} <span>输出频率</span></dt>
      <dd><strong>{{ frequency(`rear.vfd${index}`) }}</strong><small>Hz</small></dd>
    </div>
  </dl>
</template>

<style scoped>
.vfd-feedback { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; margin: 12px 0 0; padding-top: 12px; border-top: 1px solid var(--line); }
.vfd-feedback dt { font-size: 14px; }
.vfd-feedback dt span { display: block; margin-top: 3px; font-size: 12px; color: var(--muted); }
.vfd-feedback dd { display: flex; align-items: baseline; gap: 6px; margin: 4px 0 0; }
.vfd-feedback strong { font-size: 25px; font-variant-numeric: tabular-nums; }
.vfd-feedback small { font-size: 12px; color: var(--muted); }
</style>
