import { describe, expect, it } from 'vitest'
import {
  bindingKey,
  bindingRef,
  channelIdProblem,
  formatFor,
  heldBy,
  isUnlinked,
  nativeFormat,
} from './bindings'

describe('who a binding is', () => {
  it('keeps an ID as the override only where it is not the model’s own', () => {
    expect(bindingRef('gpt-5.5', 'gpt-5.5')).toEqual({
      modelId: 'gpt-5.5',
      overrideApiId: undefined,
    })
    expect(bindingRef('openai/gpt-5.5', 'gpt-5.5')).toEqual({
      modelId: 'gpt-5.5',
      overrideApiId: 'openai/gpt-5.5',
    })
    expect(bindingRef('acme-1', '')).toEqual({ modelId: '', overrideApiId: 'acme-1' })
  })

  it('is called by its override, else its model’s ID', () => {
    expect(bindingKey({ modelId: 'gpt-5.5', overrideApiId: 'openai/gpt-5.5' })).toBe(
      'openai/gpt-5.5'
    )
    expect(bindingKey({ modelId: 'gpt-5.5' })).toBe('gpt-5.5')
  })

  it('an ID with no model is unlinked', () => {
    expect(isUnlinked({ modelId: '', overrideApiId: 'qwen-x' })).toBe(true)
    expect(isUnlinked({ modelId: 'qwen', overrideApiId: 'qwen-x' })).toBe(false)
  })
})

describe('the ID a channel already holds', () => {
  const relay = {
    name: 'Relay',
    bindings: [
      { modelId: 'claude-opus-5-5' },
      { modelId: '', overrideApiId: 'qwen-x' },
      { modelId: 'gpt-5.5', overrideApiId: 'openai/gpt-5.5' },
    ],
  }

  it('adding: a linked binding holds its ID; an unlinked one is there to be linked', () => {
    expect(heldBy(relay, 'claude-opus-5-5')).toBe(relay.bindings[0])
    expect(heldBy(relay, 'openai/gpt-5.5')).toBe(relay.bindings[2])
    expect(heldBy(relay, 'qwen-x')).toBeUndefined()
    // The model's own ID is free when the channel calls it by another.
    expect(heldBy(relay, 'gpt-5.5')).toBeUndefined()
    expect(heldBy({ bindings: [] }, 'gpt-5.5')).toBeUndefined()
  })

  it('renaming: any other binding of the ID holds it, its own does not', () => {
    const self = relay.bindings[0]!
    expect(heldBy(relay, 'claude-opus-5-5', self)).toBeUndefined()
    expect(heldBy(relay, 'qwen-x', self)).toBe(relay.bindings[1])
    expect(heldBy(relay, 'claude-next', self)).toBeUndefined()
  })

  it('needs an ID without spaces, inside or out', () => {
    expect(channelIdProblem(relay, '')).toBe('请填写渠道内 ID')
    expect(channelIdProblem(relay, 'a b')).toBe('渠道内 ID 不能包含空格')
    expect(channelIdProblem(relay, 'a\tb')).toBe('渠道内 ID 不能包含空格')
  })

  it('says the channel already has an ID another binding holds', () => {
    expect(channelIdProblem(relay, 'claude-opus-5-5')).toBe('Relay 中已有 claude-opus-5-5')
    expect(channelIdProblem(relay, 'openai/gpt-5.5')).toBe('Relay 中已有 openai/gpt-5.5')
    expect(channelIdProblem(relay, 'qwen-x')).toBe('')
    expect(channelIdProblem(relay, 'gpt-5.5')).toBe('')
    const self = relay.bindings[0]!
    expect(channelIdProblem(relay, 'claude-opus-5-5', self)).toBe('')
    expect(channelIdProblem(relay, 'qwen-x', self)).toBe('Relay 中已有 qwen-x')
  })
})

describe('the format a binding starts on', () => {
  it('is the vendor’s native protocol, by the vendor whatever the ID’s spelling', () => {
    expect(nativeFormat('claude-opus-5-5')).toBe('anthropic')
    expect(nativeFormat('anthropic/claude-opus-5-5')).toBe('anthropic')
    expect(nativeFormat('gemini-3-pro')).toBe('google')
    expect(nativeFormat('google/gemini-3-pro')).toBe('google')
    expect(nativeFormat('gpt-5.5')).toBe('openai-response')
    expect(nativeFormat('openai/gpt-5')).toBe('openai-response')
    expect(nativeFormat('chatgpt-4o-latest')).toBe('openai-response')
    expect(nativeFormat('o3-mini')).toBe('openai-response')
  })

  it('is OpenAI-compatible for a vendor with no protocol of its own, or none known', () => {
    expect(nativeFormat('deepseek-v4')).toBe('openai')
    expect(nativeFormat('qwen3.5-max')).toBe('openai')
    // Whole tokens only: a family word inside another word is not that family.
    expect(nativeFormat('geminix-1')).toBe('openai')
    expect(nativeFormat('acme-1')).toBe('openai')
    expect(nativeFormat('')).toBe('openai')
  })

  it('takes the native one where the channel speaks it, else the channel’s first', () => {
    expect(formatFor(['openai', 'openai-response'], 'openai/gpt-5')).toBe('openai-response')
    expect(formatFor(['openai', 'anthropic'], 'claude-opus-5-5')).toBe('anthropic')
    expect(formatFor(['openai', 'anthropic'], 'gemini-3-pro')).toBe('openai')
    expect(formatFor(['anthropic', 'google'], 'acme-1')).toBe('anthropic')
    // A channel with no format yet: the native one.
    expect(formatFor([], 'claude-opus-5-5')).toBe('anthropic')
  })
})
