import { describe, expect, it } from 'vitest'
import type { AskUserMeta, ToolCallState } from '@/features/chat/types'
import { toolCallDisplayStatus, toolCallIndicatorStatus } from './toolCallDisplayStatus'

const call = (patch: Partial<ToolCallState> = {}): ToolCallState => ({
  id: 'call_1',
  name: 'use_environment',
  args: {},
  status: 'running',
  ...patch,
})
const asking = (askUser: AskUserMeta, patch: Partial<ToolCallState> = {}) =>
  call({ ...patch, meta: { askUser } })

describe('toolCallIndicatorStatus', () => {
  it('waits while a question is open, whatever the call itself reports', () => {
    const open: AskUserMeta = { status: 'pending', expiresAt: 0, timeoutMs: 30000 }
    for (const status of ['running', 'done'] as const) {
      expect(toolCallIndicatorStatus(asking(open, { status }))).toBe('waiting')
      expect(toolCallIndicatorStatus(asking(open, { status, awaitingResult: true }))).toBe(
        'waiting'
      )
    }
  })

  it('leaves waiting once the question settles', () => {
    const answered: AskUserMeta = { status: 'answered', answers: [{ selected: ['允许'] }] }
    expect(toolCallIndicatorStatus(asking(answered, { status: 'done' }))).toBe('done')
    expect(toolCallIndicatorStatus(asking(answered, { awaitingResult: true }))).toBe('running')
    expect(toolCallIndicatorStatus(asking({ status: 'timed_out' }, { status: 'error' }))).toBe(
      'error'
    )
  })

  it('matches the display status without a question', () => {
    for (const patch of [
      {},
      { status: 'done' as const },
      { status: 'done' as const, awaitingResult: true },
      { status: 'error' as const, awaitingResult: true },
      { meta: {} },
    ]) {
      expect(toolCallIndicatorStatus(call(patch))).toBe(toolCallDisplayStatus(call(patch)))
    }
  })

  it('never changes the display status behaviour reads', () => {
    const open: AskUserMeta = { status: 'pending', expiresAt: 0, timeoutMs: 30000 }
    expect(toolCallDisplayStatus(asking(open))).toBe('running')
  })
})
