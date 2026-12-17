import { reactive, ref } from "vue";
import { useLogoPreference } from "@ihmeng/touch-ui/logic/logoPreference";
export const homeLogo = useLogoPreference("air-cabinet-home-logo-mode-v1");
export const clockNow = ref(new Date());
const lockOptions=[0,30,60,300,600,1800];
function initialLock() { try { const value=Number(localStorage.getItem("air-cabinet-lock-seconds") ?? 300); return lockOptions.includes(value)?value:300; } catch {return 300;} }
function initialRefresh() {
 try {
  const value = Number(localStorage.getItem("air-cabinet-refresh-seconds") ?? 1);
  return Number.isInteger(value) && value >= 1 && value <= 60 ? value : 1;
 } catch { return 1; }
}
export const preferences=reactive({lockSeconds:initialLock(),refreshSeconds:initialRefresh()});
export const toast=ref("");
let timer:ReturnType<typeof setTimeout>;
export function notify(message:string) { toast.value=message;clearTimeout(timer);timer=setTimeout(()=>toast.value="",3500); }
export function savePreferences() {try {localStorage.setItem("air-cabinet-lock-seconds",String(preferences.lockSeconds));notify("设置已保存");}catch{notify("本机设置保存失败");}}
export function saveRefreshSeconds(value: number) {
 if (!Number.isInteger(value) || value < 1 || value > 60) return "请输入1–60之间的整数";
 try {
  localStorage.setItem("air-cabinet-refresh-seconds", String(value));
  preferences.refreshSeconds = value;
  return "";
 } catch { return "本机设置保存失败"; }
}
export function localDate(at:number) { const d=new Date(at);return new Date(at-d.getTimezoneOffset()*60000).toISOString().slice(0,16); }
export function dateTime(at:string|null) {return at?new Date(at).toLocaleString("zh-CN",{hour12:false}):"—";}
