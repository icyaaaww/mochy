import { describe, expect, it } from 'vitest'
import type { Message } from '../types'
import { canContinueBranch, supersededInterrupted } from './runContinuation'

const m = (id: string, role: Message['role'], extra: Partial<Message> = {}): Message => ({
  id,
  conversationId: 'c',
  role,
  content: id,
  timestamp: 1,
  status: 'sent',
  ...extra,
})

describe('canContinueBranch', () => {
  it.each<[string, Message[]]>([
    ['末尾是用户消息', [m('u', 'user')]],
    [
      '末尾带 tool call',
      [m('a', 'assistant', { tool_calls: [{ id: 't', name: 'Bash', status: 'done' }] })],
    ],
    ['末尾未完成（历史 _incomplete）', [m('a', 'assistant', { incomplete: true })]],
    ['末尾出错', [m('a', 'assistant', { status: 'error' })]],
    ['跳过末尾隐藏消息后是用户消息', [m('u', 'user'), m('h', 'assistant', { hidden: true })]],
  ])('%s：可以继续', (_, messages) => {
    expect(canContinueBranch(messages)).toBe(true)
  })

  it.each<[string, Message[]]>([
    ['空分支', []],
    ['全是隐藏消息', [m('h', 'user', { hidden: true })]],
    ['末尾是完整纯文字回复', [m('u', 'user'), m('a', 'assistant')]],
    [
      '完整回复后跟着隐藏通知',
      [m('u', 'user'), m('a', 'assistant'), m('h', 'user', { hidden: true })],
    ],
  ])('%s：不能继续', (_, messages) => {
    expect(canContinueBranch(messages)).toBe(false)
  })
})

describe('supersededInterrupted', () => {
  const ids = (messages: Message[]) => [...supersededInterrupted(messages)].map((x) => x.id)

  it('同一轮里后面有新回复时，中断的条目被取代', () => {
    expect(
      ids([m('u', 'user'), m('a1', 'assistant', { incomplete: true }), m('a2', 'assistant')])
    ).toEqual(['a1'])
  })

  it('出错的条目也会被取代', () => {
    expect(
      ids([m('u', 'user'), m('a1', 'assistant', { status: 'error' }), m('a2', 'assistant')])
    ).toEqual(['a1'])
  })

  it('同一条存储消息拆出的各段互不取代', () => {
    const piece = { incomplete: true, sourceMessageId: 's1' }
    const head = [m('u', 'user'), m('a1', 'assistant', piece), m('t1', 'assistant', piece)]
    expect(ids(head)).toEqual([])
    expect(ids([...head, m('a2', 'assistant')])).toEqual(['a1', 't1'])
  })

  it('用户新一轮会清空待取代列表；隐藏消息不参与', () => {
    expect(
      ids([
        m('a1', 'assistant', { incomplete: true }),
        m('u', 'user'),
        m('a2', 'assistant'),
        m('a3', 'assistant', { incomplete: true }),
        m('h', 'assistant', { hidden: true }),
      ])
    ).toEqual([])
  })
})
