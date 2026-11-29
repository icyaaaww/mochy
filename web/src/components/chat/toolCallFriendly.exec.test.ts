import { describe, expect, it } from 'vitest'
import { parseToolArgs, parseToolResult } from './toolCallFormat'
import { buildFriendlyToolView } from './toolCallFriendly'

const ID = '3f2a9c1e-7b44-4d2a-9f0e-5c6d7e8f9a0b'
const done = { status: 'done', resultAvailable: true } as const

// Results go through the same payload parsing the tool card applies.
const exec = (args: unknown, result: string, options = done) =>
  buildFriendlyToolView('exec_command', args, parseToolResult(result), options)

describe('exec_command friendly view', () => {
  it('shows the command, workdir and output of a command that exited 0', () => {
    const view = exec(
      { cmd: 'bun run test', workdir: '/workspace/app', yield_time_ms: 10000 },
      'Wall time: 2.4180 seconds\nProcess exited with code 0\nOutput:\n7 tests passed\n'
    )
    expect(view).toEqual({
      kind: 'command',
      displayName: '运行命令',
      description: '',
      command: 'bun run test',
      workdir: '/workspace/app',
      notes: [],
      exited: true,
      exitCode: '0',
      output: '7 tests passed',
      savedPath: '',
    })
  })

  it('keeps the description as the card title next to the command', () => {
    const view = exec(
      { cmd: 'bun run test', description: ' Run unit tests ' },
      'Wall time: 1.0000 seconds\nProcess exited with code 0\nOutput:\nok\n'
    )
    expect(view).toMatchObject({ description: 'Run unit tests', command: 'bun run test' })
  })

  it('reads a non-zero exit code', () => {
    const view = exec(
      { cmd: 'false' },
      'Wall time: 0.0100 seconds\nProcess exited with code 1\nOutput:\n'
    )
    expect(view).toMatchObject({ workdir: '', exited: true, exitCode: '1', output: '' })
  })

  it('reads a negative exit code', () => {
    const view = exec(
      { cmd: 'kill -9 $$' },
      'Wall time: 0.0100 seconds\nProcess exited with code -1\nOutput:\n'
    )
    expect(view).toMatchObject({ exited: true, exitCode: '-1' })
  })

  it('treats a session ID line as still running', () => {
    const view = exec(
      { cmd: 'sleep 120; echo done' },
      `Wall time: 10.0020 seconds\nProcess running with session ID ${ID}\nOutput:\nstarting\n`
    )
    expect(view).toMatchObject({ exited: false, exitCode: '', output: 'starting' })
  })

  it('keeps the note lines the server puts before the header', () => {
    const view = exec(
      { cmd: 'make build' },
      'Environment auto-created: env-1 (workdir: /workspace)\nKilled after running for 10 minutes.\n' +
        'Wall time: 600.0000 seconds\nProcess exited with code 137\nOutput:\npartial\n'
    )
    expect(view).toMatchObject({
      notes: [
        'Environment auto-created: env-1 (workdir: /workspace)',
        'Killed after running for 10 minutes.',
      ],
      exitCode: '137',
      output: 'partial',
    })
  })

  it('keeps the note of a command that could not move to the background', () => {
    const view = exec(
      { cmd: 'npm start' },
      'Could not move to the background (busy); waited for the command to exit instead.\n' +
        'Wall time: 1.0000 seconds\nProcess exited with code 0\nOutput:\nok\n'
    )
    expect(view).toMatchObject({
      notes: ['Could not move to the background (busy); waited for the command to exit instead.'],
      exited: true,
      output: 'ok',
    })
  })

  it('shows truncated output with its marker and hides the token count line', () => {
    const view = exec(
      { cmd: 'cat big.log' },
      'Wall time: 0.5000 seconds\nProcess exited with code 0\nOriginal token count: 12000\nOutput:\n' +
        'head\n…5000 tokens truncated…\ntail\n'
    )
    expect(view).toMatchObject({
      notes: [],
      exitCode: '0',
      output: 'head\n…5000 tokens truncated…\ntail',
      savedPath: '',
    })
  })

  it('reads the saved path of a truncated output and keeps it out of the output', () => {
    const view = exec(
      { cmd: 'cat big.log' },
      'Wall time: 0.5000 seconds\nProcess exited with code 0\nOriginal token count: 12000\n' +
        'Full output saved to /tmp/tool-results/ab12/cd34-x.txt; Read or Grep it for the omitted part.\n' +
        'Output:\nhead\n…2000 tokens truncated…\ntail\n'
    )
    expect(view).toMatchObject({
      notes: [],
      exited: true,
      savedPath: '/tmp/tool-results/ab12/cd34-x.txt',
      output: 'head\n…2000 tokens truncated…\ntail',
    })
  })

  it('accepts a header whose full output could not be saved', () => {
    const view = exec(
      { cmd: 'cat big.log' },
      `Wall time: 0.5000 seconds\nProcess running with session ID ${ID}\nOriginal token count: 12000\n` +
        'Full output could not be saved: environment unavailable\nOutput:\nhead\n…\ntail\n'
    )
    expect(view).toMatchObject({ exited: false, savedPath: '', output: 'head\n…\ntail' })
  })

  it('takes the header from the result, not from look-alike lines in the output', () => {
    const view = exec(
      { cmd: 'cat result.txt' },
      `Wall time: 0.1000 seconds\nProcess running with session ID ${ID}\nOutput:\n` +
        'Wall time: 9.0000 seconds\nProcess exited with code 0\nOutput:\nold\n'
    )
    expect(view).toMatchObject({
      notes: [],
      exited: false,
      output: 'Wall time: 9.0000 seconds\nProcess exited with code 0\nOutput:\nold',
    })
  })

  it('shows an error text that is not in the layout as plain output', () => {
    const view = exec({ cmd: 'ls' }, 'environment unavailable')
    expect(view).toMatchObject({ notes: [], exited: false, output: 'environment unavailable' })
  })

  it('shows the command while args stream and before any result', () => {
    const view = buildFriendlyToolView(
      'exec_command',
      parseToolArgs('{"cmd":"bun run test -- src/components/chat'),
      undefined,
      { status: 'running' }
    )
    expect(view).toMatchObject({
      kind: 'command',
      command: 'bun run test -- src/components/chat',
      exited: false,
      output: '',
    })
  })

  it('falls back to raw when a finished call has no command', () => {
    expect(exec({}, 'Wall time: 0.1 seconds\nProcess exited with code 0\nOutput:\n')).toBeNull()
  })
})

