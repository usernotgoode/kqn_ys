import { shallowRef } from "vue";

export interface InstallRequest { requestId: string; version: string }
export interface UpdateState {
  install_blocked_reason?: string;
  rebooted_after_install?: boolean;
  available: boolean; version: string; phase: string; message: string;
  request_id?: string; operation?: string; candidate: { version: string; release_id: string } | null;
  installed_version?: string; target_version?: string; checked_at?: string; busy: boolean; updating: boolean; recovery_required: boolean;
}

export interface UpdateClient {
  read(): Promise<UpdateState>;
  submit(payload: { action: string; release_id?: string }): Promise<{ request_id: string }>;
  messageOf(error: unknown): string;
  handoffUpdate(id: string, version: string): void;
  lockAfterInstall(): Promise<void>;
  forgetInstall(): void;
}

export function installResult(request: InstallRequest, status: UpdateState) {
  if (!status.available || status.request_id !== request.requestId || status.operation !== "install") return "waiting";
  if (status.phase === "failed") return "failed";
  const target = request.version || status.target_version;
  if (status.phase === "succeeded" && target && status.installed_version === target && status.version === target
    && (!status.target_version || status.target_version === target)
    && !status.busy && !status.updating && status.recovery_required === false) return "succeeded";
  return "waiting";
}

export const installSteps = ["核对停机条件", "下载并校验安装包", "备份与切换服务", "核对新版本"];
export function installStep(phase: string): number | undefined {
  return ({ preparing: 0, downloading: 1, backup: 2, stopping: 2, starting: 2, verifying: 3 } as Record<string, number>)[phase];
}

export function createUpdateClient(storageKey: string, actions: Pick<UpdateClient, "read" | "submit" | "messageOf">, logout: () => Promise<void>) {
  function restore(): InstallRequest | null {
    try {
      const value = JSON.parse(sessionStorage.getItem(storageKey) || "null");
      return value && typeof value.requestId === "string" && value.requestId && typeof value.version === "string" ? value : null;
    } catch { return null; }
  }
  const updateHandoff = shallowRef<InstallRequest | null>(restore());
  function forgetInstall() {
    try { sessionStorage.removeItem(storageKey); } catch { /* 存储不可用。 */ }
  }
  function handoffUpdate(requestId: string, version: string) {
    const request = { requestId, version };
    try { sessionStorage.setItem(storageKey, JSON.stringify(request)); } catch { /* 页面内仍可跟踪。 */ }
    updateHandoff.value = request;
  }
  async function resumeInstall() {
    if (updateHandoff.value) return;
    try {
      const status = await actions.read();
      if (!updateHandoff.value && status.available && status.operation === "install" && status.request_id && status.busy) {
        handoffUpdate(status.request_id, status.target_version || "");
      }
    } catch { /* 更新服务离线时仍允许进入正常锁屏。 */ }
  }
  return { ...actions, updateHandoff, handoffUpdate, resumeInstall, forgetInstall, lockAfterInstall: logout };
}
