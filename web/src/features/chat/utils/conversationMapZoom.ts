export interface ConversationMapRect {
  x: number
  y: number
  width: number
  height: number
}

export interface ConversationMapCamera {
  x: number
  y: number
  zoom: number
}

/** Use the visible path as the geometry of the whole tree's close-up layout.
 * Every side branch follows the path at the same depth, including its varying
 * bubble heights and alignment. Interpolating this frame into the overview then
 * keeps sibling rows aligned throughout the semantic zoom.
 */
export function createConversationZoomFrame(
  overview: Record<string, ConversationMapRect>,
  bubbles: Record<string, ConversationMapRect>,
  viewport: { width: number; height: number },
  focusId?: string
) {
  const entries = Object.entries(bubbles).filter(([id, r]) => overview[id] && r.width > 0)
  const anchor = [...entries].sort(
    ([, a], [, b]) =>
      Math.abs(a.y + a.height / 2 - viewport.height / 2) -
      Math.abs(b.y + b.height / 2 - viewport.height / 2)
  )[0]
  const anchorMap = anchor ? overview[anchor[0]] : undefined
  // The horizontal camera aims at the selected node's existing lane, even if
  // the closest vertically visible message is a shared ancestor of all paths.
  const focus = (focusId && overview[focusId]) || anchorMap
  const axisX = focus ? focus.x + focus.width / 2 : viewport.width / 2
  const spine = entries
    .flatMap(([id, bubble]) => {
      const map = overview[id]
      return map ? [{ map, bubble }] : []
    })
    .sort((a, b) => a.map.y - b.map.y)
  const centerX = (r: ConversationMapRect) => r.x + r.width / 2
  const centerY = (r: ConversationMapRect) => r.y + r.height / 2
  const end = spine.at(-1)
  const previous = spine.at(-2)
  const nextDepth = end
    ? Math.min(
        ...Object.entries(overview)
          .filter(([id, r]) => !bubbles[id] && centerY(r) > centerY(end.map))
          .map(([, r]) => centerY(r) - centerY(end.map))
      )
    : Infinity
  // A historical endpoint may have descendants in its exact horizontal lane.
  // Expand every later row downward past the viewport, rather than treating it
  // as another chat bubble. Use one spacing scale so those rows keep their order.
  const continuationScale = end
    ? Math.max(
        1.8,
        previous
          ? (centerY(end.bubble) - centerY(previous.bubble)) /
              (centerY(end.map) - centerY(previous.map))
          : 1.8,
        (viewport.height + 48 + end.bubble.height / 2 - centerY(end.bubble)) / nextDepth
      )
    : 1.8
  const atDepth = (r: ConversationMapRect) => {
    const y = centerY(r)
    const first = spine[0]
    if (!first) return undefined
    if (end && y > centerY(end.map)) {
      return {
        ...end,
        y: centerY(end.bubble) + (y - centerY(end.map)) * continuationScale,
      }
    }
    if (spine.length === 1) {
      return { ...first, y: centerY(first.bubble) + (y - centerY(first.map)) * 1.8 }
    }
    const upperIndex = spine.findIndex((point) => centerY(point.map) >= y)
    const index = upperIndex < 0 ? spine.length - 2 : Math.max(0, upperIndex - 1)
    const a = spine[index] ?? first,
      b = spine[index + 1] ?? a
    const t = (y - centerY(a.map)) / (centerY(b.map) - centerY(a.map))
    // Clamp alignment and dimensions outside the captured message rows.
    const clamped = Math.max(0, Math.min(1, t))
    const interpolate = (u: ConversationMapRect, v: ConversationMapRect) => ({
      x: u.x + (v.x - u.x) * clamped,
      y: u.y + (v.y - u.y) * clamped,
      width: u.width + (v.width - u.width) * clamped,
      height: u.height + (v.height - u.height) * clamped,
    })
    return {
      map: interpolate(a.map, b.map),
      bubble: interpolate(a.bubble, b.bubble),
      y: centerY(a.bubble) + (centerY(b.bubble) - centerY(a.bubble)) * t,
    }
  }
  const naturalScale = Math.max(
    1,
    ...entries.map(([id, r]) => r.width / (overview[id]?.width ?? r.width))
  )
  const offscreenScales = Object.entries(overview)
    .filter(([id]) => !bubbles[id])
    .map(([, r]) => {
      const row = atDepth(r)
      if (!row) return 1
      const offset = centerX(r) - centerX(row.map)
      const halfWidth = ((r.width / row.map.width) * row.bubble.width) / 2
      const distance =
        offset < 0
          ? centerX(row.bubble) + halfWidth + 48
          : viewport.width - centerX(row.bubble) + halfWidth + 48
      return offset ? distance / Math.abs(offset) : 1
    })
  const scale = Math.max(1.8, naturalScale, ...offscreenScales)
  const translateX = viewport.width / 2 - axisX * scale
  const translateY =
    anchor && anchorMap
      ? anchor[1].y + anchor[1].height / 2 - (anchorMap.y + anchorMap.height / 2) * scale
      : viewport.height + 48 - Math.min(0, ...Object.values(overview).map((r) => r.y)) * scale
  const rects = Object.fromEntries(
    Object.entries(overview).map(([id, r]) => {
      const row = atDepth(r)
      if (!row)
        return [
          id,
          {
            x: r.x * scale + translateX,
            y: r.y * scale + translateY,
            width: r.width * scale,
            height: r.height * scale,
          },
        ]
      const width = (r.width / row.map.width) * row.bubble.width
      const height = (r.height / row.map.height) * row.bubble.height
      return [
        id,
        {
          x: centerX(row.bubble) + (centerX(r) - centerX(row.map)) * scale - width / 2,
          y: row.y - height / 2,
          width,
          height,
        },
      ]
    })
  )
  return { rects: { ...rects, ...bubbles }, scale, translateX, translateY }
}

export function conversationCloseupCamera(
  camera: ConversationMapCamera,
  viewportWidth: number,
  frame: ReturnType<typeof createConversationZoomFrame>
): ConversationMapCamera {
  return {
    x: (viewportWidth / 2 + camera.x) * frame.scale + frame.translateX - viewportWidth / 2,
    y: camera.y * frame.scale + frame.translateY,
    zoom: camera.zoom * frame.scale,
  }
}
