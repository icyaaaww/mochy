import { describe, expect, it } from 'vitest'
import { minimapProjection } from './conversationMinimap'

const rects = [
  { x: -600, y: 0, width: 180, height: 64 },
  { x: 120, y: 624, width: 180, height: 64 },
]
describe('minimap projection', () => {
  it('fits all nodes inside the padded overview, including negative lanes', () => {
    const projection = minimapProjection(rects)
    for (const rect of rects) {
      const start = projection.project(rect)
      const end = projection.project({ x: rect.x + rect.width, y: rect.y + rect.height })
      expect(start.x).toBeGreaterThanOrEqual(8)
      expect(start.y).toBeGreaterThanOrEqual(8)
      expect(end.x).toBeLessThanOrEqual(172)
      expect(end.y).toBeLessThanOrEqual(112)
    }
  })
  it('maps clicks back to exact world positions without swapping branch order', () => {
    const projection = minimapProjection(rects)
    for (const rect of rects) {
      const point = { x: rect.x + rect.width / 2, y: rect.y + rect.height / 2 }
      const restored = projection.unproject(projection.project(point))
      expect(restored.x).toBeCloseTo(point.x)
      expect(restored.y).toBeCloseTo(point.y)
    }
    expect(projection.project({ x: -600, y: 0 }).x).toBeLessThan(
      projection.project({ x: 120, y: 624 }).x
    )
  })
  it('has a usable finite projection for an empty map', () => {
    const projection = minimapProjection([])
    expect(projection.scale).toBeGreaterThan(0)
    expect(projection.unproject(projection.project({ x: 0, y: 0 }))).toEqual({ x: 0, y: 0 })
  })
})
