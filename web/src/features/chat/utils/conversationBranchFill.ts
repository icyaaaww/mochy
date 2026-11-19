export type EdgeCoverage = Record<string, number>

/** A prefix of each highlighted edge remains painted. Withdraw leaf-first,
 * preserving the common prefix, then paint the destination ancestor-first. */
export function createBranchFill(
  current: EdgeCoverage,
  targetPath: string[],
  lengths: Record<string, number>,
  depths: Record<string, number>
) {
  const target = targetPath.slice(1)
  const retained = new Set(target)
  const from = { ...current }
  const length = (id: string) => Math.max(1, lengths[id] ?? 1)
  const retreat = Object.keys(from)
    .filter((id) => !retained.has(id) && (from[id] ?? 0) > 0)
    .sort((a, b) => (depths[b] ?? 0) - (depths[a] ?? 0))
  const retreatDistance = retreat.reduce((sum, id) => sum + (from[id] ?? 0) * length(id), 0)
  const fillDistance = target.reduce((sum, id) => sum + (1 - (from[id] ?? 0)) * length(id), 0)
  const retreatDuration = retreatDistance ? 80 : 0
  const fillDuration = fillDistance ? 140 : 0
  const duration = retreatDuration + fillDuration

  function sample(elapsed: number): EdgeCoverage {
    const result = { ...from }
    let remove =
      retreatDistance * (retreatDuration ? Math.min(1, Math.max(0, elapsed / retreatDuration)) : 1)
    for (const id of retreat) {
      const painted = (from[id] ?? 0) * length(id)
      const consumed = Math.min(remove, painted)
      result[id] = Math.max(0, (painted - consumed) / length(id))
      remove -= consumed
    }
    let fill =
      fillDistance *
      (fillDuration ? Math.min(1, Math.max(0, (elapsed - retreatDuration) / fillDuration)) : 1)
    for (const id of target) {
      const existing = from[id] ?? 0
      const consumed = Math.min(fill, (1 - existing) * length(id))
      result[id] = Math.min(1, existing + consumed / length(id))
      fill -= consumed
    }
    return result
  }
  return { duration, sample }
}
