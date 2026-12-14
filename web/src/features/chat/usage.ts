import type { Message } from './types'
import type { UsageBefore } from './wire'

/** One model round's tokens, as the backend reports them (schema.TokenUsage). */
export interface TokenUsage {
  /** Every input token sent, cache reads and writes included. */
  prompt: number
  /** Output tokens, reasoning included. */
  completion: number
  /** Input tokens read from the provider's prompt cache. */
  cached: number
  /** Number of images generated in this round (for per-image or hybrid billed models). */
  generatedImages?: number
}

interface RawTokenUsage {
  input?: number
  cache_read?: number
  cache_write?: number
  output?: number
  reasoning?: number
  total?: number
  generated_images?: number
}

const count = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) && v > 0 ? v : 0)

/** Reads the backend's native usage shape (agui.Usage / wire.TokenUsage). */
export function parseTokenUsage(raw: unknown): TokenUsage | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const u = raw as RawTokenUsage
  const generatedImages = count(u.generated_images)
  const usage: TokenUsage = {
    prompt: count(u.input),
    completion: count(u.output),
    cached: count(u.cache_read),
    ...(generatedImages > 0 ? { generatedImages } : {}),
  }
  return usage.prompt === 0 && usage.completion === 0 && generatedImages === 0 ? undefined : usage
}

export interface ConversationUsage {
  /** What the latest round that read the conversation filled: its input plus its output,
   * thinking included. Absent when no such round reported tokens. */
  context?: number
  input: number
  output: number
  cached: number
  rounds: number
  /** The model's real context window; unknown when unset. */
  window?: number
  /** Active proactive compaction threshold in tokens; unset when disabled or unknown. */
  threshold?: number
  /** Unified display ceiling: min(window, threshold) when threshold is active, else window. */
  limit?: number
  /** `context` over `limit`, 0..1. */
  share?: number
  /** Close enough to `limit` (>= 80%) that the next requests are likely to compact. */
  warn: boolean
  /** Share of input tokens served from the cache, 0..1. */
  cacheRate?: number
}

// Past this share the next requests are likely to compact.
const WARN_AT = 0.8

/** One entry per model call: a call split into several entries (one per tool
 * call) carries its usage on the first of them only. */
const rounds = (messages: readonly Message[]) =>
  messages.filter((m): m is Message & { usage: TokenUsage } => m.role === 'assistant' && !!m.usage)

/** Everything the conversation's usage displays read, derived once; undefined when no round
 * reported usage, or when the rounds only generated images and counted no tokens. */
export function summarizeUsage(
  messages: readonly Message[],
  window?: number,
  compactionThreshold?: number,
  prefix?: UsageBefore
): ConversationUsage | undefined {
  const list = rounds(messages)
  if (!list.length && !prefix) return undefined
  let input = prefix?.input ?? 0
  let output = prefix?.output ?? 0
  let cached = prefix?.cache_read ?? 0
  let generatedImages = prefix?.generated_images ?? 0
  let calls = prefix?.rounds ?? 0
  for (const { dbId, usage: u } of list) {
    // Older pages overlap the prefix. Live rounds have no row number yet.
    if (prefix && dbId !== undefined && dbId < prefix.before_no) continue
    calls++
    input += u.prompt
    output += u.completion
    cached += u.cached
    generatedImages += u.generatedImages ?? 0
  }
  // Images are not shown as usage; image rounds alone leave nothing to show.
  if (input === 0 && output === 0 && cached === 0 && generatedImages > 0) return undefined
  // The next request sends what the latest round that read the conversation filled. A
  // pure-image round reads only its own prompt; a round without token counts measured nothing.
  const latest = list.findLast(
    (m) => !m.imageGen?.pure_image && m.usage.prompt + m.usage.completion > 0
  )?.usage
  const context = latest && latest.prompt + latest.completion
  const realWindow = window && window > 0 ? window : undefined
  const threshold =
    compactionThreshold && compactionThreshold > 0
      ? realWindow
        ? Math.min(realWindow, compactionThreshold)
        : compactionThreshold
      : undefined
  const limit = threshold ?? realWindow
  const share = context !== undefined && limit ? Math.min(1, context / limit) : undefined
  return {
    ...(context !== undefined ? { context } : {}),
    input,
    output,
    cached,
    rounds: calls,
    window: realWindow,
    ...(threshold ? { threshold } : {}),
    ...(limit ? { limit } : {}),
    share,
    warn: (share ?? 0) >= WARN_AT,
    cacheRate: input > 0 ? cached / input : undefined,
  }
}

/** 950 → "950", 34_120 → "34.1k", 1_200_000 → "1.2M". */
export function formatTokens(n: number): string {
  if (n < 1000) return String(Math.round(n))
  if (n < 1_000_000) {
    const k = n / 1000
    return `${k < 100 ? k.toFixed(1).replace(/\.0$/, '') : Math.round(k)}k`
  }
  return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, '')}M`
}

export const formatPercent = (r: number) => `${Math.round(r * 100)}%`
