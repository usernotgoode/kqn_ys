<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from "vue";
import AppIcon from "./AppIcon.vue";
import { dateValue, daysInMonth, parseDateInput, fieldLabel, validateTouchValue, writeTouchValue, replaceSelection, deleteSelection, touchInputKind, numberInputKeys, canEditNumber } from "../logic/touchInput";

const props = defineProps<{ locked: boolean }>();
const target = shallowRef<HTMLInputElement | null>(null), dialog = ref<HTMLDialogElement | null>(null);
const editor = ref<HTMLInputElement | null>(null), selectionStart = ref(0), selectionEnd = ref(0), notice = ref("");
const draft = ref(""), error = ref(""), mode = ref<"letters" | "symbols" | "chinese">("letters"), upper = ref(false);
const composition = ref(""), candidatePage = ref(0), dictionary = shallowRef<Record<string, string[]>>({});
const parts = ref([2026, 1, 1, 0, 0]), selectedPart = ref(0);
const title = computed(() => target.value ? fieldLabel(target.value) : "输入内容");
const bottomDate = computed(() => target.value?.type === "datetime-local" && target.value?.dataset.touchPlacement === "bottom");
const kind = computed(() => bottomDate.value ? "text" : touchInputKind(target.value?.type || "text"));
const numberKeys = computed(() => kind.value === "number" && target.value ? numberInputKeys(target.value) : null);

const candidates = computed(() => (dictionary.value[composition.value] || []).slice(candidatePage.value * 6, candidatePage.value * 6 + 6));
const candidateCount = computed(() => dictionary.value[composition.value]?.length || 0);
const keys = computed(() => mode.value === "symbols"
  ? ["1234567890", "@#%&*()_+-", ":/.,?!='\"", "[]{}<>\\|;$", "^~`", "，。！？：；、（）", "“”‘’《》【】—…"] : ["1234567890", "qwertyuiop", "asdfghjkl", "zxcvbnm"]);
