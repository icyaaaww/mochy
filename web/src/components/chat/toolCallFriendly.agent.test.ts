import { describe, expect, it } from 'vitest'
import { buildFriendlyToolView, parseAgentResult, type FriendlyAgentView } from './toolCallFriendly'

function agentView(...args: Parameters<typeof buildFriendlyToolView>): FriendlyAgentView {
  const view = buildFriendlyToolView(...args)
  if (view?.kind !== 'agent') throw new Error(`expected agent view, got ${view?.kind}`)
  return view
}

const completed = [
  'status: completed',
  'session_id: session_c',
  'conversation_id: tree_c',
  'environment_id: env_c',
  '',
  '<result>',
  'aarch64',
  '</result>',
].join('\n')

describe('parseAgentResult', () => {
  it('reads the wrapped final message', () => {
    expect(parseAgentResult(completed)).toEqual({ result: 'aarch64', error: '' })
  })

  it('reads the error line and drops the note meant for the model', () => {
    const text =
      'status: error\nerror: boom\n\nThe sub-agent produced no final message before stopping.'
    expect(parseAgentResult(text)).toEqual({ result: '', error: 'boom' })
  })

  it('tolerates empty and unstructured text', () => {
    expect(parseAgentResult('')).toEqual({ result: '', error: '' })
    expect(parseAgentResult('plain')).toEqual({ result: '', error: '' })
  })
})

describe('Agent friendly view', () => {
  it('shows the task while running, with the live round from progress', () => {
    const view = agentView(
      'Agent',
      { description: 'Kernel info', prompt: 'Run uname' },
      undefined,
      {
        status: 'running',
        progress: { done: 0, total: 0, bytes: 0, total_bytes: 0, round: 2 },
      }
    )
    expect(view).toMatchObject({
      displayName: '子 Agent',
      description: 'Kernel info',
      prompt: 'Run uname',
      continuedSessionId: '',
      status: 'running',
      round: 2,
      result: '',
    })
  })

  it('takes status from metadata and the final message from the result', () => {
    const view = agentView('Agent', { description: 'd', prompt: 'p' }, completed, {
      status: 'done',
      resultAvailable: true,
      subagentMeta: { status: 'completed', agent_name: 'common' },
    })
    expect(view).toMatchObject({
      status: 'completed',
      agentName: 'common',
      result: 'aarch64',
    })
  })

  it.each(['max_iterations', 'cancelled', 'error'])('reports the %s status', (status) => {
    const view = agentView('Agent', { prompt: 'p' }, 'status: completed\n\nnote', {
      status: 'done',
      resultAvailable: true,
      subagentMeta: { status },
    })
    expect(view.status).toBe(status)
  })

  it('does not read status from the text meant for the model', () => {
    const view = agentView('Agent', { prompt: 'p', session_id: 'session_c' }, completed, {
      status: 'done',
      resultAvailable: true,
    })
    expect(view).toMatchObject({
      displayName: '发消息',
      status: 'unknown',
      continuedSessionId: 'session_c',
    })
  })

  it('reports a tool-level failure as error', () => {
    const view = agentView('Agent', { prompt: 'p' }, undefined, { status: 'error' })
    expect(view.status).toBe('error')
  })

  it('falls back to the raw view when a finished call has no prompt', () => {
    expect(
      buildFriendlyToolView('Agent', {}, completed, { status: 'done', resultAvailable: true })
    ).toBeNull()
  })

  it('matches the tool name case-insensitively but not other tools', () => {
    expect(buildFriendlyToolView('agent', { prompt: 'p' })?.kind).toBe('agent')
    expect(buildFriendlyToolView('agent_status', { prompt: 'p' })).toBeNull()
  })
})

it('keeps the run outcome while showing pending background work', () => {
  expect(
    agentView('Agent', { prompt: 'p' }, completed, {
      status: 'done',
      subagentMeta: { status: 'completed', background_work_pending: true },
    })
  ).toMatchObject({ status: 'completed', backgroundWorkPending: true, result: 'aarch64' })
  expect(
    agentView('Agent', { prompt: 'p' }, completed, {
      status: 'done',
      subagentMeta: { status: 'completed' },
    }).backgroundWorkPending
  ).toBe(false)
})
