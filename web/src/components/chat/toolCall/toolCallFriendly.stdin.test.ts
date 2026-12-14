import { describe, expect, it } from 'vitest'
import { buildFriendlyToolView, escapeStdin } from './toolCallFriendly'

const ID = '3f2a9c1e-7b44-4d2a-9f0e-5c6d7e8f9a0b'

describe('write_stdin friendly view', () => {
  it('shows a write with its escaped input and the new output', () => {
    const view = buildFriendlyToolView(
      'write_stdin',
      { session_id: ID, chars: 'y\n' },
      `Wall time: 0.2500 seconds\nProcess running with session ID ${ID}\nOutput:\nContinue? [y/N] y\ngot y\n`,
      { status: 'done', resultAvailable: true }
    )
    expect(view).toEqual({
      kind: 'stdin',
      action: 'write',
      displayName: '向后台命令输入',
      sessionId: ID,
      shortId: '3f2a9c1e',
      input: 'y⏎',
      hasInput: true,
      exited: false,
      exitCode: '',
      output: 'Continue? [y/N] y\ngot y',
      savedPath: '',
    })
  })

  it('titles an empty poll as checking output and reads the exit code', () => {
    const view = buildFriendlyToolView(
      'write_stdin',
      { session_id: ID },
      'Wall time: 3.0000 seconds\nProcess exited with code 3\nOriginal token count: 12000\nOutput:\nfailed\n',
      { status: 'done', resultAvailable: true }
    )
    expect(view).toMatchObject({
      action: 'poll',
      displayName: '查看后台命令输出',
      hasInput: false,
      input: '',
      exited: true,
      exitCode: '3',
      output: 'failed',
    })
  })

  it('reads the saved path of a truncated poll', () => {
    const view = buildFriendlyToolView(
      'write_stdin',
      { session_id: ID },
      `Wall time: 5.0000 seconds\nProcess running with session ID ${ID}\nOriginal token count: 12000\n` +
        'Full output saved to /tmp/tool-results/ab12/ef56-y.txt; Read or Grep it for the omitted part.\n' +
        'Output:\nhead\n…\ntail\n',
      { status: 'done', resultAvailable: true }
    )
    expect(view).toMatchObject({
      action: 'poll',
      savedPath: '/tmp/tool-results/ab12/ef56-y.txt',
      output: 'head\n…\ntail',
    })
  })

  it('does not take an exit line from the command output', () => {
    const view = buildFriendlyToolView(
      'write_stdin',
      { session_id: ID },
      `Wall time: 5.0000 seconds\nProcess running with session ID ${ID}\nOutput:\nProcess exited with code 0\n`,
      { status: 'done', resultAvailable: true }
    )
    expect(view).toMatchObject({ exited: false, output: 'Process exited with code 0' })
  })

  it('falls back to the raw text for errors', () => {
    const view = buildFriendlyToolView(
      'write_stdin',
      { session_id: 'nope' },
      'Unknown process id nope\nNo background commands are running in this conversation.',
      { status: 'done', resultAvailable: true }
    )
    expect(view).toMatchObject({
      exited: false,
      output: 'Unknown process id nope\nNo background commands are running in this conversation.',
    })
    // Streaming args render early; a finished call without an ID falls back to raw.
    expect(
      buildFriendlyToolView('write_stdin', {}, undefined, { status: 'running' })
    ).toMatchObject({ kind: 'stdin', sessionId: '' })
    expect(
      buildFriendlyToolView('write_stdin', {}, 'x', { status: 'done', resultAvailable: true })
    ).toBeNull()
  })

  it('escapes control characters so an interrupt stays visible', () => {
    expect(escapeStdin('\x03')).toBe('^C')
    expect(escapeStdin('\x04')).toBe('^D')
    expect(escapeStdin('\x1b[A')).toBe('^[[A')
    expect(escapeStdin('a\tb\x7f')).toBe('a⇥b^?')
    // One Enter, however the line ending is spelled.
    expect(escapeStdin('y\r\n')).toBe('y⏎')
    expect(escapeStdin('y\r')).toBe('y⏎')
    expect(escapeStdin('y\n')).toBe('y⏎')
    expect(escapeStdin('\r\r\n\n')).toBe('⏎⏎⏎')
    expect(escapeStdin('完成')).toBe('完成')
    expect(escapeStdin('')).toBe('')
  })
})
