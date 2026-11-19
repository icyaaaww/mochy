import { describe, expect, it } from 'vitest'
import { closeness, sureMatch, words } from './modelMatch'

// A channel's model ID is linked to a model only when both name the same thing word for
// word; any word left over may name another model, so such an ID stays unlinked.
const catalog = [
  { id: 'claude-haiku-5-5', name: 'Claude Haiku 5.5' },
  { id: 'claude-opus-5-5', name: 'Claude Opus 5.5' },
  { id: 'gpt-5.5', name: 'GPT-5.5' },
  { id: 'gemini-3-pro', name: 'Gemini 3 Pro' },
  { id: 'qwen3.5-max', name: 'Qwen3.5 Max' },
  { id: 'deepseek-v4.1-flash', name: 'DeepSeek V4.1 Flash' },
  { id: 'grok-5', name: 'Grok 5' },
  { id: 'my-model', name: 'GPT-5.5' }, // a user model sharing a display name
  { id: 'foo-a', name: 'Foo Bar' },
  { id: 'foo-b', name: 'Foo Bar' },
  { id: 'dup-1', name: 'Dup 1' },
  { id: 'dup_1', name: 'Dup One' },
]
const sure = (id: string) => sureMatch(id, catalog)?.id

describe('sureMatch links an ID that names a model once spelling is set aside', () => {
  it.each([
    ['exact id', 'claude-opus-5-5', 'claude-opus-5-5'],
    ['case and separators', 'Claude_Haiku_5.5', 'claude-haiku-5-5'],
    ['dotted vs dashed version', 'claude-haiku-5.5', 'claude-haiku-5-5'],
    ['vendor prefix', 'x-ai/grok-5', 'grok-5'],
    ['nested prefix', 'openrouter/anthropic/claude-opus-5-5', 'claude-opus-5-5'],
    ['date stamp', 'claude-haiku-5-5-20261001', 'claude-haiku-5-5'],
    ['ISO date stamp', 'gemini-3-pro-2026-10-01', 'gemini-3-pro'],
    ['@ date (Vertex)', 'claude-opus-5-5@20261001', 'claude-opus-5-5'],
    ['-latest', 'gemini-3-pro-latest', 'gemini-3-pro'],
    [':free', 'x-ai/grok-5:free', 'grok-5'],
    ['letters glued to digits', 'qwen-3.5-max', 'qwen3.5-max'],
    ['through the display name', 'deepseek-v4-1-flash', 'deepseek-v4.1-flash'],
  ])('%s', (_, id, want) => expect(sure(id)).toBe(want))
})

describe('sureMatch stays unlinked when a word is left over, missing or ambiguous', () => {
  it.each([
    ['mini is another model', 'gpt-5.5-mini'],
    ['preview', 'qwen3.5-max-preview'],
    [':thinking is kept', 'anthropic/claude-opus-5-5:thinking'],
    ['a 4-digit MMDD is kept', 'gemini-3-pro-0605'],
    ['a missing word', 'claude-5-5'],
    ['another version', 'claude-opus-5-6'],
    ['words reordered', 'claude-5-5-opus'],
    ['5.5 is not 55', 'gpt-55'],
    ['unknown', 'acme-x'],
    ['empty', ''],
    ['two names tie', 'foo-bar'],
    ['two ids tie', 'Dup-1'],
  ])('%s', (_, id) => expect(sure(id)).toBeUndefined())

  it('prefers an exact id, then id words, over a model sharing the display name', () => {
    expect(sure('gpt-5.5')).toBe('gpt-5.5')
    expect(sure('GPT_5_5')).toBe('gpt-5.5')
    expect(sure('dup_1')).toBe('dup_1')
  })
})

describe('words and closeness', () => {
  it('splits a display name into the same words as an id', () => {
    expect(words('DeepSeek V4.1 Flash')).toEqual(['deepseek', 'v', '4', '1', 'flash'])
  })

  it('ranks the base model first for an ID with a word left over', () => {
    const rank = (id: string) =>
      [...catalog].sort((a, b) => closeness(id, b) - closeness(id, a))[0]!.id
    expect(rank('qwen3.5-max-preview')).toBe('qwen3.5-max')
    expect(rank('gpt-5.5-mini')).toBe('gpt-5.5')
    expect(closeness('acme-x', catalog[0]!)).toBe(0)
  })
})
