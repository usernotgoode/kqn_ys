import { ref } from "vue";

export type LogoMode = "single" | "dual";

export function useLogoPreference(storageKey: string) {
  function read(): LogoMode {
    try {
      return localStorage.getItem(storageKey) === "single" ? "single" : "dual";
    } catch {
      return "dual";
    }
  }
  const mode = ref<LogoMode>(read());
  function save(value: LogoMode): string {
    if (value !== "single" && value !== "dual") return "请选择Logo显示方式";
    try {
      localStorage.setItem(storageKey, value);
      mode.value = value;
      return "";
    } catch {
      return "本机设置保存失败，请重试";
    }
  }
  return { mode, save };
}
