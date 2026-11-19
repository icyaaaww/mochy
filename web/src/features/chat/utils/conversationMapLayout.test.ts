import { describe, expect, it } from 'vitest'
import {
  conversationPath,
  layoutConversationMap,
  type ConversationMapNode,
} from './conversationMapLayout'

const make = (id: string, parentId: string | null): ConversationMapNode => ({
  id,
  parentId,
  summary: id,
  message: { id, conversationId: 'test', role: 'user', content: id, timestamp: 0 },
})
const nodes = [
  make('root', null),
  make('a', 'root'),
  make('b', 'root'),
  make('c', 'root'),
  make('aa', 'a'),
  make('ab', 'a'),
  make('ba', 'b'),
  make('bb', 'b'),
  make('ca', 'c'),
]

describe('conversation map active spine', () => {
  it('leaves compact clearance below the complete stack at minimum zoom', () => {
    const root = make('root', null)
    const stack = {
      ...make('stack', 'root'),
      stack: [make('t1', null), make('t2', 't1'), make('t3', 't2'), make('front', 't3')],
    }
    const end = make('end', 'stack')
    const layout = layoutConversationMap([root, stack, end], 'end')
    const gap = ((layout.get('end')?.y ?? 0) - (layout.get('stack')?.y ?? 0)) * 0.6 - 56 - 7.5
    expect(gap).toBeGreaterThan(6)
    expect((layout.get('end')?.y ?? 0) - (layout.get('stack')?.y ?? 0)).toBe(119)
  })
  it('keeps every current ancestor on the center line for every possible destination', () => {
    for (const node of nodes) {
      const layout = layoutConversationMap(nodes, node.id)
      for (const id of conversationPath(nodes, node.id)) expect(layout.get(id)?.x).toBe(0)
      expect(layout.size).toBe(nodes.length)
      for (const item of nodes.filter((n) => n.parentId)) {
        expect(layout.get(item.id)?.y).toBeGreaterThan(layout.get(item.parentId ?? '')?.y ?? -1)
      }
    }
  })
  it('puts side branches on both sides without overlapping nodes at the same depth', () => {
    const layout = layoutConversationMap(nodes, 'ba')
    expect([...layout.values()].some((p) => p.x < 0)).toBe(true)
    expect([...layout.values()].some((p) => p.x > 0)).toBe(true)
    const positions = [...layout.values()].map((p) => `${p.x},${p.y}`)
    expect(new Set(positions).size).toBe(nodes.length)
  })
  it('does not move the active spine when a historical node gains a new branch', () => {
    const layout = layoutConversationMap([...nodes, make('new', 'a')], 'aa')
    for (const id of ['root', 'a', 'aa']) expect(layout.get(id)?.x).toBe(0)
    expect(layout.get('new')?.x).not.toBe(0)
  })
  it('preserves chronological sibling and subtree order for every active destination', () => {
    // Input order deliberately differs from creation order.
    const dated = nodes
      .map((node, index) => ({
        ...node,
        message: { ...node.message, timestamp: index },
      }))
      .reverse()
    for (const node of nodes) {
      const layout = layoutConversationMap(dated, node.id)
      const x = (id: string) => layout.get(id)?.x ?? NaN
      expect(x('a')).toBeLessThan(x('b'))
      expect(x('b')).toBeLessThan(x('c'))
      expect(x('aa')).toBeLessThan(x('ab'))
      expect(x('ab')).toBeLessThan(x('ba'))
      expect(x('ba')).toBeLessThan(x('bb'))
      expect(x('bb')).toBeLessThan(x('ca'))
    }
  })
  it('keeps arrival order on equal timestamps and appends new branches on the right', () => {
    for (const id of ['aa', 'ba', 'ca', 'new']) {
      const layout = layoutConversationMap([...nodes, make('new', 'root')], id)
      expect(layout.get('a')?.x ?? NaN).toBeLessThan(layout.get('b')?.x ?? NaN)
      expect(layout.get('b')?.x ?? NaN).toBeLessThan(layout.get('c')?.x ?? NaN)
      expect(layout.get('c')?.x ?? NaN).toBeLessThan(layout.get('new')?.x ?? NaN)
    }
  })
  it('keeps leaf spacing unchanged when switching branches', () => {
    const leaves = ['aa', 'ab', 'ba', 'bb', 'ca']
    for (const node of nodes) {
      const layout = layoutConversationMap(nodes, node.id)
      const firstX = layout.get('aa')?.x ?? NaN
      expect(leaves.map((id) => (layout.get(id)?.x ?? NaN) - firstX)).toEqual([
        0, 238, 476, 714, 952,
      ])
    }
  })
})

it('lays out a deep conversation without recursive stack overflow', () => {
  const nodes = Array.from({ length: 10000 }, (_, i) => ({
    id: String(i),
    parentId: i ? String(i - 1) : null,
    summary: '',
    message: {
      id: String(i),
      conversationId: 'deep',
      role: 'user' as const,
      content: '',
      timestamp: i,
    },
  }))
  const result = layoutConversationMap(nodes, '9999')
  expect(result.size).toBe(10000)
  expect(result.get('9999')?.x).toBe(0)
})
