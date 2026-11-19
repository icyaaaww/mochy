// @vitest-environment node
import { describe, expect, it } from 'vitest'
import { runPool } from './pool'
import { md5Hex } from './hashFile'

describe('runPool', () => {
  it('runs every item with bounded concurrency and survives failures', async () => {
    let inFlight = 0
    let peak = 0
    const seen: number[] = []
    await runPool([1, 2, 3, 4, 5, 6, 7], 3, async (n) => {
      inFlight++
      peak = Math.max(peak, inFlight)
      await new Promise((r) => setTimeout(r, 2))
      inFlight--
      if (n === 2) throw new Error('boom')
      seen.push(n)
    })
    expect(peak).toBe(3)
    expect(seen.sort()).toEqual([1, 3, 4, 5, 6, 7])
  })

  it('handles empty input', async () => {
    await expect(runPool([], 4, async () => undefined)).resolves.toBeUndefined()
  })
})

describe('md5Hex', () => {
  it('matches known digests, including empty and multi-chunk input', async () => {
    expect(await md5Hex(new Blob([]))).toBe('d41d8cd98f00b204e9800998ecf8427e')
    expect(await md5Hex(new Blob(['hello']))).toBe('5d41402abc4b2a76b9719d911017c592')
    const big = new Uint8Array(9 << 20).fill(97) // > 2 chunks of 'a'
    const whole = await md5Hex(new Blob([big]))
    const split = await md5Hex(new Blob([big.subarray(0, 5), big.subarray(5)]))
    expect(whole).toBe(split)
    expect(whole).toMatch(/^[0-9a-f]{32}$/)
  })
})
