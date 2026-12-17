<script setup lang="ts">
import CompanyLogo from "./CompanyLogo.vue";
import dongfengLogo from "../assets/dongfeng-logo.png";
import type { LogoMode } from "../logic/logoPreference";

withDefaults(defineProps<{ mode?: LogoMode }>(), { mode: "dual" });
</script>

<template>
  <div class="brand-logos">
    <img v-if="mode === 'dual'" class="dongfeng-logo" :src="dongfengLogo" alt="东风标志" width="158" height="36" />
    <slot><CompanyLogo /></slot>
  </div>
</template>

<style scoped>
.brand-logos { display: inline-flex; flex-direction: row; align-items: center; gap: 12px; flex-shrink: 0; }
.dongfeng-logo { display: block; width: 158px; height: 36px; object-fit: contain; flex-shrink: 0; }
@media (max-width: 760px) {
  .brand-logos { gap: 8px; }
  .dongfeng-logo { width: 81px; height: auto; aspect-ratio: 158 / 36; }
}
</style>