// History from before exec_command holds Bash calls: {command, description, timeout}
// args and a plain-text result.
describe('legacy Bash friendly view', () => {
  const bash = (args: unknown, result: string | undefined, options: object = done) =>
    buildFriendlyToolView(
      'Bash',
      args,
      result === undefined ? undefined : parseToolResult(result),
      options
    )

  it('shows a Bash call as a command with its description', () => {
    const view = bash(
      { command: 'pwd', description: 'Print working directory', timeout: 20000 },
      '/root\n'
    )
    expect(view).toEqual({
      kind: 'command',
      displayName: '运行命令',
      description: 'Print working directory',
      command: 'pwd',
      workdir: '',
      notes: [],
      exited: false,
      exitCode: '',
      output: '/root',
      savedPath: '',
    })
  })

  it('leaves the description empty when the call has none', () => {
    expect(bash({ command: 'ls /' }, 'bin\netc\n')).toMatchObject({
      description: '',
      command: 'ls /',
      output: 'bin\netc',
    })
  })

  it('keeps stderr and the exit code line in the output', () => {
    expect(bash({ command: 'false' }, 'stderr:\nboom\nExit code: 1')).toMatchObject({
      command: 'false',
      output: 'stderr:\nboom\nExit code: 1',
    })
  })

  it('shows the command while args stream', () => {
    expect(
      bash(parseToolArgs('{"command":"echo hi","description":"Ec'), undefined, {
        status: 'running',
      })
    ).toMatchObject({ kind: 'command', command: 'echo hi', description: 'Ec', output: '' })
  })

  it('falls back to raw when a finished call has no command', () => {
    expect(bash({ description: 'Nothing' }, 'out')).toBeNull()
  })

  it('matches the tool name case-insensitively', () => {
    expect(buildFriendlyToolView('bash', { command: 'pwd' }, '/root', done)).toMatchObject({
      kind: 'command',
    })
  })
})

describe('TaskStop friendly view', () => {
  it('shows a stopped session with its final output and exit code', () => {
    const view = buildFriendlyToolView(
      'TaskStop',
      { task_id: ID },
      parseToolArgs(
        'Wall time: 42.0000 seconds\nProcess exited with code 143\nOutput:\nserver stopped\n'
      ),
      done
    )
    expect(view).toEqual({
      kind: 'stdin',
      action: 'stop',
      displayName: '停止后台命令',
      sessionId: ID,
      shortId: '3f2a9c1e',
      input: '',
      hasInput: false,
      exited: true,
      exitCode: '143',
      output: 'server stopped',
      savedPath: '',
    })
  })
})
