<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref, watch } from "vue";
import AppIcon from "@ihmeng/touch-ui/components/AppIcon.vue";
import BrandMark from "./components/BrandMark.vue";
import LockScreen from "./components/LockScreen.vue";
import TouchInput from "@ihmeng/touch-ui/components/TouchInput.vue";
import TouchSelectMenu from "./components/TouchSelectMenu.vue";
import UpdateHandoff from "./components/UpdateHandoff.vue";
import { updateClient, updateHandoff } from "./console/updateHandoff";
import RealtimeView from "./views/RealtimeView.vue";
import DevicesView from "./views/DevicesView.vue";
import HistoryView from "./views/HistoryView.vue";
import AlarmsView from "./views/AlarmsView.vue";
import EnergyView from "./views/EnergyView.vue";
import BeamsView from "./views/BeamsView.vue";
import UploadView from "./views/UploadView.vue";
import SystemView from "./views/SystemView.vue";
import {
  preferences,
  clockNow,
  toast,
  notify,
  shedNames,
} from "./console/state";
import { startBackend, logout, backend } from "./console/backend";
let stopBackend = () => {};

const pages = [
  { label: "实时状态", icon: "overview", view: RealtimeView },
  { label: "设备管理", icon: "devices", view: DevicesView },
  { label: "历史数据", icon: "history", view: HistoryView },
  { label: "报警记录", icon: "bell", view: AlarmsView },
  { label: "能耗管理", icon: "energy", view: EnergyView },
  { label: "梁片管理", icon: "beam", view: BeamsView },
  { label: "上传管理", icon: "upload", view: UploadView },
  { label: "系统设置", icon: "settings", view: SystemView },
];
const active = ref(0),
  locked = ref(true);
let lastMono = performance.now(),
  lastWall = Date.now();
let timer: ReturnType<typeof setInterval>;
const blockingEvents = ["pointerdown", "keydown", "wheel"] as const;
function lock() {
  locked.value = true;
  void logout().catch(() => {});
}
function unlock() {
  lastMono = performance.now();
  lastWall = Date.now();
  locked.value = false;
}
function checkExpiry() {
  if (updateHandoff.value) return false;
  // 单调时钟负责持续时间，墙钟补充休眠期间浏览器暂停的时间。
  if (
    !locked.value &&
    preferences.lockSeconds > 0 &&
    Math.max(performance.now() - lastMono, Date.now() - lastWall) >=
      preferences.lockSeconds * 1000
  ) {
    lock();
    return true;
  }
  return false;
}
function activity(event: Event) {
  // 先判断是否已过期，避免唤醒后的第一次点击进入业务界面。
  if (checkExpiry()) {
    event.preventDefault();
    event.stopImmediatePropagation();
    return;
  }
  if (!locked.value) {
    lastMono = performance.now();
    lastWall = Date.now();
  }
}
function pointerMoveActivity() {
  if (locked.value) return;
  const now = performance.now();
  if (now - lastMono < 250) return;
  if (!checkExpiry()) {
    lastMono = now;
    lastWall = Date.now();
  }
}
onMounted(() => {
  void updateClient.resumeInstall();
  if (!updateHandoff.value) stopBackend = startBackend();
  for (const event of blockingEvents)
    window.addEventListener(event, activity, { capture: true, passive: false });
  window.addEventListener("pointermove", pointerMoveActivity, { capture: true, passive: true });
  window.addEventListener("focus", checkExpiry);
  document.addEventListener("visibilitychange", checkExpiry);
  timer = setInterval(() => {
    clockNow.value = new Date();
    if (!backend.unlocked && !locked.value) locked.value = true;
    checkExpiry();
  }, 500);
});
onBeforeUnmount(() => {
  clearInterval(timer);
  stopBackend();
  for (const event of blockingEvents) window.removeEventListener(event, activity, true);
  window.removeEventListener("pointermove", pointerMoveActivity, true);
  window.removeEventListener("focus", checkExpiry);
  document.removeEventListener("visibilitychange", checkExpiry);
});
watch(updateHandoff, value => { if (value) stopBackend(); });
</script>

<template>
  <UpdateHandoff v-if="updateHandoff" :key="updateHandoff.requestId" :request="updateHandoff" />
  <LockScreen v-else-if="locked" :now="clockNow" @unlock="unlock" />
  <div v-else class="console-shell">
    <header class="app-header">
      <BrandMark />
      <div class="header-right">
        <span v-if="!backend.healthy" role="status" class="offline-text">{{ backend.connected ? "采集服务未就绪" : "连接已断开" }}</span>
        <time
          >{{ clockNow.toLocaleDateString("zh-CN")
          }}<b>{{
            clockNow.toLocaleTimeString("zh-CN", { hour12: false })
          }}</b></time
        ><button class="header-lock" @click="lock">
          <AppIcon name="lock" />锁屏
        </button>
      </div>
    </header>
    <nav class="top-nav" aria-label="主菜单">
      <button
        v-for="(page, i) in pages"
        :key="page.label"
        :class="{ active: active === i }"
        :aria-current="active === i ? 'page' : undefined"
        @click="active = i"
      >
        <AppIcon :name="page.icon" /><span>{{ page.label }}</span>
      </button>
    </nav>
    <main class="workspace" :key="active">
      <SystemView v-if="pages[active]!.view === SystemView" @exited="locked = true; active = 0" />
      <component :is="pages[active]!.view" v-else />
    </main>
  </div>
  <TouchInput :locked="locked || !!updateHandoff" />
  <TouchSelectMenu v-if="!locked && !updateHandoff" />
  <div v-if="toast && !updateHandoff" class="toast" role="status">
    <AppIcon name="bell" />{{ toast }}
  </div>
</template>
