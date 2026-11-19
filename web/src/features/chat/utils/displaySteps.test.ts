import { describe, expect, it } from 'vitest'
import type { Message, ToolCallState } from '../types'
import { buildDisplayPlan, toolSettled } from './displaySteps'

const msg = (patch: Partial<Message>): Message => ({
  id: 'm',
  conversationId: 'c',
  role: 'assistant',
  content: '',
  timestamp: 0,
  status: 'sent',
  ...patch,
})

const tool = (id: string, patch: Partial<ToolCallState> = {}): ToolCallState => ({
  id,
  name: 'bash',
  status: 'done',
  result: 'ok',
  ...patch,
})

const keys = new WeakMap<Message, number>()
let next = 0
const renderKey = (m: Message) => {
  if (!keys.has(m)) keys.set(m, next++)
  return keys.get(m)
}
const plan = (messages: Message[]) => buildDisplayPlan(messages, renderKey)
const summary = (messages: Message[]) =>
  plan(messages).steps.map(
    (s) =>
      `${s.key}|${s.kind}|${s.hasData ? 'data' : 'wait'}|${s.settled ? 'settled' : 'open'}${s.exempt ? '|exempt' : ''}`
  )

describe('buildDisplayPlan', () => {
  it('orders a round as reasoning, then tools, then body', () => {
    const body = msg({
      id: 'a',
      sourceMessageId: 'a',
      reasoning_content: 'think',
      reasoningStatus: 'done',
      content: 'reply',
    })
    const toolRow = msg({ id: 'a:t1', sourceMessageId: 'a', tool_calls: [tool('t1')] })
    const result = plan([body, toolRow])
    expect(summary([body, toolRow]).slice(0, 2)).toEqual([
      'a:r|reasoning|data|settled',
      'a:c|content|data|settled',
    ])
    expect(result.steps[2]).toMatchObject({ kind: 'tools', hasData: true, settled: true })
    expect(result.toolStep.get('t1')).toBe(result.steps[2]?.key)
  })

  it('groups consecutive tool rows of one model message into one parallel step', () => {
    const rows = [
      msg({ id: 'x:1', sourceMessageId: 'x', tool_calls: [tool('1')] }),
      msg({
        id: 'x:2',
        sourceMessageId: 'x',
        tool_calls: [tool('2', { result: undefined, status: 'running' })],
      }),
    ]
    const result = plan(rows)
    expect(result.steps).toHaveLength(1)
    const [step] = result.steps
    expect(step).toMatchObject({ kind: 'tools', hasData: true, settled: false })
    expect(result.stepTools.get(step!.key)).toEqual(['1', '2'])
    expect(result.toolStep.get('1')).toBe(step!.key)
    expect(result.toolStep.get('2')).toBe(step!.key)
  })

  it('keeps tool rows of different (or unknown) model messages as separate steps', () => {
    const rows = [
      msg({ id: 'x:1', sourceMessageId: 'x', tool_calls: [tool('1')] }),
      msg({ id: 'y:2', sourceMessageId: 'y', tool_calls: [tool('2')] }),
      msg({ id: 's1', tool_calls: [tool('3')] }),
      msg({ id: 's2', tool_calls: [tool('4')] }),
    ]
    const result = plan(rows)
    expect(result.steps.map((s) => s.kind)).toEqual(['tools', 'tools', 'tools', 'tools'])
    expect(new Set(['1', '2', '3', '4'].map((id) => result.toolStep.get(id))).size).toBe(4)
  })

  it('keeps every step key when the stream swaps a row id in place', () => {
    const user = msg({ id: 'temp-u', role: 'user', content: 'hi' })
    // A tool row carries its round's id from the moment it has a tool call.
    const toolRow = msg({
      id: 'temp-t',
      sourceMessageId: 'srv',
      tool_calls: [tool('1', { status: 'running' })],
    })
    const body = msg({ id: 'temp-b', content: 'reply', status: 'streaming' })
    const rows = [user, toolRow, body]
    const before = plan(rows).steps.map((s) => s.key)
    user.id = 'u-1'
    toolRow.id = 'srv:1'
    body.id = 'srv-body'
    expect(plan(rows).steps.map((s) => s.key)).toEqual(before)
  })

  it('keeps a tool step key when a resync replaces the row object of the same round', () => {
    const streamed = msg({ id: 'srv:1', sourceMessageId: 'srv', tool_calls: [tool('1')] })
    const before = plan([streamed]).toolStep.get('1')
    const reloaded = msg({ id: 'db-row', sourceMessageId: 'srv', tool_calls: [tool('1')] })
    expect(plan([reloaded]).toolStep.get('1')).toBe(before)
  })

  it('marks user, hidden, error and superseded rows exempt but keeps them as successors', () => {
    const rows = [
      msg({ id: 'u', role: 'user', content: 'hi' }),
      msg({ id: 'h', role: 'user', hidden: true, content: 'ctx' }),
      msg({ id: 'e', status: 'error', content: 'boom' }),
      msg({ id: 'old', superseded: true, content: 'partial', reasoning_content: 'thought' }),
    ]
    const steps = plan(rows).steps
    expect(steps.every((s) => s.exempt && s.hasData && s.settled)).toBe(true)
    expect(plan(rows).byMessage.get(rows[0]!)?.exempt).toBe(steps[0]!.key)
  })

  it('keeps a streaming empty placeholder as a waiting step and drops an empty sealed row', () => {
    const placeholder = msg({ id: 'p', status: 'streaming' })
    const sealed = msg({ id: 'q', status: 'sent' })
    const steps = plan([sealed, placeholder]).steps
    expect(steps).toHaveLength(1)
    expect(steps[0]).toMatchObject({ kind: 'content', hasData: false, settled: false })
    expect(plan([sealed]).byMessage.get(sealed)).toBeUndefined()
  })

  it('opens a reasoning step as soon as thinking starts, before any text', () => {
    const m = msg({
      id: 'p',
      status: 'streaming',
      reasoningStatus: 'thinking',
      reasoning_content: '',
    })
    expect(plan([m]).steps[0]).toMatchObject({ kind: 'reasoning', hasData: false, settled: false })
  })

  it('keeps the reasoning key when the stream moves reasoning between rows of one round', () => {
    // Reasoning first rides on the tool row (placeholder carried) ...
    const toolRow = msg({
      id: 'r1:t1',
      sourceMessageId: 'r1',
      reasoning_content: 'plan',
      reasoningStatus: 'done',
      tool_calls: [tool('t1')],
    })
    const before = plan([toolRow]).steps.map((s) => s.key)
    // ... then moves to the round's body when its text arrives.
    const body = msg({
      id: 'r1',
      sourceMessageId: 'r1',
      reasoning_content: 'plan',
      reasoningStatus: 'done',
      content: 'answer',
      status: 'streaming',
    })
    const moved = { ...toolRow, reasoning_content: undefined, reasoningStatus: undefined }
    const after = plan([body, moved]).steps.map((s) => s.key)
    expect(before).toContain('r1:r')
    expect(after).toContain('r1:r')
  })

  it('never gives a tool row its own waiting body step', () => {
    const row = msg({
      id: 'x:1',
      sourceMessageId: 'x',
      status: 'streaming',
      tool_calls: [tool('1', { status: 'running', result: undefined })],
    })
    expect(plan([row]).steps.map((s) => s.kind)).toEqual(['tools'])
  })

  it('settles a mixed history row with tools and text as tools then body', () => {
    const row = msg({ id: 'h', content: 'done', tool_calls: [tool('1')] })
    expect(plan([row]).steps.map((s) => s.kind)).toEqual(['tools', 'content'])
  })

  it('deduplicates colliding keys within one list', () => {
    const a = msg({ id: 'a', sourceMessageId: 'same', content: 'one' })
    const b = msg({ id: 'b', sourceMessageId: 'same', content: 'two' })
    const stepKeys = plan([a, b]).steps.map((s) => s.key)
    expect(new Set(stepKeys).size).toBe(stepKeys.length)
  })
})

describe('toolSettled', () => {
  it('is final on a result, an error, or done without a pending result', () => {
    expect(toolSettled(tool('1'))).toBe(true)
    expect(toolSettled(tool('1', { result: undefined, status: 'error' }))).toBe(true)
    expect(toolSettled(tool('1', { result: undefined, status: 'done' }))).toBe(true)
  })

  it('is open while running or awaiting its result', () => {
    expect(toolSettled(tool('1', { result: undefined, status: 'running' }))).toBe(false)
    expect(
      toolSettled(tool('1', { result: undefined, status: 'done', awaitingResult: true }))
    ).toBe(false)
  })
})
