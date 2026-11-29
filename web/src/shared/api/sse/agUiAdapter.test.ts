import { describe, expect, it, vi } from 'vitest'
import {
  createAgUiStreamAdapter,
  NON_RECOVERABLE_CHAT_STREAM_MESSAGE,
} from '@/shared/api/sse/agUiAdapter'

describe('createAgUiStreamAdapter', () => {
  it('一条流只触发一次 onDone；[DONE] 不是 AG-UI 事件，不结束流', () => {
    const onDone = vi.fn()
    const adapter = createAgUiStreamAdapter({ onDone })
    const finished = JSON.stringify({ type: 'RUN_FINISHED', threadId: 't', runId: 'r' })

    adapter.handleMessage({ data: '[DONE]' })
    expect(onDone).not.toHaveBeenCalled()
    expect(() => adapter.ensureCompleted()).toThrow(NON_RECOVERABLE_CHAT_STREAM_MESSAGE)
    adapter.handleMessage({ data: finished })
    adapter.handleMessage({ data: finished })

    expect(onDone).toHaveBeenCalledTimes(1)
  })

  it('把 SSE 事件 id（流 offset）随事件一并透传，缺省为 undefined', () => {
    const onEvent = vi.fn()
    const adapter = createAgUiStreamAdapter({ onEvent })
    const delta = { type: 'TEXT_MESSAGE_CONTENT', messageId: 'm', delta: 'x' }

    adapter.handleMessage({ data: JSON.stringify(delta), id: '7' })
    adapter.handleMessage({ data: JSON.stringify(delta) })

    expect(onEvent).toHaveBeenNthCalledWith(1, delta, '7')
    expect(onEvent).toHaveBeenNthCalledWith(2, delta, undefined)
  })

  it('收到 RUN_FINISHED 时触发 onEvent 和 onDone', () => {
    const onDone = vi.fn()
    const onEvent = vi.fn()
    const adapter = createAgUiStreamAdapter({ onDone, onEvent })

    adapter.handleMessage({
      data: JSON.stringify({
        type: 'RUN_FINISHED',
        threadId: 'thread_1',
        runId: 'run_1',
      }),
    })

    expect(onEvent).toHaveBeenCalledTimes(1)
    expect(onDone).toHaveBeenCalledTimes(1)
  })

  it('RUN_FINISHED 缺 runId 也会被接收（不影响结束信号）', () => {
    const onDone = vi.fn()
    const onEvent = vi.fn()
    const adapter = createAgUiStreamAdapter({ onDone, onEvent })

    adapter.handleMessage({
      data: JSON.stringify({
        type: 'RUN_FINISHED',
        threadId: 'thread_1',
        // runId 缺失
      }),
    })

    expect(onEvent).toHaveBeenCalledTimes(1)
    expect(onDone).toHaveBeenCalledTimes(1)
  })

  it('RUN_FINISHED 缺 threadId 也会被接收（优先保证流能结束）', () => {
    const onDone = vi.fn()
    const onEvent = vi.fn()
    const adapter = createAgUiStreamAdapter({ onDone, onEvent })

    adapter.handleMessage({
      data: JSON.stringify({
        type: 'RUN_FINISHED',
        // threadId 缺失
      }),
    })

    expect(onEvent).toHaveBeenCalledTimes(1)
    expect(onDone).toHaveBeenCalledTimes(1)
  })

  it('未结束时 ensureCompleted 抛出不可恢复错误提示', () => {
    const adapter = createAgUiStreamAdapter({})

    expect(() => adapter.ensureCompleted()).toThrowError(NON_RECOVERABLE_CHAT_STREAM_MESSAGE)
  })
})
