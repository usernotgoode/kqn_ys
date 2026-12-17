/** 在有序历史采样中吸附距离点击时刻最近的采样点；超出容差范围则不吸附。 */
export function sampleIndexAtTime(
  rows: readonly { at: number }[],
  at: number,
  maxDistanceMs = 300_000,
): number | null {
  if (!rows.length || !Number.isFinite(at)) return null;
  let left = 0, right = rows.length;
  while (left < right) {
    const middle = Math.floor((left + right) / 2);
    if (rows[middle]!.at < at) left = middle + 1;
    else right = middle;
  }
  let best: number | null = null;
  let bestDist = Infinity;
  for (const idx of [left - 1, left]) {
    if (idx >= 0 && idx < rows.length) {
      const dist = Math.abs(rows[idx]!.at - at);
      if (dist < bestDist) {
        bestDist = dist;
        best = idx;
      }
    }
  }
  const tolerance = Number.isFinite(maxDistanceMs) ? Math.max(1000, maxDistanceMs) : Infinity;
  return best !== null && bestDist <= tolerance ? best : null;
}
