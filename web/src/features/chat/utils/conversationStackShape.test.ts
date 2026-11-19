import { describe, expect, it } from 'vitest'
import { conversationStackShape, STACK_STEP } from './conversationStackShape'

describe('single stack silhouette', () => {
  it('extends only lower-left and caps the footprint independently of tool count', () => {
    const shape = conversationStackShape(180, 64, 20)
    expect(shape.offset).toBe(3 * STACK_STEP)
    expect(shape).toEqual(conversationStackShape(180, 64, 3))
    expect(shape.outline).toContain('-7.5')
    expect(shape.outline).toContain('71.5')
    expect(shape.seams.match(/M/g)).toHaveLength(4)
    // The final rear card has the same visible edge as all the other layers.
    expect(shape.seams).toContain('A6,6 0 0 0 -1.5,71.5')
  })
  it('collapses to the front bubble without leaving seams in chat mode', () => {
    const shape = conversationStackShape(180, 64, 3, 0)
    expect(shape.offset).toBe(0)
    expect(shape.seams).toBe('')
    expect(shape.outline).not.toContain('NaN')
  })
  it('produces finite geometry during zoom and at minimap scale', () => {
    for (const progress of [0, 0.001, 0.2, 0.8, 1]) {
      const shape = conversationStackShape(3, 1.2, 3, STACK_STEP * progress * 0.02, 2)
      expect(shape.outline + shape.seams).not.toMatch(/NaN|Infinity/)
    }
  })
})