const dateLabels = ["年", "月", "日", "时", "分"];
const dateOptions = computed(() => {
  const index = selectedPart.value;
  if (index === 0) return Array.from({ length: 12 }, (_, i) => parts.value[0]! - 5 + i).filter(y => y >= 1900 && y <= 9999);
  const size = index === 1 ? 12 : index === 2 ? daysInMonth(parts.value[0]!, parts.value[1]!) : index === 3 ? 24 : 60;
  return Array.from({ length: size }, (_, i) => i + (index === 1 || index === 2 ? 1 : 0));
});
let restoring = false;
function close() {
  const previous = target.value;
  dialog.value?.close(); target.value = null; draft.value = ""; composition.value = ""; error.value = ""; notice.value = ""; selectionStart.value = selectionEnd.value = 0;
  restoring = true;
  if (previous?.isConnected && !props.locked) previous.focus({ preventScroll: true });
  restoring = false;
}
function editableTarget(event: Event): HTMLInputElement | null {
  if (restoring || props.locked || target.value || !(event.target instanceof HTMLElement) || event.target.closest(".touch-editor")) return null;
  const field = event.target;
  if (!(field instanceof HTMLInputElement) || field.hasAttribute("data-touch-native")
    || field.matches(":disabled") || field.readOnly || !touchInputKind(field.type)) return null;
  return field;
}
function preventNativeEdit(event: PointerEvent) {
  if (editableTarget(event)) event.preventDefault();
}
async function open(event: Event) {
  const field = editableTarget(event);
  if (!field) return;
  event.preventDefault(); event.stopPropagation();
  target.value = field; draft.value = field.value; error.value = ""; mode.value = "letters"; upper.value = false; composition.value = ""; candidatePage.value = 0; notice.value = ""; selectionStart.value = 0; selectionEnd.value = draft.value.length;
  if (bottomDate.value) draft.value = field.value.replace("T", " ");
  if (field.type === "datetime-local") {
    const date = field.value ? new Date(field.value) : new Date();
    parts.value = [date.getFullYear(), date.getMonth() + 1, date.getDate(), date.getHours(), date.getMinutes()]; selectedPart.value = 2;
  }
  await nextTick(); dialog.value?.showModal();
  if (editor.value) selectCurrent();
}
function captureSelection() {
  if (!editor.value) return;
  selectionStart.value = editor.value.selectionStart ?? 0;
  selectionEnd.value = editor.value.selectionEnd ?? selectionStart.value;
}
function nativeInput() { error.value = ""; notice.value = ""; composition.value = ""; captureSelection(); }
function beforeInput(event: InputEvent) {
  if (!numberKeys.value || event.data === null || !editor.value) return;
  captureSelection();
  const next = replaceSelection(draft.value, selectionStart.value, selectionEnd.value, event.data);
  if (!canEditNumber(next.value, numberKeys.value)) event.preventDefault();
}
function guardNumberClipboard(event: ClipboardEvent) {
  if (numberKeys.value) event.preventDefault();
}
async function updateDraft(result: { value: string; caret: number }) {
  draft.value = result.value; selectionStart.value = selectionEnd.value = result.caret;
  error.value = ""; notice.value = "";
  await nextTick(); editor.value?.focus(); editor.value?.setSelectionRange(result.caret, result.caret);
}
function selectCurrent() {
  editor.value?.focus(); editor.value?.select(); captureSelection();
}
function insert(text: string) {
  error.value = "";
  if (mode.value === "chinese" && /^[a-z]$/.test(text)) { composition.value += text; candidatePage.value = 0; return; }
  const next = replaceSelection(draft.value, selectionStart.value, selectionEnd.value, text);
  if (numberKeys.value && !canEditNumber(next.value, numberKeys.value)) return;
  void updateDraft(next);
}
function choose(word: string) {
  void updateDraft(replaceSelection(draft.value, selectionStart.value, selectionEnd.value, word));
  composition.value = ""; candidatePage.value = 0;
}
function backspace() {
  if (composition.value) composition.value = composition.value.slice(0, -1);
  else void updateDraft(deleteSelection(draft.value, selectionStart.value, selectionEnd.value));
  candidatePage.value = 0; error.value = "";
}
function clearDraft() { composition.value = ""; void updateDraft({value: "", caret: 0}); }
async function copyDraft() {
  if (kind.value === "password") return;
  const text = selectionEnd.value > selectionStart.value ? draft.value.slice(selectionStart.value, selectionEnd.value) : draft.value;
  const field = target.value;
  try { await navigator.clipboard.writeText(text); if (target.value === field) { notice.value = "已复制"; error.value = ""; } }
  catch { if (target.value === field) error.value = "无法写入剪贴板，请选中文字后复制"; }
}
async function pasteDraft() {
  const field = target.value;
  const start = selectionStart.value, end = selectionEnd.value, value = draft.value;
  try {
    const text = await navigator.clipboard.readText();
    if (!field || target.value !== field || props.locked || draft.value !== value) return;
    composition.value = "";
    await updateDraft(replaceSelection(value, start, end, text.replace(/[\r\n]+/g, " ")));
  } catch { if (target.value === field) error.value = "无法读取剪贴板，请在输入框中粘贴"; }
}
async function chinese() {
  mode.value = mode.value === "chinese" ? "letters" : "chinese"; composition.value = "";
  if (mode.value === "chinese" && !Object.keys(dictionary.value).length) {
    try {
      const response = await fetch(new URL("../logic/ime/pinyin.json", import.meta.url).href);
      if (!response.ok) throw new Error();
      dictionary.value = await response.json();
    }
    catch { error.value = "中文词库加载失败，请重新打开输入窗口"; }
  }
}
function confirm() {
  const field = target.value;
  if (!field || !field.isConnected || field.matches(":disabled") || field.readOnly || props.locked) { close(); return; }
  if (composition.value) { error.value = "请先选择候选汉字"; return; }
  if (bottomDate.value && !parseDateInput(draft.value)) { error.value = "请输入有效时间，格式为 YYYY-MM-DD HH:mm"; return; }
  const value = bottomDate.value ? parseDateInput(draft.value) : kind.value === "datetime-local" ? dateValue(parts.value) : draft.value;
  error.value = validateTouchValue(field, value);
  if (error.value) return;
  writeTouchValue(field, value); close();
}
function chooseDate(value: number) {
  parts.value[selectedPart.value] = value;
  parts.value[2] = Math.min(parts.value[2]!, daysInMonth(parts.value[0]!, parts.value[1]!));
}
function keydown(event: KeyboardEvent) {
  if (!target.value || kind.value === "datetime-local" || event.isComposing) return;
  if (event.target === editor.value) {
    if (event.key === "Enter") { event.preventDefault(); confirm(); }
    return; // Native caret movement, selection, IME, punctuation and clipboard shortcuts.
  }
  if (event.target instanceof HTMLButtonElement && ["Enter", " "].includes(event.key)) return;
  if (event.key === "Tab" || event.key === "Escape" || event.ctrlKey || event.metaKey || event.altKey) return;
  if (event.key === "Enter") { event.preventDefault(); confirm(); }
  else if (event.key === "Backspace") { event.preventDefault(); backspace(); }
  else if (event.key.length === 1) { event.preventDefault(); insert(event.key); }
}
function paste(event: ClipboardEvent) {
  if (numberKeys.value) { event.preventDefault(); return; }
  if (!target.value || kind.value === "datetime-local" || event.target === editor.value) return;
  const text = event.clipboardData?.getData("text");
  if (text) { event.preventDefault(); composition.value = ""; void updateDraft(replaceSelection(draft.value, selectionStart.value, selectionEnd.value, text.replace(/[\r\n]+/g, " "))); }
}
watch(() => props.locked, value => { if (value) close(); });
onMounted(() => { document.addEventListener("pointerdown", preventNativeEdit, true); document.addEventListener("click", open, true); });
onBeforeUnmount(() => { document.removeEventListener("pointerdown", preventNativeEdit, true); document.removeEventListener("click", open, true); close(); });
</script>

