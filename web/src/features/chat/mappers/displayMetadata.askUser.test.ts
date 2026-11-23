import { describe, expect, it } from 'vitest'
import {
  applyAskUserState,
  parseAskUserEvent,
  parseAskUserMeta,
  parseAskUserPrompt,
} from './displayMetadata'
import { ASK_USER_STATUSES, isAskUserStatus } from '../types'

describe('parseAskUserMeta', () => {
  it('parses an answered state with other text', () => {
    expect(
      parseAskUserMeta({
        status: 'answered',
        answers: [{ selected: ['MySQL'] }, { selected: [], other: 'SQLite' }],
      })
    ).toEqual({
      status: 'answered',
      answers: [{ selected: ['MySQL'] }, { selected: [], other: 'SQLite' }],
    })
  })

  it('parses a timed out state as having no answers', () => {
    expect(parseAskUserMeta({ status: 'timed_out' })).toEqual({ status: 'timed_out' })
    // Older records carried applied defaults; they were never the user's choice.
    expect(
      parseAskUserMeta({ status: 'timed_out', answers: [{ selected: ['A'], source: 'default' }] })
    ).toEqual({ status: 'timed_out' })
  })

  it.each(['cancelled', 'superseded'] as const)('parses a persisted %s state', (status) => {
    expect(parseAskUserMeta({ status })).toEqual({ status })
  })

  it.each([
    ['nothing', undefined],
    ['pending is not settled', { status: 'pending', answers: [] }],
    ['unknown status', { status: 'weird', answers: [] }],
    ['missing answers', { status: 'answered' }],
    ['malformed answer', { status: 'answered', answers: [{ selected: 'A' }] }],
    ['array', [1]],
  ])('rejects %s', (_, value) => {
    expect(parseAskUserMeta(value)).toBeUndefined()
  })

  it('drops unknown fields and non-string labels', () => {
    expect(
      parseAskUserMeta({ status: 'answered', answers: [{ selected: ['A', 3], source: 'user' }] })
    ).toEqual({ status: 'answered', answers: [{ selected: ['A'] }] })
  })
})

// Server-written prompt as the backend serializes toolmeta.PromptMeta.
const wirePrompt = {
  kind: 'mount_machine',
  question: '是否允许本会话使用你的电脑「mbp」？',
  detail: '允许后，Agent 可以在这台电脑上运行命令。拒绝后，Agent 继续在容器里工作。',
  header: '使用电脑',
  options: [
    { label: '允许', description: 'Agent 可以在这台电脑上运行命令' },
    { label: '拒绝', description: 'Agent 继续在容器里工作' },
  ],
  default: '拒绝',
}
const flatPrompt = wirePrompt

describe('parseAskUserPrompt', () => {
  it('parses a server prompt', () => {
    expect(parseAskUserPrompt(wirePrompt)).toEqual(flatPrompt)
  })

  it('drops unknown fields and defaults a missing header and detail', () => {
    const { header: _header, detail: _detail, ...rest } = wirePrompt
    expect(parseAskUserPrompt({ ...rest, extra: 1 })).toEqual({
      ...flatPrompt,
      header: '',
      detail: '',
    })
  })

  it.each([
    ['nothing', undefined],
    ['missing kind', { ...wirePrompt, kind: undefined }],
    ['question not a string', { ...wirePrompt, question: 3 }],
    ['default not offered', { ...wirePrompt, default: '也许' }],
    ['missing default', { ...wirePrompt, default: undefined }],
    ['one option', { ...wirePrompt, options: [wirePrompt.options[1]] }],
    ['malformed option', { ...wirePrompt, options: [...wirePrompt.options, { label: 3 }] }],
  ])('rejects %s', (_, value) => {
    expect(parseAskUserPrompt(value)).toBeUndefined()
  })
})

describe('parseAskUserMeta with a server prompt', () => {
  it.each([
    ['answered', { status: 'answered', answers: [{ selected: ['允许'] }], prompt: wirePrompt }],
    ['timed_out', { status: 'timed_out', prompt: wirePrompt }],
  ])('keeps the prompt when %s', (_, value) => {
    expect(parseAskUserMeta(value)?.prompt).toEqual(flatPrompt)
  })

  it('drops a malformed prompt but keeps the settled state', () => {
    expect(parseAskUserMeta({ status: 'timed_out', prompt: { kind: 'x' } })).toEqual({
      status: 'timed_out',
    })
  })
})

describe('ASK_USER_STATUSES', () => {
  it('lists every lifecycle status and guards unknown values', () => {
    expect(ASK_USER_STATUSES).toEqual([
      'pending',
      'answered',
      'timed_out',
      'cancelled',
      'superseded',
    ])
    for (const status of ASK_USER_STATUSES) expect(isAskUserStatus(status)).toBe(true)
    for (const value of ['expired', '', undefined, 1]) expect(isAskUserStatus(value)).toBe(false)
  })
})

