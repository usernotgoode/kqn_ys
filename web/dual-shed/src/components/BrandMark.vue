<script setup lang="ts">
import DisplayAdjustmentControl from "./DisplayAdjustmentControl.vue";
import BrandLogos from "@ihmeng/touch-ui/components/BrandLogos.vue";
import { backend } from "../console/backend";
import { homeLogo } from "../console/state";
</script>
<template>
  <div class="brand-mark">
    <BrandLogos :mode="homeLogo.mode.value"><DisplayAdjustmentControl /></BrandLogos>
    <div>
      <strong :title="backend.deviceName">{{ backend.deviceName }}</strong
      ><span>{{ backend.deviceCode }}</span>
    </div>
  </div>
</template>
<style scoped>
.brand-mark { min-width: 0; flex: 1; }
.brand-mark > div { min-width: 0; }
.brand-mark strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