<template>
  <dialog ref="dialog" class="touch-editor" :class="{'bottom-date-editor':bottomDate, 'number-editor':numberKeys}" aria-labelledby="touch-title" @cancel.prevent="close" @keydown="keydown" @paste="paste" @copy="guardNumberClipboard" @cut="guardNumberClipboard">
    <template v-if="target">
      <header class="touch-heading"><h2 id="touch-title">{{ title }}</h2><button class="icon-button" aria-label="关闭输入窗口" @click="close"><AppIcon name="close" /></button></header>
      <template v-if="kind === 'datetime-local'">
        <div class="touch-date-parts"><button v-for="(label,index) in dateLabels" :key="label" :class="{selected:selectedPart === index}" :aria-pressed="selectedPart === index" @click="selectedPart = index"><b>{{ String(parts[index]).padStart(2,'0') }}</b>{{ label }}</button></div>
        <div class="touch-date-grid"><button v-for="value in dateOptions" :key="value" :class="{selected:parts[selectedPart] === value}" @click="chooseDate(value)">{{ String(value).padStart(2,'0') }}</button></div>
      </template>
      <template v-else>
        <div class="touch-value-row">
          <input ref="editor" v-model="draft" class="touch-value" :type="kind === 'password' ? 'password' : 'text'" inputmode="none" aria-label="当前输入" :autocomplete="kind === 'password' ? 'new-password' : 'off'" spellcheck="false" autocapitalize="off" @beforeinput="beforeInput" @input="nativeInput" @select="captureSelection" @click="captureSelection" @keyup="captureSelection" />
          <button v-if="numberKeys" type="button" class="secondary number-backspace" aria-label="退格" @pointerdown.prevent @click="backspace"><AppIcon name="backspace" /></button>
          <div v-else class="touch-edit-tools" @pointerdown.prevent><button class="secondary" @click="selectCurrent">全选</button><button v-if="kind !== 'password'" class="secondary" @click="copyDraft">复制</button><button class="secondary" @click="pasteDraft">粘贴</button><button class="secondary" @click="clearDraft">清空</button><button class="secondary" @click="backspace">退格</button></div>
        </div>
        <div v-if="numberKeys" class="number-keys" @pointerdown.prevent>
          <button v-for="digit in '123456789'" :key="digit" type="button" @click="insert(digit)">{{ digit }}</button>
          <button v-if="numberKeys.decimal" type="button" class="number-decimal" @click="insert('.')">.</button>
          <button type="button" class="number-zero" @click="insert('0')">0</button>
          <button v-if="numberKeys.negative" type="button" class="number-sign" aria-label="负号" @click="insert('-')">−</button>
        </div>
        <template v-else>
          <div v-if="mode === 'chinese'" class="touch-candidates" @pointerdown.prevent><span class="pinyin">{{ composition || '拼音' }}</span><button v-for="word in candidates" :key="word" @click="choose(word)">{{ word }}</button><button aria-label="上一组候选字" :disabled="candidatePage === 0" @click="candidatePage--">上一组</button><button aria-label="下一组候选字" :disabled="(candidatePage+1)*6 >= candidateCount" @click="candidatePage++">下一组</button></div>
          <div class="touch-keys" @pointerdown.prevent><div v-for="(row,index) in keys" :key="index" class="touch-key-row"><button v-for="key in row" :key="key" @click="insert(upper && mode === 'letters' ? key.toUpperCase() : key)">{{ upper && mode === 'letters' ? key.toUpperCase() : key }}</button></div></div>
          <div class="touch-key-tools" @pointerdown.prevent><button class="secondary" :aria-pressed="upper" @click="upper = !upper">{{ upper ? '大写' : '小写' }}</button><button class="secondary" @click="mode = mode === 'symbols' ? 'letters' : 'symbols'; composition = ''">{{ mode === 'symbols' ? '字母' : '标点 / 符号' }}</button><button v-if="kind !== 'password'" class="secondary" :aria-pressed="mode === 'chinese'" @click="chinese">中文</button><button class="secondary space-key" @click="insert(' ')">空格</button></div>
        </template>
      </template>
      <p v-if="notice" class="clipboard-notice" role="status">{{ notice }}</p>
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
      <footer class="touch-actions"><button class="secondary" @click="close">取消</button><button class="primary" @click="confirm">确认</button></footer>
    </template>
  </dialog>
