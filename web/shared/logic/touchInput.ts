export function touchInputKind(type: string) {
  if (type === "number" || type === "password" || type === "datetime-local") return type;
  if (["text", "search", "email", "url", "tel"].includes(type)) return "text";
  return null;
}

export function numberInputKeys(field: HTMLInputElement) {
  const minimum = Number(field.min);
  const step = Number(field.step || 1);
  const base = Number(field.min || field.getAttribute("value") || 0);
  return {
    decimal: field.step === "any" || !Number.isInteger(step) || !Number.isInteger(base),
    negative: !field.min || minimum < 0,
  };
}

export function canEditNumber(value: string, keys: ReturnType<typeof numberInputKeys>) {
  if (!/^-?\d*(\.\d*)?$/.test(value)) return false;
  return (keys.decimal || !value.includes(".")) && (keys.negative || !value.startsWith("-"));
}

export function fieldLabel(field: HTMLInputElement) {
  const label = field.labels?.[0]?.cloneNode(true) as HTMLElement | undefined;
  label?.querySelectorAll("input,select,textarea").forEach(control => control.remove());
  return field.getAttribute("aria-label") || label?.textContent?.trim() || "输入内容";
}

export function validateTouchValue(field: HTMLInputElement, value: string): string {
  const copy = field.cloneNode() as HTMLInputElement;
  copy.disabled = false; copy.readOnly = false; copy.value = value;
  if (value && !copy.value) return "请输入有效内容";
  if (field.maxLength > 0 && value.length > field.maxLength) return `最多输入${field.maxLength}个字符`;
  if (copy.validity.valueMissing) return "请填写此项";
  if (copy.validity.rangeUnderflow) return `数值不能小于${field.min}`;
  if (copy.validity.rangeOverflow) return `数值不能大于${field.max}`;
  if (copy.validity.stepMismatch) return `请按${field.step || "1"}的间隔输入`;
  if (copy.validity.patternMismatch || copy.validity.typeMismatch || copy.validity.badInput) return "输入格式不正确，请检查后重试";
  return "";
}

export function writeTouchValue(field: HTMLInputElement, value: string) {
  field.value = value;
  field.dispatchEvent(new Event("input", { bubbles: true }));
  field.dispatchEvent(new Event("change", { bubbles: true }));
}

export function daysInMonth(year: number, month: number) { return new Date(year, month, 0).getDate(); }
export function validDateParts(parts: number[]) {
  if (parts.length !== 5 || !parts.every(Number.isInteger)) return false;
  const [year, month, day, hour, minute] = parts as [number, number, number, number, number];
  return year >= 1900 && year <= 9999 && month >= 1 && month <= 12 && day >= 1 && day <= daysInMonth(year, month) && hour >= 0 && hour <= 23 && minute >= 0 && minute <= 59;
}
export function dateValue(parts: number[]) {
  const [year, month, day, hour, minute] = parts;
  if (!validDateParts(parts)) return "";
  const pad = (value: number) => String(value).padStart(2, "0");
  return `${year}-${pad(month!)}-${pad(day!)}T${pad(hour!)}:${pad(minute!)}`;
}
export function parseDateInput(value: string) {
  const match = value.trim().match(/^(\d{4})-(\d{1,2})-(\d{1,2})[ T](\d{1,2}):(\d{2})$/);
  return match ? dateValue(match.slice(1).map(Number)) : "";
}

/** DOM selection offsets use UTF-16; keep the caret next to the inserted text. */
export function replaceSelection(value: string, start: number, end: number, text: string) {
  const left = Math.max(0, Math.min(start, value.length));
  const right = Math.max(left, Math.min(end, value.length));
  return { value: value.slice(0, left) + text + value.slice(right), caret: left + text.length };
}
export function deleteSelection(value: string, start: number, end: number) {
  if (end > start) return replaceSelection(value, start, end, "");
  const previous = Array.from(value.slice(0, start)).at(-1) || "";
  return replaceSelection(value, start - previous.length, start, "");
}
