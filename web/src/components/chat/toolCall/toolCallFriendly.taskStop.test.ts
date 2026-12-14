import { describe, expect, it } from 'vitest'
import {
  buildFriendlyToolView,
  getToolCallFailure,
  type FriendlyTaskStopView,
} from './toolCallFriendly'

const done = { status: 'done', resultAvailable: true } as const
const taskId = '7c9e6679-7425-40de-944b-e07fc1f90ae7'

function stopView(...args: Parameters<typeof buildFriendlyToolView>): FriendlyTaskStopView {
  const view = buildFriendlyToolView(...args)
  if (view?.kind !== 'task-stop') throw new Error(`expected task-stop view, got ${view?.kind}`)
  return view
}

describe('TaskStop friendly view', () => {
  it('shows a short task id before the result', () => {
    expect(stopView('TaskStop', { task_id: taskId }, undefined, { status: 'running' })).toEqual({
      kind: 'task-stop',
      displayName: '停止后台任务',
      taskId,
      shortId: '7c9e6679',
      tool: '',
      status: '',
      cancelRequested: false,
    })
  })

  it('reads the stopped task and its final status', () => {
    const result = { id: taskId, call_id: 'c1', run_id: 'r1', tool: 'Bash', status: 'cancelled' }
    expect(stopView('TaskStop', { task_id: taskId }, result, done)).toMatchObject({
      tool: 'Bash',
      status: 'cancelled',
      cancelRequested: false,
    })
  })

  it('tells a still-running task whose cancellation was requested', () => {
    const result = {
      id: taskId,
      tool: 'Bash',
      status: 'running',
      cancel_requested_at: '2026-08-01T10:00:00Z',
    }
    expect(stopView('TaskStop', {}, result, done)).toMatchObject({
      status: 'running',
      cancelRequested: true,
    })
  })

  it('does not treat an already-failed task as a failed stop operation', () => {
    const result = {
      id: taskId,
      tool: 'Agent',
      status: 'failed',
      failure_reason: 'branch already has an active run',
    }
    expect(stopView('TaskStop', { task_id: taskId }, result, done)).toMatchObject({
      tool: 'Agent',
      status: 'failed',
    })
    expect(getToolCallFailure(done, result)).toBe('')
  })

  it('keeps the view of a failure, naming the task by its id', () => {
    const view = stopView('TaskStop', { task_id: taskId }, { error: 'task not found' }, done)
    expect(view).toMatchObject({ shortId: '7c9e6679', status: '' })
  })

  it('shows a stopped monitor on the same card', () => {
    const id = 'm0123456789abcdef0123456789abcdef'
    const result = { id, tool: 'Monitor', status: 'cancelled' }
    expect(stopView('TaskStop', { task_id: id }, result, done)).toEqual({
      kind: 'task-stop',
      displayName: '停止后台任务',
      taskId: id,
      shortId: 'm0123456',
      tool: 'Monitor',
      status: 'cancelled',
      cancelRequested: false,
    })
  })

  it('falls back to the raw view for a result that is not a task', () => {
    expect(buildFriendlyToolView('TaskStop', {}, { id: taskId }, done)).toBeNull()
  })
})