describe('parseAskUserEvent', () => {
  it('turns the remaining away time into a local deadline', () => {
    expect(
      parseAskUserEvent(
        { tool_call_id: 'c', status: 'pending', expires_in_ms: 5000, timeout_ms: 30000 },
        1000
      )
    ).toEqual({
      toolCallId: 'c',
      meta: { status: 'pending', expiresAt: 6000, timeoutMs: 30000 },
    })
  })

  it('captures question_id from live events and id from pending-questions reads', () => {
    expect(
      parseAskUserEvent({ question_id: 'q-live', tool_call_id: 'c', status: 'pending' })
    ).toEqual({
      toolCallId: 'c',
      meta: { status: 'pending', questionId: 'q-live' },
    })
    expect(parseAskUserEvent({ id: 'q-rest', tool_call_id: 'c', status: 'pending' })).toEqual({
      toolCallId: 'c',
      meta: { status: 'pending', questionId: 'q-rest' },
    })
  })

  it('has no deadline while someone watches, and keeps engaged, kind, and the prompt', () => {
    expect(
      parseAskUserEvent({ tool_call_id: 'c', status: 'pending', engaged: true, prompt: wirePrompt })
    ).toEqual({
      toolCallId: 'c',
      meta: { status: 'pending', kind: 'approval', engaged: true, prompt: flatPrompt },
    })
    expect(
      parseAskUserEvent({
        id: 'q-1',
        tool_call_id: 'c',
        kind: 'question',
        status: 'pending',
      })
    ).toEqual({
      toolCallId: 'c',
      meta: { status: 'pending', questionId: 'q-1', kind: 'question' },
    })
    expect(
      parseAskUserEvent({
        id: 'q-2',
        tool_call_id: 'c',
        kind: 'approval',
        status: 'pending',
        prompt: wirePrompt,
      })
    ).toEqual({
      toolCallId: 'c',
      meta: { status: 'pending', questionId: 'q-2', kind: 'approval', prompt: flatPrompt },
    })
  })

  it('clamps a negative remaining time to now and ignores a bad timeout', () => {
    expect(
      parseAskUserEvent(
        { tool_call_id: 'c', status: 'pending', expires_in_ms: -10, timeout_ms: 0 },
        1000
      )?.meta
    ).toEqual({ status: 'pending', expiresAt: 1000 })
  })

  it.each(['answered', 'timed_out', 'cancelled', 'superseded'] as const)(
    'parses a terminal %s state without a clock',
    (status) => {
      expect(
        parseAskUserEvent({ tool_call_id: 'c', status, expires_in_ms: 5, engaged: true })
      ).toEqual({ toolCallId: 'c', meta: { status } })
    }
  )

  it.each([
    ['nothing', undefined],
    ['missing id', { status: 'pending' }],
    ['unknown status', { tool_call_id: 'c', status: 'expired' }],
    ['array', [{ tool_call_id: 'c', status: 'pending' }]],
  ])('rejects %s', (_, value) => {
    expect(parseAskUserEvent(value)).toBeUndefined()
  })
})

describe('applyAskUserState', () => {
  it('applies a state to an open call', () => {
    const tc: Parameters<typeof applyAskUserState>[0] = { meta: { askUser: { status: 'pending' } } }
    expect(applyAskUserState(tc, { status: 'superseded' })).toBe(true)
    expect(tc.meta?.askUser).toEqual({ status: 'superseded' })
  })

  it('applies to a call without meta yet', () => {
    const tc: Parameters<typeof applyAskUserState>[0] = {}
    expect(applyAskUserState(tc, { status: 'pending' })).toBe(true)
    expect(tc.meta?.askUser).toEqual({ status: 'pending' })
  })

  it('leaves a call that already has its result', () => {
    const tc: Parameters<typeof applyAskUserState>[0] = {
      result: 'done',
      meta: { askUser: { status: 'cancelled' } },
    }
    expect(applyAskUserState(tc, { status: 'pending' })).toBe(false)
    expect(tc.meta?.askUser).toEqual({ status: 'cancelled' })
  })

  it('leaves an answered card whose answers are known', () => {
    const answered = { status: 'answered' as const, answers: [{ selected: ['A'] }] }
    const tc: Parameters<typeof applyAskUserState>[0] = { meta: { askUser: answered } }
    expect(applyAskUserState(tc, { status: 'answered' })).toBe(false)
    expect(tc.meta?.askUser).toBe(answered)
  })
})
