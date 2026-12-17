<script setup lang="ts">
import BrandLogos from "./BrandLogos.vue";
import type { LogoMode } from "../logic/logoPreference";
import AppIcon from "./AppIcon.vue";
import companyQr from "../assets/company-qr.png";
import douyinQr from "../assets/douyin-qr.png";
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import PinPad from "./PinPad.vue";

const props = defineProps<{ now: Date; name: string; logoMode?: LogoMode; authenticate: (password: string) => Promise<unknown>; errorMessage: (error: unknown) => string }>();
const emit = defineEmits<{ unlock: [] }>();
const pin = ref(""), error = ref(""), busy = ref(false), expanded = ref(false);
const unlockBox = ref<HTMLElement>();
const minuteStamp = computed(() => Math.floor(props.now.getTime() / 60000) * 60000);
const minuteDate = computed(() => new Date(minuteStamp.value));
const clockIso = computed(() => minuteDate.value.toISOString());
const clockTime = computed(() => minuteDate.value.toLocaleTimeString("zh-CN", { hour12: false, hour: "2-digit", minute: "2-digit" }));
const clockDate = computed(() => minuteDate.value.toLocaleDateString("zh-CN", { year: "numeric", month: "long", day: "numeric" }));
const clockWeekday = computed(() => minuteDate.value.toLocaleDateString("zh-CN", { weekday: "long" }));
function edit(value: string) { pin.value = value; error.value = ""; }
function openKeypad() { expanded.value = true; }
function closeKeypad() {
  if (busy.value) return;
  expanded.value = false;
  edit("");
  if (unlockBox.value?.contains(document.activeElement)) (document.activeElement as HTMLElement)?.blur();
}
function outside(event: PointerEvent) {
  if (!unlockBox.value?.contains(event.target as Node)) closeKeypad();
}
function focusout(event: FocusEvent) {
  if (!unlockBox.value?.contains(event.relatedTarget as Node | null)) closeKeypad();
}
async function unlock() {
  if (busy.value || pin.value.length !== 6) return;
  busy.value = true; error.value = "";
  try {
    await props.authenticate(pin.value);
    emit("unlock");
  } catch (e) { error.value = props.errorMessage(e);
  } finally { pin.value = ""; busy.value = false; }
}
function keydown(event: KeyboardEvent) {
  if (busy.value || !expanded.value || event.ctrlKey || event.altKey || event.metaKey) return;
  if (/^[0-9]$/.test(event.key)) { event.preventDefault(); edit((pin.value + event.key).slice(0, 6)); }
  else if (event.key === "Backspace") { event.preventDefault(); edit(pin.value.slice(0, -1)); }
  else if (event.key === "Escape") { event.preventDefault(); closeKeypad(); }
  else if (event.key === "Enter" && pin.value.length === 6) { event.preventDefault(); void unlock(); }
}
function visibility() {
  if (document.hidden) { pin.value = ""; error.value = ""; expanded.value = false; }
}
onMounted(() => document.addEventListener("visibilitychange", visibility));
onBeforeUnmount(() => {
  pin.value = "";
  document.removeEventListener("visibilitychange", visibility);
});
</script>

<template>
  <main class="station-lock" @pointerdown="outside">
    <header class="lock-brand">
      <div class="lock-brand-row">
        <BrandLogos :mode="logoMode" />
        <h1>{{ name }}</h1>
      </div>
      <p>—— 节能高效，精控每一程。</p>
    </header>

    <section class="unlock-region" aria-label="密码解锁">
      <div ref="unlockBox" class="station-unlock" :class="{ expanded }" :aria-busy="busy" @keydown="keydown" @focusout="focusout">
        <div class="lock-clock">
          <time :datetime="clockIso">{{ clockTime }}</time>
          <div class="lock-date">
            <span>{{ clockDate }}</span>
            <span>{{ clockWeekday }}</span>
          </div>
        </div>
        <button v-if="expanded" type="button" class="keypad-close" aria-label="收起数字键盘" :disabled="busy" @click="closeKeypad"><AppIcon name="close" /></button>
        <!-- 使用可聚焦按钮承载密码显示，不创建浏览器可记忆的密码字段。 -->
        <button type="button" class="unlock-field" :disabled="busy" :aria-expanded="expanded" aria-controls="lock-pin-keyboard"
          :aria-label="`输入解锁密码，已输入 ${pin.length} 位`" @focus="openKeypad" @click="openKeypad">
          <AppIcon name="lock" />
          <span v-if="!pin.length" class="unlock-placeholder">{{ expanded ? "请输入六位密码" : "点击输入密码" }}</span>
          <span v-else class="pin-dots" aria-hidden="true"><i v-for="n in pin.length" :key="n"></i></span>
          <span v-if="expanded" class="pin-count" aria-hidden="true">{{ pin.length }}/6</span>
        </button>
        <div v-if="expanded" id="lock-pin-keyboard" class="unlock-keyboard">
          <p class="unlock-status" :class="{ 'has-error': error }" :role="error ? 'alert' : undefined">{{ error }}</p>
          <PinPad :model-value="pin" :disabled="busy" @update:model-value="edit" />
          <button type="button" class="primary unlock-submit" :disabled="pin.length !== 6 || busy" @click="unlock">{{ busy ? "正在解锁…" : "解锁" }}</button>
        </div>
      </div>
    </section>

    <footer class="lock-footer">
      <section class="lock-contact" aria-label="联系方式">
        <div class="contact-codes">
          <figure><img :src="companyQr" alt="售后微信二维码" /><figcaption>售后微信</figcaption></figure>
          <figure><img :src="douyinQr" alt="抖音二维码" /><figcaption>抖音</figcaption></figure>
        </div>
        <dl class="contact-details">
          <div><dt><AppIcon name="globe" />官网</dt><dd>www.ihmeng.cn</dd></div>
          <div><dt><AppIcon name="phone" />售后电话</dt><dd>15036199698</dd></div>
        </dl>
      </section>
    </footer>
  </main>
