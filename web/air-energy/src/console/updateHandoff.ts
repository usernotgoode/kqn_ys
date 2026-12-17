import { createUpdateClient, type UpdateState } from "@ihmeng/touch-ui/logic/softwareUpdate";
import { api, backend, logout, messageOf } from "./backend";

export { installResult } from "@ihmeng/touch-ui/logic/softwareUpdate";
export type { InstallRequest, UpdateState } from "@ihmeng/touch-ui/logic/softwareUpdate";
export const updateClient = createUpdateClient("air-energy-cabinet.install", {
  read: () => api<UpdateState>("updates"),
  submit: payload => api<{ request_id: string }>("updates", "POST", payload),
  messageOf,
}, async () => {
  try {
    if (!backend.csrf) backend.csrf = (await api<{ csrf_token: string }>("status")).csrf_token;
    await logout();
  } catch { backend.unlocked = false; }
});
export const { updateHandoff } = updateClient;