</template>

<style scoped>
.touch-editor { width: min(920px, calc(100vw - 32px)); max-height: calc(100dvh - 32px); padding: 24px; border: 0; border-radius: 16px; background: var(--background); color: var(--navy); overflow-y: auto; overscroll-behavior: contain; box-shadow: 0 20px 64px #123e5638; }
.touch-editor::backdrop { background: #102e4266; }
.touch-heading,.touch-value-row,.touch-actions,.touch-key-tools,.touch-candidates { display: flex; align-items: center; gap: 10px; }
.touch-heading { justify-content: space-between; margin-bottom: 20px; }
.touch-value-row { margin-bottom: 14px; flex-wrap: wrap; }
.touch-edit-tools { display: flex; gap: 8px; }
.touch-edit-tools button { padding-inline: 12px; }
.clipboard-notice { margin-top: 12px; color: var(--blue-ink); }
.touch-value { flex: 1; min-width: 240px; height: 60px; caret-color: var(--blue); border: 1px solid var(--line); background: #fff; padding: 12px; border-radius: 8px; font-size: 24px; }
.touch-key-row { display: flex; justify-content: center; gap: 8px; margin-bottom: 8px; }
.touch-key-row button { flex: 1; max-width: 96px; height: 48px; padding: 0; font-size: 22px; background: #fff; border: 1px solid var(--line); border-radius: 8px; }
.number-editor { width: min(400px, calc(100vw - 32px)); }
.number-editor .touch-value-row { flex-wrap: nowrap; }
.number-editor .touch-value { min-width: 0; text-align: center; font-variant-numeric: tabular-nums; }
.number-backspace { flex: 0 0 60px; height: 60px; padding: 0; }
.number-keys { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; }
.number-keys button { height: 64px; padding: 0; font-size: 26px; background: #fff; border: 1px solid var(--line); }
.number-decimal { grid-column: 1; grid-row: 4; }
.number-zero { grid-column: 2; grid-row: 4; }
.number-sign { grid-column: 3; grid-row: 4; }
.touch-key-tools { margin-top: 12px; }
.space-key { flex: 1; }
.touch-actions { justify-content: flex-end; margin-top: 20px; }
.touch-actions button { min-width: 112px; }
.touch-date-parts { display: flex; gap: 12px; margin-bottom: 20px; }
.touch-date-parts button { flex: 1; gap: 10px; min-height: 68px; background: #fff; }
.touch-date-parts b { font-size: 28px; }
.touch-date-grid { display: grid; grid-template-columns: repeat(10,minmax(0,1fr)); gap: 8px; max-height: 390px; overflow-y: auto; }
.touch-date-grid button { padding: 0; min-height: 48px; background: #fff; }
.touch-editor button.selected { background: var(--blue); color: #fff; }
.touch-candidates { flex-wrap: wrap; min-height: 54px; margin-bottom: 10px; }
.touch-candidates button { padding-inline: 10px; background: #fff; }
.pinyin { min-width: 64px; max-width: 160px; overflow-wrap: anywhere; color: var(--blue-ink); }
.form-error { margin-top: 12px; }
.bottom-date-editor { position: fixed; inset: auto 0 0; margin: 0; width: 100%; max-width: none; max-height: calc(100dvh - 120px); border-radius: 16px 16px 0 0; padding: 20px max(24px, calc((100vw - 920px) / 2)); animation: date-slide-in 160ms ease-out; }
.bottom-date-editor .touch-heading { margin-bottom: 12px; }
.bottom-date-editor .touch-date-parts { margin-bottom: 12px; }
.bottom-date-editor .touch-date-parts button { min-height: 60px; }
.bottom-date-editor .touch-actions { margin-top: 12px; }
@keyframes date-slide-in { from { transform: translateY(100%); } to { transform: translateY(0); } }
@media(prefers-reduced-motion:reduce) { .bottom-date-editor { animation: none; } }
@media (max-width:650px) { .touch-editor { padding: 14px; } .touch-key-row { gap: 3px; } .touch-key-row button { font-size: 16px; } .touch-date-grid { grid-template-columns: repeat(5,minmax(0,1fr)); } .touch-date-parts { gap: 4px; } .touch-date-parts button { flex-direction: column; padding: 5px; } .touch-key-tools { flex-wrap: wrap; } }
</style>

