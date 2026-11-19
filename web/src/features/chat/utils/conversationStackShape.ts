/** One filled silhouette and one seam path, independent of tool count. */
export const STACK_STEP = 2.5
export function conversationStackShape(
  width: number,
  height: number,
  layers: number,
  step = STACK_STEP,
  radius = 14
) {
  const count = Math.min(3, Math.max(0, layers))
  const offset = count * step
  const r = Math.min(radius, width / 2, height / 2)
  const small = Math.min(6, r)
  const rect = (x: number, y: number) =>
    `M${x + r},${y} H${x + width - r} A${r},${r} 0 0 1 ${x + width},${y + r} V${y + height - r} A${r},${r} 0 0 1 ${x + width - r},${y + height} H${x + small} A${small},${small} 0 0 1 ${x},${y + height - small} V${y + r} A${r},${r} 0 0 1 ${x + r},${y} Z`
  if (!offset) return { outline: rect(0, 0), seams: '', offset }
  // Same-winding subpaths form the exact union, filled once rather than alpha-stacked.
  const outline = Array.from({ length: count + 1 }, (_, i) => rect(-i * step, i * step)).join(' ')
  // End each exposed edge where adjacent rounded cards intersect. Straight open
  // U-shapes leave floating ends at the top-left and overshoot the bottom-right.
  const crossing = Math.sqrt(Math.max(0, (r * r) / 2 - (step * step) / 4))
  const startX = r - step / 2 - crossing
  const startY = r + step / 2 - crossing
  const endX = width - r - step / 2 + crossing
  const endY = height - r + step / 2 + crossing
  // The front has a complete edge. Every rear card contributes only the edge
  // exposed beyond the preceding card, including the outermost bottom layer.
  const rearEdges = Array.from({ length: count }, (_, index) => {
    const i = index + 1
    const x = -i * step,
      y = i * step
    return `M${x + startX + step},${y + startY - step} A${r},${r} 0 0 0 ${x},${y + r} V${y + height - small} A${small},${small} 0 0 0 ${x + small},${y + height} H${x + width - r} A${r},${r} 0 0 0 ${x + endX + step},${y + endY - step}`
  }).join(' ')
  const seams = `${rect(0, 0)} ${rearEdges}`
  return { outline, seams, offset }
}
