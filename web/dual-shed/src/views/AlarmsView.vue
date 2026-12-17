<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import AppIcon from "@ihmeng/touch-ui/components/AppIcon.vue";
import { alarms, dateTime, localDate, notify } from "../console/state";
import { api, refreshAlarms, messageOf } from "../console/backend";
onMounted(() => { void refreshAlarms().catch(() => {}); });
const level = ref("全部级别"),
  status = ref("全部状态"),
  search = ref("");
const from = ref(localDate(Date.now() - 86400000)),
  to = ref(localDate(Date.now() + 60000));
const filtered = computed(() =>
  alarms.filter(
    (a) =>
      (level.value === "全部级别" || a.level === level.value) &&
      (status.value === "全部状态" || a.status === status.value) &&
      (a.text + a.device).includes(search.value) &&
      a.at >= new Date(from.value).getTime() &&
      a.at <= new Date(to.value).getTime(),
  ),
);
async function confirm(id: string) {
  try { await api(`events/${id}/ack`, "POST", {}); await refreshAlarms(); notify("报警已确认"); }
  catch (e) { notify(messageOf(e)); }
}

import TouchDialog from "@ihmeng/touch-ui/components/TouchDialog.vue";
import PageControl from "@ihmeng/touch-ui/components/PageControl.vue";
import { usePagination } from "@ihmeng/touch-ui/logic/pagination";
const filtersOpen = ref(false);
const { page, pages, rows } = usePagination(filtered);
</script>
<template>
  <div class="screen-page">
    <div class="screen-toolbar">
      <span class="alarm-summary"
        >未确认
        <b>{{ alarms.filter((a) => a.status === "未确认").length }}</b></span
      ><select v-model="status" aria-label="报警处理状态">
        <option>全部状态</option>
        <option>未确认</option>
        <option>已确认</option>
        <option>已恢复</option></select
      ><input
        v-model="search"
        class="search-input"
        placeholder="搜索设备或异常内容"
        aria-label="搜索报警"
      /><button class="secondary" @click="filtersOpen = true">
        时间 / 级别
      </button>
    </div>
    <div class="data-surface">
      <table>
        <thead>
          <tr>
            <th>发生时间</th>
            <th>设备 / 棚位</th>
            <th>异常内容</th>
            <th>级别</th>
            <th>状态</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in rows" :key="a.id">
            <td>{{ dateTime(a.at) }}</td>
            <td>{{ a.shed === "system" ? "系统" : a.shed === "front" ? "高温" : "低温" }} · {{ a.device }}</td>
            <td>{{ a.text }}</td>
            <td>
              <span
                class="alarm-level"
                :class="{
                  critical: a.level === '严重',
                  info: a.level === '提示',
                }"
                >{{ a.level }}</span
              >
            </td>
            <td>{{ a.status }}</td>
            <td>
              <button
                v-if="a.status === '未确认'"
                class="secondary"
                @click="confirm(a.id)"
              >
                确认</button
              ><span v-else>—</span>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="!rows.length" class="empty-state">没有符合条件的报警</div>
    </div>
    <PageControl
      v-model="page"
      :pages="pages"
      :total="filtered.length"
    /><TouchDialog
      v-if="filtersOpen"
      title-id="alarm-filter-title"
      @close="filtersOpen = false"
      ><form
        class="modal filter-modal"
        @submit.prevent="
          new Date(from) <= new Date(to)
            ? (filtersOpen = false)
            : notify('开始时间不能晚于结束时间')
        "
      >
        <div class="section-heading">
          <h2 id="alarm-filter-title">报警筛选</h2>
          <button
            type="button"
            class="icon-button"
            aria-label="关闭"
            @click="filtersOpen = false"
          >
            <AppIcon name="close" />
          </button>
        </div>
        <div class="form-grid">
          <label class="field"
            >开始时间<input
              type="datetime-local"
              v-model="from"
              required /></label
          ><label class="field"
            >结束时间<input
              type="datetime-local"
              v-model="to"
              required /></label
          ><label class="field"
            >报警级别<select v-model="level">
              <option>全部级别</option>
              <option>警告</option>
              <option>提示</option>
              <option>严重</option>
            </select></label
          >
        </div>
        <div class="dialog-actions">
          <button class="primary">应用筛选</button>
        </div>
      </form></TouchDialog
    >
  </div>
</template>
