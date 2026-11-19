import { describe, expect, it } from 'vitest'
import {
  createConversationZoomFrame,
  conversationCloseupCamera,
  type ConversationMapRect,
} from './conversationMapZoom'

const overview = {
  root: { x: 410, y: 34, width: 180, height: 64 },
  active: { x: 410, y: 242, width: 180, height: 64 },
  left: { x: 172, y: 242, width: 180, height: 64 },
  right: { x: 648, y: 242, width: 180, height: 64 },
}
const bubbles = {
  root: { x: 480, y: 10, width: 460, height: 80 },
  active: { x: 30, y: 240, width: 700, height: 110 },
}
const center = (r: ConversationMapRect) => ({ x: r.x + r.width / 2, y: r.y + r.height / 2 })

const required = (rect: ConversationMapRect | undefined): ConversationMapRect => {
  if (!rect) throw new Error('Expected node geometry')
  return rect
}

describe('conversation zoom anchored to the visible path', () => {
  it('starts neighboring branches fully outside the viewport', () => {
    const { rects } = createConversationZoomFrame(overview, bubbles, { width: 1000, height: 600 })
    expect(required(rects.left).x + required(rects.left).width).toBeLessThan(0)
    expect(required(rects.right).x).toBeGreaterThan(1000)
  })
  it('preserves actual bubbles, including a partially scrolled-off message', () => {
    const scrolled = { ...bubbles, root: { ...bubbles.root, y: -90 } }
    const { rects } = createConversationZoomFrame(overview, scrolled, { width: 1000, height: 600 })
    expect(rects.root).toEqual(scrolled.root)
    expect(rects.active).toEqual(scrolled.active)
  })
  it('keeps siblings aligned and equally sized throughout the zoom, despite chat alignment and variable heights', () => {
    const { rects, scale } = createConversationZoomFrame(overview, bubbles, {
      width: 1000,
      height: 600,
    })
    for (const t of [0, 0.15, 0.4, 0.7, 1]) {
      const at = (id: keyof typeof overview) => {
        const a = required(rects[id]),
          b = overview[id]
        return {
          x: a.x + (b.x - a.x) * t,
          y: a.y + (b.y - a.y) * t,
          width: a.width + (b.width - a.width) * t,
          height: a.height + (b.height - a.height) * t,
        }
      }
      const active = at('active')
      for (const id of ['left', 'right'] as const) {
        const side = at(id)
        expect(center(side).y).toBeCloseTo(center(active).y)
        expect(side.width).toBeCloseTo(active.width)
        expect(side.height).toBeCloseTo(active.height)
        const offset = center(overview[id]).x - center(overview.active).x
        expect(center(side).x - center(active).x).toBeCloseTo(offset * (scale + (1 - scale) * t))
      }
    }
  })
  it('interpolates intermediate rows but projects later rows below the viewport', () => {
    const tree = {
      ...overview,
      middle: { ...overview.left, y: 138 },
      descendant: { ...overview.left, y: 346 },
    }
    const { rects } = createConversationZoomFrame(tree, bubbles, { width: 1000, height: 600 })
    const start = center(bubbles.root).y,
      end = center(bubbles.active).y
    expect(center(required(rects.middle)).y).toBeCloseTo((start + end) / 2)
    expect(required(rects.descendant).y).toBeGreaterThanOrEqual(648)
    expect(required(rects.descendant).height).toBe(bubbles.active.height)
    expect(required(rects.descendant).width).toBe(bubbles.active.width)
  })
  it.each([1, 2])('keeps same-lane descendants outside a %i-message historical path', (length) => {
    const path = length === 1 ? { root: bubbles.root } : bubbles
    const lastMap = length === 1 ? overview.root : overview.active
    const tree = {
      ...overview,
      child: { ...lastMap, y: lastMap.y + 104 },
      grandchild: { ...lastMap, y: lastMap.y + 208 },
    }
    const { rects } = createConversationZoomFrame(tree, path, { width: 1000, height: 800 })
    for (const id of ['child', 'grandchild']) {
      const child = required(rects[id])
      expect(child.y).toBeGreaterThanOrEqual(848)
      // Going in or reversing out must keep descendants below their endpoint.
      const endpoint = length === 1 ? 'root' : 'active'
      const target = required(rects[endpoint])
      const mapChild = id === 'child' ? tree.child : tree.grandchild
      for (const t of [0, 0.2, 0.5, 0.8, 1]) {
        const top = mapChild.y * (1 - t) + child.y * t
        const bottom = (lastMap.y + lastMap.height) * (1 - t) + (target.y + target.height) * t
        expect(top).toBeGreaterThan(bottom)
      }
    }
    expect(required(rects.grandchild).y).toBeGreaterThan(required(rects.child).y)
    for (const [id, bubble] of Object.entries(path)) expect(rects[id]).toEqual(bubble)
  })
  it('moves all nodes out of view when forking the first message into an empty chat', () => {
    const { rects } = createConversationZoomFrame(overview, {}, { width: 1000, height: 600 })
    for (const rect of Object.values(rects)) expect(rect.y).toBeGreaterThanOrEqual(648)
  })
  it('preserves camera scale and anchoring for the grid', () => {
    const frame = createConversationZoomFrame(overview, bubbles, { width: 1000, height: 600 })
    const camera = conversationCloseupCamera({ x: 0, y: 34, zoom: 1 }, 1000, frame)
    expect(camera.zoom).toBe(frame.scale)
    expect(camera.y + 240 * frame.scale).toBeCloseTo(center(bubbles.active).y)
  })
  it.each(['left', 'right'] as const)(
    'zooms directly toward the existing %s lane without swapping sibling order',
    (id) => {
      const targetBubbles = { root: bubbles.root, [id]: bubbles.active }
      const original = structuredClone(overview)
      const frame = createConversationZoomFrame(
        overview,
        targetBubbles,
        { width: 1000, height: 600 },
        id
      )
      const camera = conversationCloseupCamera({ x: 0, y: 34, zoom: 1 }, 1000, frame)
      expect(overview).toEqual(original)
      expect(frame.rects[id]).toEqual(bubbles.active)
      expect(500 + camera.x + (center(overview[id]).x - 500) * camera.zoom).toBeCloseTo(500)
      expect(Math.sign(camera.x)).toBe(id === 'right' ? -1 : 1)
      for (const t of [0, 0.2, 0.5, 0.8, 1]) {
        const x = (key: 'left' | 'active' | 'right') =>
          center(overview[key]).x * (1 - t) + center(required(frame.rects[key])).x * t
        expect(x('left')).toBeLessThan(x('active'))
        expect(x('active')).toBeLessThan(x('right'))
      }
    }
  )
  it('aims at the selected lane even when the vertical anchor is a shared ancestor', () => {
    const targetBubbles = {
      root: { ...bubbles.root, y: 250 },
      right: { ...bubbles.active, y: 520 },
    }
    const frame = createConversationZoomFrame(
      overview,
      targetBubbles,
      { width: 1000, height: 600 },
      'right'
    )
    expect(center(overview.right).x * frame.scale + frame.translateX).toBeCloseTo(500)
    expect(center(overview.root).y * frame.scale + frame.translateY).toBeCloseTo(
      center(targetBubbles.root).y
    )
  })
})
