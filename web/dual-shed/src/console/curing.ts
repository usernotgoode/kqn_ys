import { beams, sheds, type ShedId } from "./state";

export function beamSelectionError(shed: ShedId, beamId: string) {
  if (!beamId) return "";
  if (!beams.some((b) => b.id === beamId)) return "梁片不存在，请重新选择";
  const other = sheds[shed === "front" ? "rear" : "front"];
  return (other.running || other.mode === "manual") && other.beam === beamId
    ? "该梁片正在另一棚养护，请重新选择或不关联梁片"
    : "";
}
