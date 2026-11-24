import { describe, it, expect } from 'vitest'
import {
  displaySources,
  groupEditToolCallMessages,
  groupFriendlyToolCallMessages,
  groupToolCallMessages,
} from './groupToolCallMessages'
import type { Message, ToolCallState } from './types'

let seq = 0
function tc(name: string): ToolCallState {
  return { id: `tc-${seq++}`, name, status: 'done' }
}
function msg(partial: Partial<Message>): Message {
  return {
    id: `m-${seq++}`,
    conversationId: 'c1',
    role: 'assistant',
    content: '',
    timestamp: 0,
    ...partial,
  }
}

describe('groupToolCallMessages', () => {
  it('passes through messages with no tool calls unchanged', () => {
    const input = [
      msg({ id: 'u1', role: 'user', content: 'hi' }),
      msg({ id: 'a1', role: 'assistant', content: 'hello' }),
    ]
    const out = groupToolCallMessages(input)
    expect(out).toHaveLength(2)
    expect(out[0]!.id).toBe('u1')
    expect(out[1]!.id).toBe('a1')
  })

  it('merges a run of consecutive tool calls + the following text reply into one bubble', () => {
    const input = [
      msg({ id: 'u1', role: 'user', content: 'do it' }),
      msg({ id: 't1', tool_calls: [tc('read_file')] }),
      msg({ id: 't2', tool_calls: [tc('grep')] }),
      msg({ id: 't3', tool_calls: [tc('write_file')] }),
      msg({ id: 'reply', content: 'done, here is the result' }),
    ]
    const out = groupToolCallMessages(input)
    expect(out).toHaveLength(2) // user + one merged assistant bubble
    expect(out[0]!.id).toBe('u1')
    const merged = out[1]!
    expect(merged.id).toBe('t1') // reuses first member's id for stable key
    expect(merged.tool_calls).toHaveLength(3)
    expect(merged.tool_calls!.map((t) => t.name)).toEqual(['read_file', 'grep', 'write_file'])
    expect(merged.content).toBe('done, here is the result')
  })

  it('merges tool calls with no following text reply (content stays empty)', () => {
    const input = [
      msg({ id: 't1', tool_calls: [tc('read_file')] }),
      msg({ id: 't2', tool_calls: [tc('grep')] }),
    ]
    const out = groupToolCallMessages(input)
    expect(out).toHaveLength(1)
    expect(out[0]!.tool_calls).toHaveLength(2)
    expect(out[0]!.content).toBe('')
  })

  it('does NOT absorb a following user message', () => {
    const input = [
      msg({ id: 't1', tool_calls: [tc('read_file')] }),
      msg({ id: 'u2', role: 'user', content: 'next question' }),
    ]
    const out = groupToolCallMessages(input)
    expect(out).toHaveLength(2)
    expect(out[0]!.tool_calls).toHaveLength(1)
    expect(out[0]!.content).toBe('')
    expect(out[1]!.id).toBe('u2')
    expect(out[1]!.role).toBe('user')
  })

  it('starts a fresh group after the absorbed reply (second reply is separate)', () => {
    const input = [
      msg({ id: 't1', tool_calls: [tc('read_file')] }),
      msg({ id: 'reply1', content: 'first reply' }),
      msg({ id: 'reply2', content: 'second standalone reply' }),
    ]
    const out = groupToolCallMessages(input)
    expect(out).toHaveLength(2)
    expect(out[0]!.id).toBe('t1')
    expect(out[0]!.content).toBe('first reply')
    expect(out[1]!.id).toBe('reply2')
  })

  it('handles two independent tool-call runs separated by a user turn', () => {
    const input = [
      msg({ id: 't1', tool_calls: [tc('a')] }),
      msg({ id: 'r1', content: 'reply 1' }),
      msg({ id: 'u1', role: 'user', content: 'again' }),
      msg({ id: 't2', tool_calls: [tc('b')] }),
      msg({ id: 'r2', content: 'reply 2' }),
    ]
    const out = groupToolCallMessages(input)
    expect(out).toHaveLength(3) // bubble1 + user + bubble2
    expect(out[0]!.content).toBe('reply 1')
    expect(out[1]!.role).toBe('user')
    expect(out[2]!.content).toBe('reply 2')
  })

  it('carries reasoning from the first tool-call message onto the merged bubble', () => {
    const input = [
      msg({
        id: 't1',
        tool_calls: [tc('a')],
        reasoning_content: 'thinking…',
        reasoningStatus: 'done',
      }),
      msg({ id: 'reply', content: 'answer' }),
    ]
    const out = groupToolCallMessages(input)
    expect(out).toHaveLength(1)
    expect(out[0]!.reasoning_content).toBe('thinking…')
    expect(out[0]!.content).toBe('answer')
  })

  it('does not mutate the input messages', () => {
    const input = [
      msg({ id: 't1', tool_calls: [tc('a')] }),
      msg({ id: 'reply', content: 'answer' }),
    ]
    const snapshot = JSON.parse(JSON.stringify(input))
    groupToolCallMessages(input)
    expect(input).toEqual(snapshot)
  })
})

