import { describe, expect, it } from 'vitest'
import { createBranchFill } from './conversationBranchFill'

const from = { shared: 1, old1: 1, old2: 1 }
const target = ['root', 'shared', 'new1', 'new2']
const lengths = { shared: 40, old1: 300, old2: 100, new1: 300, new2: 100 }
const depths = { shared: 1, old1: 2, old2: 3, new1: 2, new2: 3 }

describe('branch highlight withdrawal and flood', () => {
  it('withdraws from the leaf to the common ancestor before filling the new path', () => {
    const motion = createBranchFill(from, target, lengths, depths)
    expect(motion.duration).toBe(220)
    expect(motion.sample(10)).toMatchObject({ shared: 1, old1: 1, old2: 0.5, new1: 0, new2: 0 })
    expect(motion.sample(50)).toMatchObject({ shared: 1, old1: 0.5, old2: 0, new1: 0, new2: 0 })
    expect(motion.sample(80)).toMatchObject({ shared: 1, old1: 0, old2: 0, new1: 0, new2: 0 })
    expect(motion.sample(150).new1).toBeCloseTo(2 / 3)
    expect(motion.sample(150).new2).toBe(0)
    expect(motion.sample(220)).toMatchObject({ shared: 1, old1: 0, old2: 0, new1: 1, new2: 1 })
  })
  it('never changes the shared prefix and never floods before the old suffix is cleared', () => {
    const motion = createBranchFill(from, target, lengths, depths)
    for (let elapsed = 0; elapsed <= 220; elapsed += 5) {
      const frame = motion.sample(elapsed)
      expect(frame.shared).toBe(1)
      if (frame.new1) expect((frame.old1 ?? 0) + (frame.old2 ?? 0)).toBe(0)
    }
  })
  it('supports ancestor-only withdrawal and descendant-only filling', () => {
    const withdraw = createBranchFill(from, ['root', 'shared'], lengths, depths)
    expect(withdraw.duration).toBe(80)
    expect(withdraw.sample(80)).toEqual({ shared: 1, old1: 0, old2: 0 })
    const extend = createBranchFill({ shared: 1 }, target, lengths, depths)
    expect(extend.duration).toBe(140)
    expect(extend.sample(70).new1).toBeCloseTo(2 / 3)
    expect(extend.sample(140)).toEqual({ shared: 1, new1: 1, new2: 1 })
  })
  it('retargets a partially filled branch without resetting its painted fraction', () => {
    const partial = createBranchFill(from, target, lengths, depths).sample(120)
    const back = createBranchFill(partial, ['root', 'shared', 'old1', 'old2'], lengths, depths)
    expect(back.sample(0)).toEqual(partial)
    expect(back.sample(back.duration)).toEqual({ shared: 1, old1: 1, old2: 1, new1: 0, new2: 0 })
  })
  it('has no animation when selecting the same fully painted path', () => {
    const motion = createBranchFill(from, ['root', 'shared', 'old1', 'old2'], lengths, depths)
    expect(motion.duration).toBe(0)
    expect(motion.sample(0)).toEqual(from)
  })
})
