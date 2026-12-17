<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { beams } from "../console/state";
import { usePagination } from "@ihmeng/touch-ui/logic/pagination";
import PageControl from "@ihmeng/touch-ui/components/PageControl.vue";
const keyword = ref("");
const filtered = computed(() =>
  beams.filter((b) =>
    [b.id, b.name, b.bridge, b.type]
      .join(" ")
      .toLowerCase()
      .includes(keyword.value.trim().toLowerCase()),
  ),
);
const PAGE_SIZE = 8;
const { page, pages, rows } = usePagination(filtered, PAGE_SIZE, false);
watch(keyword, () => { page.value = 1; });
</script>
<template>
  <div class="screen-page beams-page">
    <div class="screen-toolbar">
      <input
        v-model="keyword"
        class="beam-search"
        placeholder="搜索名称、桥梁或梁片编号"
        aria-label="搜索梁片"
      />
    </div>
    <div class="data-surface">
      <table class="beam-table">
        <thead>
          <tr>
            <th>名称</th>
            <th>编号</th>
            <th>所属桥梁</th>
            <th>梁型</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="beam in rows" :key="beam.id">
            <td>
              <b>{{ beam.name }}</b>
            </td>
            <td>{{ beam.id }}</td>
            <td>{{ beam.bridge }}</td>
            <td>{{ beam.type }}</td>
          </tr>
        </tbody>
      </table>
      <div v-if="!rows.length" class="empty-state">未找到对应梁片</div>
    </div>
    <PageControl
      v-model="page"
      :pages="pages"
      :total="filtered.length"
      :page-size="PAGE_SIZE"
    />
  </div>
</template>

<style scoped>
.beams-page { display: flex; flex-direction: column; gap: 12px; min-height: 0; }
.data-surface { flex: 1; min-height: 0; overflow: auto; }
.beam-table { table-layout: fixed; width: 100%; }
.beam-table th { height: 44px; }
.beam-table td { height: 56px; padding: 8px 16px; overflow-wrap: anywhere; }
.beam-table th:nth-child(1), .beam-table th:nth-child(3) { width: 30%; }
.beam-table th:nth-child(2) { width: 24%; }
.beam-table th:nth-child(4) { width: 16%; }
@media (min-width: 700px) and (max-height: 775px) {
  .beams-page { gap: 8px; }
  .beam-table th { height: 40px; }
  .beam-table td { height: 48px; padding: 4px 16px; }
}
</style>