</template>

<style scoped>
.station-lock {
  min-height: 100dvh; display: grid; grid-template-rows: auto 1fr auto; gap: 12px;
  padding: 36px 48px 28px; color: var(--blue-ink); isolation: isolate;
  background: #eaf0f7 url("../assets/lock-background.jpg") center / cover no-repeat;
  position: relative;
}
.station-lock::before {
  content: ""; position: absolute; inset: 0; z-index: -1;
  background: linear-gradient(180deg, rgba(247,250,254,.96) 0%, rgba(244,248,253,.88) 22%, rgba(235,243,252,.42) 52%, rgba(244,248,253,.92) 88%);
}
.lock-brand { display: flex; flex-direction: column; align-items: center; gap: 8px; min-width: 0; padding-top: 12px; }
.lock-brand-row { display: flex; align-items: center; justify-content: center; gap: 20px; min-width: 0; max-width: 100%; flex-shrink: 0; }
.lock-brand :deep(.company-logo) { width: 92px; height: 54px; border-radius: 0; }
.lock-brand h1 { margin: 0; font-size: 44px; line-height: 54px; font-weight: 700; color: #133468; overflow-wrap: anywhere; text-wrap: balance; }
.lock-brand p { margin: 0; font-size: 18px; line-height: 1.5; color: #35567e; letter-spacing: .08em; }
.unlock-region { display: grid; place-items: center; min-width: 0; }
.station-unlock {
  width: min(100%, 420px);
  padding: 24px 28px;
  position: relative;
  background: rgba(255, 255, 255, 0.94);
  border: 1px solid rgba(226, 236, 248, 0.98);
  border-radius: 20px;
  box-shadow: 0 14px 36px rgba(15, 38, 74, 0.13);
  contain: layout paint;
}
.station-unlock.expanded {
  padding: 20px 26px 22px;
}
.keypad-close { position: absolute; top: 12px; right: 12px; width: 40px; min-height: 40px; display: grid; place-items: center; border: 0; border-radius: 8px; background: #eef3fa; color: var(--muted); padding: 0; touch-action: manipulation; }
.keypad-close:hover { background: #dde7f6; color: var(--navy); }
.unlock-field { width: 100%; min-height: 58px; display: flex; align-items: center; gap: 14px; padding: 12px 18px; border: 1px solid #b5c6dc; background: #fff; color: var(--blue-ink); border-radius: 12px; box-shadow: 0 4px 14px rgba(17,42,77,.07); touch-action: manipulation; }
.expanded .unlock-field { min-height: 52px; box-shadow: none; border-color: var(--blue); }
.unlock-field > .app-icon { width: 20px; height: 20px; flex-shrink: 0; color: var(--blue); }
.unlock-placeholder { color: #526884; font-size: 17px; font-weight: 500; }
.pin-count { margin-left: auto; color: var(--muted); font-size: 14px; font-variant-numeric: tabular-nums; }
.pin-dots { display: flex; align-items: center; gap: 14px; }
.pin-dots i { display: block; width: 10px; height: 10px; background: var(--blue); border-radius: 50%; }
.unlock-status { min-height: 24px; margin: 0; padding-block: 3px; line-height: 18px; font-size: 13px; color: var(--danger); overflow-wrap: anywhere; }
.station-unlock :deep(.pin-pad) { gap: 8px; }
.station-unlock :deep(.pin-pad button) { min-height: 48px; background: #fff; border-color: #d4dfec; color: var(--navy); font-size: 22px; font-weight: 600; font-variant-numeric: tabular-nums; border-radius: 10px; }
.station-unlock :deep(.pin-pad button:nth-last-child(3)), .station-unlock :deep(.pin-pad button:last-child) { font-size: 15px; font-weight: 500; color: #4a607a; }
.station-unlock :deep(.pin-pad button:hover:not(:disabled)) { background: var(--selection); border-color: #aac2e8; }
.station-unlock :deep(.pin-pad button:active:not(:disabled)) { background: #d4e2f9; border-color: var(--blue); }
.unlock-submit { width: 100%; min-height: 48px; margin-top: 10px; border-radius: 10px; font-size: 16px; touch-action: manipulation; }
.unlock-submit:disabled { background: #dfe7f1; border-color: #dfe7f1; color: #6d7f96; box-shadow: none; }
.lock-clock { display: flex; flex-direction: column; align-items: center; gap: 6px; margin-bottom: 16px; }
.lock-clock time { font-family: "Segoe UI", system-ui, sans-serif; font-size: 54px; font-weight: 600; line-height: 1; color: #153566; font-variant-numeric: tabular-nums; letter-spacing: -.02em; }
.expanded .lock-clock { margin-bottom: 12px; }
.expanded .lock-clock time { font-size: 38px; }
.lock-date { display: flex; flex-wrap: wrap; justify-content: center; gap: 10px; font-size: 14px; line-height: 1.4; color: #476282; font-weight: 500; }
.lock-footer { display: flex; align-items: end; justify-content: flex-end; }
.lock-contact {
  display: flex;
  align-items: center;
  gap: 20px;
  padding: 10px 18px;
  background: rgba(255, 255, 255, 0.93);
  border: 1px solid rgba(220, 231, 245, 0.96);
  border-radius: 14px;
  box-shadow: 0 8px 24px rgba(15, 38, 74, 0.08);
}
.contact-codes { display: flex; gap: 14px; }
.contact-codes figure { margin: 0; display: flex; flex-direction: column; align-items: center; }
.contact-codes img { width: 88px; height: 88px; display: block; object-fit: contain; background: #fff; padding: 5px; border: 1px solid #dde6f2; border-radius: 8px; }
.contact-codes figcaption { margin-top: 4px; text-align: center; font-size: 12px; font-weight: 500; color: #435d7d; }
.contact-details { margin: 0; display: flex; flex-direction: column; gap: 12px; padding-left: 4px; border-left: 1px solid #dfe8f3; padding-inline-start: 16px; }
.contact-details dt { display: flex; align-items: center; gap: 6px; font-size: 12px; color: #4f6785; }
.contact-details .app-icon { width: 15px; height: 15px; color: var(--blue); }
.contact-details dd { margin: 2px 0 0; font-size: 18px; font-weight: 650; color: #163666; font-variant-numeric: tabular-nums; }
@media (min-width: 700px) and (max-height: 775px) {
  .station-lock { height: 100dvh; padding: 16px 36px 14px; gap: 8px; overflow-y: auto; }
  .lock-brand { padding-top: 0; gap: 4px; }
  .lock-brand :deep(.company-logo) { width: 76px; height: 44px; }
  .lock-brand h1 { font-size: 36px; line-height: 44px; }
  .lock-brand p { font-size: 16px; }
  .station-unlock { padding: 18px 24px; }
  .station-unlock.expanded { padding: 14px 22px 16px; }
  .lock-clock { margin-bottom: 12px; gap: 4px; }
  .lock-clock time { font-size: 46px; }
  .expanded .lock-clock { margin-bottom: 8px; }
  .expanded .lock-clock time { font-size: 32px; }
  .expanded .unlock-field { min-height: 46px; padding: 8px 16px; }
  .unlock-status { min-height: 20px; padding-block: 2px; }
  .station-unlock :deep(.pin-pad) { gap: 6px; }
  .station-unlock :deep(.pin-pad button) { min-height: 44px; font-size: 20px; }
  .unlock-submit { min-height: 44px; margin-top: 8px; }
  .lock-contact { padding: 8px 14px; gap: 16px; }
  .contact-codes img { width: 72px; height: 72px; padding: 4px; }
  .contact-details { gap: 8px; }
  .contact-details dd { font-size: 16px; }
}
@media (max-width: 760px) {
  .station-lock { padding: 20px; gap: 14px; }
  .lock-brand-row { gap: 12px; }
  .lock-brand :deep(.company-logo) { width: 54px; height: 32px; }
  .lock-brand h1 { font-size: 26px; line-height: 32px; }
  .lock-brand p { font-size: 15px; letter-spacing: 0; }
  .lock-clock time { font-size: 40px; }
  .lock-contact { margin-left: auto; gap: 14px; padding: 8px 12px; }
  .contact-codes img { width: 74px; height: 74px; }
  .contact-details dd { font-size: 16px; }
}
</style>
