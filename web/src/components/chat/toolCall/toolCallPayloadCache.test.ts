import { describe, expect, it } from 'vitest'
import { computed, reactive } from 'vue'
import { parse as parsePartialJson } from 'partial-json'
import type { ToolCallState } from '@/features/chat/types'
import { parseToolCallPayload } from './toolCallFormat'

// Requirements: a call's args/result parse equals a fresh parse of the current string
// (args with the streaming parser, the whole result as JSON or text); an unchanged
// field returns the same object (every view of a group re-renders on each delta); a
// changed field is parsed again; a computed reading it updates.
const call = (args: string, result?: string): ToolCallState =>
  ({ id: 't', name: 'Write', args, result, status: 'running' }) as ToolCallState

describe('parseToolCallPayload', () => {
  it('parses args as the streaming parser does and a result as JSON', () => {
    const toolCall = call('{"file_path":"/a","content":"hel', '{"ok":true}')
    expect(parseToolCallPayload(toolCall, 'args')).toEqual({ file_path: '/a', content: 'hel' })
    expect(parseToolCallPayload(toolCall, 'result')).toEqual({ ok: true })
  })

  it('keeps a result that only starts like JSON as its text', () => {
    const page = '[Skip to content](https://example.com/#main)\n\n# Title'
    expect(parseToolCallPayload(call('{}', page), 'result')).toBe(page)
  })

  it('passes a missing or malformed payload through', () => {
    const toolCall = call('not json')
    expect(parseToolCallPayload(toolCall, 'args')).toBe('not json')
    expect(parseToolCallPayload(toolCall, 'result')).toBeUndefined()
  })

  it('returns the same object while the field is unchanged', () => {
    const toolCall = call('{"a":1}', '{"b":2}')
    const args = parseToolCallPayload(toolCall, 'args')
    expect(parseToolCallPayload(toolCall, 'args')).toBe(args)
    // A reactive proxy of the same call shares the cache.
    expect(parseToolCallPayload(reactive(toolCall), 'args')).toBe(args)
  })

  it('parses again once the field grows, matching a fresh parse at every prefix', () => {
    const full = JSON.stringify({ file_path: '/f', content: 'line 1\nline "2"\n\tend' })
    const toolCall = call('')
    for (let end = 1; end <= full.length; end++) {
      toolCall.args = full.slice(0, end)
      let fresh: unknown
      try {
        fresh = parsePartialJson(toolCall.args)
      } catch {
        fresh = toolCall.args
      }
      expect(parseToolCallPayload(toolCall, 'args'), toolCall.args).toEqual(fresh)
    }
  })

  it('keeps calls apart', () => {
    expect(parseToolCallPayload(call('{"k":"a"}'), 'args')).toEqual({ k: 'a' })
    expect(parseToolCallPayload(call('{"k":"b"}'), 'args')).toEqual({ k: 'b' })
  })

  it('updates a computed that reads it when the field changes', () => {
    const toolCall = reactive(call('{"n":1}'))
    const parsed = computed(() => parseToolCallPayload(toolCall, 'args'))
    expect(parsed.value).toEqual({ n: 1 })
    toolCall.args = '{"n":2}'
    expect(parsed.value).toEqual({ n: 2 })
  })
})