describe('groupEditToolCallMessages', () => {
  it('merges only consecutive edit tool-call messages', () => {
    const input = [
      msg({ id: 'e1', tool_calls: [tc('MultiEdit')] }),
      msg({ id: 'e2', tool_calls: [tc('Edit')] }),
      msg({ id: 'grep', tool_calls: [tc('Grep')] }),
      msg({ id: 'e3', tool_calls: [tc('MultiEdit')] }),
    ]

    const out = groupEditToolCallMessages(input)

    expect(out).toHaveLength(3)
    expect(out[0]!.id).toBe('e1')
    expect(out[0]!.tool_calls).toHaveLength(2)
    expect(out[1]!.id).toBe('grep')
    expect(out[1]!.tool_calls).toHaveLength(1)
    expect(out[2]!.id).toBe('e3')
    expect(out[2]!.tool_calls).toHaveLength(1)
  })
})

describe('groupFriendlyToolCallMessages', () => {
  it('merges consecutive read tool-call messages', () => {
    const input = [
      msg({ id: 'r1', tool_calls: [tc('Read')] }),
      msg({ id: 'r2', tool_calls: [tc('read_file')] }),
      msg({ id: 'grep', tool_calls: [tc('Grep')] }),
    ]

    const out = groupFriendlyToolCallMessages(input)

    expect(out).toHaveLength(2)
    expect(out[0]!.id).toBe('r1')
    expect(out[0]!.tool_calls).toHaveLength(2)
    expect(out[1]!.id).toBe('grep')
  })

  it('does not merge read and edit runs together', () => {
    const input = [
      msg({ id: 'r1', tool_calls: [tc('Read')] }),
      msg({ id: 'e1', tool_calls: [tc('Edit')] }),
      msg({ id: 'e2', tool_calls: [tc('MultiEdit')] }),
    ]

    const out = groupFriendlyToolCallMessages(input)

    expect(out).toHaveLength(2)
    expect(out[0]!.id).toBe('r1')
    expect(out[0]!.tool_calls).toHaveLength(1)
    expect(out[1]!.id).toBe('e1')
    expect(out[1]!.tool_calls).toHaveLength(2)
  })

  it('merges consecutive write tool-call messages without mixing other file tools', () => {
    const input = [
      msg({ id: 'w1', tool_calls: [tc('Write')] }),
      msg({ id: 'w2', tool_calls: [tc('write_file')] }),
      msg({ id: 'r1', tool_calls: [tc('Read')] }),
      msg({ id: 'w3', tool_calls: [tc('Write')] }),
    ]

    const out = groupFriendlyToolCallMessages(input)

    expect(out).toHaveLength(3)
    expect(out[0]!.id).toBe('w1')
    expect(out[0]!.tool_calls).toHaveLength(2)
    expect(out[1]!.id).toBe('r1')
    expect(out[1]!.tool_calls).toHaveLength(1)
    expect(out[2]!.id).toBe('w3')
    expect(out[2]!.tool_calls).toHaveLength(1)
  })
})

