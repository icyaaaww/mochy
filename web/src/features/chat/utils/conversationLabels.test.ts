import { describe, expect, it } from 'vitest'
import type { Message } from '../types'
import { conversationLabels } from './conversationLabels'
import { conversationDisplayMessages } from './conversationDisplayMessages'

const at = (time: string) => new Date(`2026-11-16T${time}`).getTime()
const message = (id: string, time: string, extra: Partial<Message> = {}): Message => ({
  id,
  conversationId: 'c',
  role: 'assistant',
  content: id,
  model: 'model',
  replyRun: 'run',
  timestamp: at(time),
  ...extra,
})
const labels = (rows: Message[]) =>
  conversationLabels(rows).map(({ showTime, hideLabel }) => [showTime, !hideLabel])

describe('conversation time and attribution', () => {
  it.each([
    ['continuous wait', 'run', '10:20:00', true, false],
    ['long wake', 'wake', '10:20:00', true, true],
    ['short wake', 'wake', '10:00:30', false, true],
  ] as const)('%s', (_name, replyRun, time, showTime, showName) => {
    expect(labels([message('a', '10:00:00'), message('b', time, { replyRun })])).toEqual([
      [true, true],
      [showTime, showName],
    ])
  })

  it('separates dates without restarting attribution', () => {
    expect(
      labels([
        message('a', '23:59:00'),
        message('b', '00:01:00', {
          timestamp: new Date('2026-11-17T00:01:00').getTime(),
        }),
      ])[1]
    ).toEqual([true, false])
  })

  it('measures silence from the last content, not the first token', () => {
    expect(
      labels([
        message('a', '10:00:00', { contentEnd: at('10:08:00') }),
        message('b', '10:09:00'),
      ])[1]
    ).toEqual([false, false])
    expect(
      labels(['10:00:00', '10:04:00', '10:08:00', '10:12:00'].map((t, i) => message(`${i}`, t)))
    ).toEqual([
      [true, true],
      [false, false],
      [false, false],
      [false, false],
    ])
  })

  it('uses the strict five-minute threshold', () => {
    expect(labels([message('a', '10:00:00'), message('b', '10:05:00')])[1]).toEqual([false, false])
    expect(
      labels([
        message('a', '10:00:00'),
        message('b', '10:05:00', { timestamp: at('10:05:00') + 1 }),
      ])[1]
    ).toEqual([true, false])
  })

  it('restarts attribution after a user or identity change, but not a channel alias', () => {
    const a = message('a', '10:00:00')
    expect(
      labels([a, message('u', '10:00:01', { role: 'user' }), message('b', '10:00:02')])[2]
    ).toEqual([false, true])
    expect(labels([a, message('b', '10:00:01', { model: 'other' })])[1]).toEqual([false, true])
    expect(labels([a, message('b', '10:00:01', { agent: 'other' })])[1]).toEqual([false, true])
    expect(
      labels([
        { ...a, speakerModel: 'catalog' },
        message('b', '10:00:01', { model: 'alias', speakerModel: 'catalog' }),
      ])[1]
    ).toEqual([false, false])
    const resolve = (id: string | undefined) => (id === 'mdl_1' ? 'claude-sonnet' : id)
    expect(
      conversationLabels(
        [
          { ...a, speakerModel: 'mdl_1' },
          message('b', '10:00:01', { speakerModel: 'claude-sonnet' }),
        ],
        undefined,
        resolve
      )[1]?.hideLabel
    ).toBe(true)
  })

  it.each([true, false])('a notice continues execution: %s', (continuesRun) => {
    const rows = [
      message('a', '10:00:00'),
      message('notice', '10:20:00', {
        role: 'user',
        hidden: true,
        notice: true,
        continuesRun,
      }),
      message('b', '10:20:01', { previousContentAt: at('10:00:00') }),
    ]
    expect(labels(rows).map((l) => l[0])).toEqual([true, true, false])
    expect(labels(rows)[2]![1]).toBe(!continuesRun)
  })

  it('keeps a boundary when the earlier bubble receives late text', () => {
    const rows = [
      message('a', '10:00:00'),
      message('b', '10:20:00', { previousContentAt: at('10:00:00') }),
    ]
    expect(labels(rows)[1]).toEqual([true, false])
    rows[0]!.contentEnd = at('10:21:00')
    expect(labels(rows)[1]).toEqual([true, false])
    expect(labels([...rows, message('c', '10:21:01')])[2]).toEqual([false, false])
  })

  it('anchors a shared excerpt and keeps superseded attribution separate', () => {
    const a = message('a', '10:00:00', { superseded: true })
    const b = message('b', '10:00:01')
    expect(labels([a, b])[1]).toEqual([false, true])
    expect(labels([b])).toEqual([[true, true]])
    expect(labels([message('placeholder', '10:00:00', { timestamp: 0 })])[0]![0]).toBe(false)
  })

  it.each([true, false])('tool grouping preserves boundaries, mergeTools=%s', (mergeTools) => {
    const tool = (id: string, time: string, extra: Partial<Message> = {}) =>
      message(id, time, {
        content: '',
        tool_calls: [{ id, name: 'read', status: 'done' }],
        ...extra,
      })
    const rows = [
      tool('a', '10:00:00'),
      tool('b', '10:20:00'),
      tool('c', '10:20:01', { replyRun: 'wake' }),
    ]
    const grouped = conversationDisplayMessages(rows, mergeTools)
    expect(grouped.map((m) => m.id)).toEqual(['a', 'b', 'c'])
    expect(labels(grouped)).toEqual([
      [true, true],
      [true, false],
      [false, true],
    ])
  })
})
