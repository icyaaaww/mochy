import { describe, expect, it } from 'vitest'
import type { Message } from './types'
import { formatTokens, parseTokenUsage, summarizeUsage, type TokenUsage } from './usage'

const u = (prompt: number, cached: number, completion: number): TokenUsage => ({
  prompt,
  completion,
  cached,
})
let seq = 0
const msg = (role: Message['role'], extra: Partial<Message> = {}): Message => ({
  id: `m${++seq}`,
  conversationId: 'c',
  role,
  content: 'x',
  timestamp: 0,
  ...extra,
})

describe('parseTokenUsage', () => {
  it('reads the backend shape', () => {
    expect(
      parseTokenUsage({
        prompt_tokens: 350,
        completion_tokens: 12,
        total_tokens: 362,
        prompt_token_details: { cached_tokens: 300, cache_write_tokens: 40 },
        completion_token_details: { reasoning_tokens: 5 },
      })
    ).toEqual({ prompt: 350, completion: 12, cached: 300 })
  })

  it('ignores missing, empty and malformed usage', () => {
    expect(parseTokenUsage(undefined)).toBeUndefined()
    expect(parseTokenUsage('x')).toBeUndefined()
    expect(parseTokenUsage({})).toBeUndefined()
    expect(parseTokenUsage({ prompt_tokens: -1, completion_tokens: 'a' })).toBeUndefined()
  })
})

describe('summarizeUsage', () => {
  it('takes context from the latest round, its output included, and sums the rest', () => {
    const s = summarizeUsage([
      msg('user'),
      msg('assistant', { usage: u(1000, 0, 50) }),
      msg('user'),
      msg('assistant', { usage: u(1200, 1000, 40) }),
    ])
    expect(s).toMatchObject({ context: 1240, input: 2200, output: 90, cached: 1000, rounds: 2 })
    expect(s?.cacheRate).toBeCloseTo(1000 / 2200)
  })

  it('counts a round once though its tool calls are split into several entries', () => {
    const s = summarizeUsage([
      msg('assistant', { sourceMessageId: 'r1', usage: u(500, 0, 10) }),
      msg('assistant', { sourceMessageId: 'r1' }),
    ])
    expect(s?.rounds).toBe(1)
    expect(s?.input).toBe(500)
  })

  it('is undefined before any round reported usage', () => {
    expect(summarizeUsage([msg('user'), msg('assistant')])).toBeUndefined()
  })

  const at = (context: number, window?: number) =>
    summarizeUsage([msg('assistant', { usage: u(context, 0, 0) })], window) ?? expect.fail()

  it('shares the latest round over the window, capped at full', () => {
    expect(at(32_000, 128_000).share).toBe(0.25)
    expect(at(140_000, 128_000).share).toBe(1)
  })

  it('warns from 80% of the window', () => {
    expect(at(102_000, 128_000).warn).toBe(false)
    expect(at(102_400, 128_000).warn).toBe(true)
  })

  it('leaves share and warning out without a window', () => {
    expect(at(140_000)).toMatchObject({ window: undefined, share: undefined, warn: false })
  })

  it('has no cache rate before any input', () => {
    expect(at(0).cacheRate).toBeUndefined()
  })
})

describe('formatTokens', () => {
  it.each([
    [950, '950'],
    [1000, '1k'],
    [34_120, '34.1k'],
    [128_000, '128k'],
    [1_200_000, '1.2M'],
    [2_000_000, '2M'],
  ])('%d → %s', (n, s) => expect(formatTokens(n)).toBe(s))
})
