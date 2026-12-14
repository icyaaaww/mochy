import { describe, expect, it } from 'vitest'
import { parseImageGenMeta } from './mappers/displayMetadata'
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
  it('reads the native agui.Usage / wire.TokenUsage shape', () => {
    expect(
      parseTokenUsage({
        input: 350,
        cache_read: 300,
        cache_write: 40,
        output: 12,
        reasoning: 5,
        total: 362,
      })
    ).toEqual({ prompt: 350, completion: 12, cached: 300 })
  })

  it('ignores missing, empty and malformed usage', () => {
    expect(parseTokenUsage(undefined)).toBeUndefined()
    expect(parseTokenUsage('x')).toBeUndefined()
    expect(parseTokenUsage({})).toBeUndefined()
    expect(parseTokenUsage({ input: -1, output: 'a' })).toBeUndefined()
  })
})

describe('summarizeUsage', () => {
  it('keeps hidden token totals separate from the latest context and image-only usage', () => {
    const prefix = { before_no: 5, rounds: 1, input: 100, output: 12, cache_read: 40 }
    expect(summarizeUsage([], 200, undefined, prefix)).toMatchObject({
      input: 100,
      rounds: 1,
      cacheRate: 0.4,
      share: undefined,
      warn: false,
    })
    expect(
      summarizeUsage([], 200, undefined, {
        ...prefix,
        input: 0,
        output: 0,
        cache_read: 0,
        generated_images: 2,
      })
    ).toBeUndefined()
  })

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

  it('unifies capacity ceiling and 80% warning around the active compaction threshold', () => {
    const s1 = summarizeUsage([msg('assistant', { usage: u(359_000, 0, 0) })], 1_000_000, 450_000)
    expect(s1).toMatchObject({
      window: 1_000_000,
      threshold: 450_000,
      limit: 450_000,
      warn: false,
    })
    const s2 = summarizeUsage([msg('assistant', { usage: u(360_000, 0, 0) })], 1_000_000, 450_000)
    expect(s2).toMatchObject({
      window: 1_000_000,
      threshold: 450_000,
      limit: 450_000,
      share: 0.8,
      warn: true,
    })
    // Custom threshold with unknown window still drives unified ceiling.
    const s3 = summarizeUsage([msg('assistant', { usage: u(80_000, 0, 0) })], undefined, 100_000)
    expect(s3).toMatchObject({
      window: undefined,
      threshold: 100_000,
      limit: 100_000,
      share: 0.8,
      warn: true,
    })
  })

  it('leaves share and warning out without a window', () => {
    expect(at(140_000)).toMatchObject({ window: undefined, share: undefined, warn: false })
  })

  it('has no cache rate before any input', () => {
    expect(at(0).cacheRate).toBeUndefined()
  })

  // A pure-image round as the server stamps its display; its upstream still reports tokens.
  const imageRound = (generatedImages: number) =>
    msg('assistant', {
      imageGen: parseImageGenMeta({ model: 'img', pure_image: true }),
      usage: { prompt: 12, completion: 100, cached: 0, generatedImages },
    })

  it('keeps the context of the latest round that read the conversation after image rounds', () => {
    const s = summarizeUsage(
      [
        msg('user'),
        msg('assistant', { usage: u(149_000, 120_000, 1_000) }),
        msg('user'),
        imageRound(2),
        msg('user'),
        imageRound(1),
      ],
      200_000
    )
    expect(s).toMatchObject({
      context: 150_000,
      share: 0.75,
      input: 149_024,
      output: 1_200,
      rounds: 3,
    })
    expect(s).not.toHaveProperty('generatedImages')
    expect(
      summarizeUsage([msg('assistant', { usage: u(170_000, 0, 0) }), imageRound(1)], 200_000)?.warn
    ).toBe(true)
  })

  it('takes no context from an image round that reported no tokens', () => {
    const s = summarizeUsage(
      [
        msg('assistant', { usage: u(100_000, 0, 0) }),
        msg('assistant', { usage: { prompt: 0, completion: 0, cached: 0, generatedImages: 1 } }),
      ],
      200_000
    )
    expect(s).toMatchObject({ context: 100_000, share: 0.5, rounds: 2 })
  })

  it('has no context figure when every round only generated images, billed by tokens', () => {
    const s = summarizeUsage([msg('user'), imageRound(1), msg('user'), imageRound(4)], 200_000)
    expect(s).toMatchObject({ input: 24, output: 200, cacheRate: 0, rounds: 2, warn: false })
    expect(s?.context).toBeUndefined()
    expect(s?.share).toBeUndefined()
  })

  it('is undefined when the rounds only generated images and counted no tokens', () => {
    const noTokens = (generatedImages: number) =>
      msg('assistant', { usage: { prompt: 0, completion: 0, cached: 0, generatedImages } })
    expect(summarizeUsage([msg('user'), noTokens(2), noTokens(1)], 200_000)).toBeUndefined()
  })

  it('still summarizes rounds that counted no tokens and generated no images', () => {
    expect(summarizeUsage([msg('assistant', { usage: u(0, 0, 0) })])).toMatchObject({
      input: 0,
      output: 0,
      rounds: 1,
    })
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