describe('displaySources', () => {
  it('a merged bubble names its members and which ones supply reasoning and body', () => {
    const t1 = msg({ id: 't1', tool_calls: [tc('grep')] })
    const t2 = msg({ id: 't2', tool_calls: [tc('read_file')], reasoning_content: 'think' })
    const reply = msg({ id: 'r', content: 'done' })
    const [merged] = groupToolCallMessages([t1, t2, reply])
    const sources = displaySources(merged!)
    expect(sources.members).toEqual([t1, t2, reply])
    expect(sources.reasoning).toBe(t2)
    expect(sources.content).toBe(reply)
  })

  it('a friendly group names its run; its first member supplies the rest', () => {
    const r1 = msg({ id: 'r1', tool_calls: [tc('read_file')] })
    const r2 = msg({ id: 'r2', tool_calls: [tc('read_file')] })
    const [grouped] = groupFriendlyToolCallMessages([r1, r2])
    expect(displaySources(grouped!)).toEqual({ members: [r1, r2], reasoning: r1, content: r1 })
  })

  it('the sources travel with the display message, even through a copy', () => {
    const t1 = msg({ id: 't1', tool_calls: [tc('grep')] })
    const t2 = msg({ id: 't2', tool_calls: [tc('grep')] })
    const [merged] = groupToolCallMessages([t1, t2])
    expect(displaySources({ ...merged! }).members).toEqual([t1, t2])
  })

  it('a message passed through is its own source', () => {
    const user = msg({ id: 'u', role: 'user', content: 'hi' })
    const [out] = groupToolCallMessages([user])
    expect(out).toBe(user)
    expect(displaySources(out!)).toEqual({ members: [user], reasoning: user, content: user })
  })
})

// A run's trouble line sits under the reply's last row, whichever member that is.
describe('a trouble line on a grouped row', () => {
  const line: Message['trouble'] = { state: 'retrying', channel: 'A', attempts: [] }

  it('a friendly group shows the line its member holds', () => {
    const r1 = msg({ id: 'r1', tool_calls: [tc('read_file')] })
    const r2 = msg({ id: 'r2', tool_calls: [tc('read_file')], trouble: line })
    const [grouped] = groupFriendlyToolCallMessages([r1, r2])
    expect(grouped!.trouble).toBe(line)
  })

  it('a merged group shows the line a tool member holds, though the body has none', () => {
    const t1 = msg({ id: 't1', tool_calls: [tc('grep')], trouble: line })
    const body = msg({ id: 'p', content: '' })
    const [merged] = groupToolCallMessages([t1, body])
    expect(merged!.trouble).toBe(line)
  })

  it('a group with no line among its members has none', () => {
    const [merged] = groupToolCallMessages([
      msg({ id: 't1', tool_calls: [tc('grep')] }),
      msg({ id: 'reply', content: 'ok' }),
    ])
    expect(merged!.trouble).toBeUndefined()
  })

  it('places a heading trouble line from an absorbed trailing row below completed tools', () => {
    const heading: Message['trouble'] = {
      state: 'retrying',
      channel: 'A',
      above: true,
      attempts: [{ at: 1, channel: 'A', error: 'timeout' }],
    }
    const tool = msg({ id: 't1', tool_calls: [tc('grep')] })
    const emptyRetry = msg({ id: 'stream-1', content: '', status: 'streaming', trouble: heading })
    const [merged] = groupToolCallMessages([tool, emptyRetry])
    expect(merged?.trouble).toEqual({ ...heading, above: false })
    expect(emptyRetry.trouble?.above).toBe(true)
  })

  it('keeps above when the first member of a merged group already headed the bubble', () => {
    const heading: Message['trouble'] = {
      state: 'recovered',
      channel: 'A',
      above: true,
      attempts: [{ at: 1, channel: 'A', error: 'timeout' }],
    }
    const tool = msg({ id: 't1', tool_calls: [tc('grep')], trouble: heading })
    const reply = msg({ id: 'reply', content: 'ok' })
    const [merged] = groupToolCallMessages([tool, reply])
    expect(merged?.trouble).toBe(heading)
    expect(merged?.trouble?.above).toBe(true)
  })
})
