<script setup lang="ts">
import AppIcon from "./AppIcon.vue";
</script>
<template>
  <div class="screen-page energy-page">
    <div class="screen-toolbar"><h2>能耗管理</h2></div>
    <section class="data-surface empty-state has-custom-icon">
      <span class="energy-empty-badge" aria-hidden="true"><AppIcon name="energy" /></span>
      <strong>暂无能耗记录</strong>
    </section>
  </div>
</template>
<style scoped>
.energy-page { display: flex; flex-direction: column; gap: 12px; min-height: 0; }
.screen-toolbar h2 { font-size: 18px; margin: 0; }
.energy-empty-badge {
  width: 52px;
  height: 52px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  background: var(--selection);
  border: 1px solid #cfe0fb;
  color: var(--blue);
}
.energy-empty-badge :deep(.app-icon) { width: 24px; height: 24px; }
.empty-state strong { font-size: 16px; font-weight: 600; color: var(--muted); }
</style>
