import { describe, expect, it } from 'vitest'
import type { SessionMessage } from '@/features/chat/wire'
import { parseSystemReminder } from './displayMetadata'
import { mapSessionMessages, sessionMessageToMessage } from './sessionMappers'
import { systemNoticeLabel } from '../utils/systemNotice'
import { nativeRow } from '../__tests__/nativeRowFixture'

const fired = {
  type: 'monitor',
  monitor_id: 'm0123456789abcdef0123456789abcdef',
  description: 'CI 状态',
  status: 'fired',
  output: 'run 42 failed\n',
  exit: 1,
}

describe('parseSystemReminder for a monitor', () => {
  it('keeps a fired notice with its exit code', () => {
    expect(parseSystemReminder(fired)).toEqual(fired)
  })

  it('keeps an exited stream with its last lines and exit code', () => {
    const exited = { ...fired, status: 'exited', output: 'bye', exit: 0 }
    expect(parseSystemReminder(exited)).toEqual(exited)
  })

  it('keeps an exited stream whose process was lost, which has no exit code', () => {
    const lost = { ...fired, status: 'exited', output: '', exit: undefined }
    const { exit: _, ...want } = lost
    expect(parseSystemReminder(lost)).toEqual(want)
  })

  it.each(['check_failing', 'environment_gone'])(
    'keeps an end notice (%s), which has no exit code',
    (status) => {
      const end = {
        type: 'monitor',
        monitor_id: fired.monitor_id,
        description: fired.description,
        status,
        output: 'exit 127: command not found',
      }
      expect(parseSystemReminder(end)).toEqual(end)
    }
  )

  it('drops an exit code that is not a number', () => {
    expect(parseSystemReminder({ ...fired, exit: '1' })).not.toHaveProperty('exit')
  })

  it('keeps an empty output and description as they are', () => {
    expect(parseSystemReminder({ ...fired, output: '', description: '' })).toMatchObject({
      output: '',
      description: '',
    })
  })

  it.each([
    ['no id', { ...fired, monitor_id: undefined }],
    ['an empty id', { ...fired, monitor_id: '' }],
    ['no description', { ...fired, description: 1 }],
    ['no output', { ...fired, output: null }],
    ['an unknown status', { ...fired, status: 'cancelled' }],
    ['no status', { ...fired, status: undefined }],
  ])('rejects a monitor notice with %s', (_name, value) => {
    expect(parseSystemReminder(value)).toBeUndefined()
  })
})

describe('a monitor notice in the conversation', () => {
  it('reads as one labelled notice from history, raw text kept to expand', () => {
    const text = '<system-reminder kind="monitor" status="fired">…</system-reminder>'
    const [message] = mapSessionMessages(
      [nativeRow({ role: 'user', text, display: { system_reminder: fired } })],
      'conv'
    )
    expect(message).toMatchObject({ notice: true, hidden: true, systemReminder: fired })
    expect(message?.content).toBe(text)
    expect(systemNoticeLabel(message!)).toBe('Monitor 已触发：CI 状态')
  })

  it('reads the same from a live inbox row', () => {
    const raw: SessionMessage = {
      role: 'user',
      content: 'CI 状态\nrun 42 failed',
      extra: { _display: { system_reminder: { ...fired, status: 'environment_gone' } } },
    }
    const message = sessionMessageToMessage(raw, 'conv', 0)
    expect(message.systemReminder).toMatchObject({ type: 'monitor', status: 'environment_gone' })
  })
})
