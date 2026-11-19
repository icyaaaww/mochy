import type { ConversationMapRect } from './conversationMapZoom'

export function minimapProjection(rects: ConversationMapRect[], width = 180, height = 120) {
  const left = Math.min(0, ...rects.map((r) => r.x)) - 60
  const top = Math.min(0, ...rects.map((r) => r.y)) - 60
  const right = Math.max(180, ...rects.map((r) => r.x + r.width)) + 60
  const bottom = Math.max(64, ...rects.map((r) => r.y + r.height)) + 60
  const scale = Math.min((width - 16) / (right - left), (height - 16) / (bottom - top))
  const x = (width - (right - left) * scale) / 2 - left * scale
  const y = (height - (bottom - top) * scale) / 2 - top * scale
  return {
    scale,
    project: (point: { x: number; y: number }) => ({
      x: x + point.x * scale,
      y: y + point.y * scale,
    }),
    unproject: (point: { x: number; y: number }) => ({
      x: (point.x - x) / scale,
      y: (point.y - y) / scale,
    }),
  }
}
