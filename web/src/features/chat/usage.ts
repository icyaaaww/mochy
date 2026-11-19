import type { Message } from './types'

/** One model round's tokens, as the backend reports them (schema.TokenUsage). */
export interface TokenUsage {
  /** Every input token sent, cache reads and writes included. */
  prompt: number
  /** Output tokens, reasoning included. */
  completion: number
  /** Input tokens read from the provider's prompt cache. */
  cached: number
}

interface RawTokenUsage {
  prompt_tokens?: number
  completion_tokens?: number
  prompt_token_details?: { cached_tokens?: number }
}

const count = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) && v > 0 ? v : 0)

/** Reads the backend's usage shape (response_meta.usage, message_usage events). */
export function parseTokenUsage(raw: unknown): TokenUsage | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const u = raw as RawTokenUsage
  const usage: TokenUsage = {
    prompt: count(u.prompt_tokens),
    completion: count(u.completion_tokens),
    cached: count(u.prompt_token_details?.cached_tokens),
  }
  return usage.prompt === 0 && usage.completion === 0 ? undefined : usage
}

export interface ConversationUsage {
  /** What the latest round filled: its input plus its output, thinking included. */
  context: number
  input: number
  output: number
  cached: number
  rounds: number
  /** The model's context window; unknown leaves `share` out. */
  window?: number
  /** `context` over `window`, 0..1. */
  share?: number
  /** Close enough to the window that the next requests are likely to compact. */
  warn: boolean
  /** Share of input tokens served from the cache, 0..1. */
  cacheRate?: number
}

// Past this share the next requests are likely to compact.
const WARN_AT = 0.8

/** One entry per model call: a call split into several entries (one per tool
 * call) carries its usage on the first of them only. */
const rounds = (messages: readonly Message[]): TokenUsage[] =>
  messages.flatMap((m) => (m.role === 'assistant' && m.usage ? [m.usage] : []))

/** Everything the conversation's usage displays read, derived once. */
export function summarizeUsage(
  messages: readonly Message[],
  window?: number
): ConversationUsage | undefined {
  const list = rounds(messages)
  const latest = list.at(-1)
  if (!latest) return undefined
  let input = 0
  let output = 0
  let cached = 0
  for (const u of list) {
    input += u.prompt
    output += u.completion
    cached += u.cached
  }
  const context = latest.prompt + latest.completion
  const share = window ? Math.min(1, context / window) : undefined
  return {
    context,
    input,
    output,
    cached,
    rounds: list.length,
    window: window || undefined,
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
