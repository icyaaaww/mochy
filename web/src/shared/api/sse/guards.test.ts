import { describe, expect, it } from 'vitest'
import { parseAgUiEventPayload } from '@/shared/api/sse/guards'

describe('sse guards', () => {
  it('parseAgUiEventPayload: 解析合法 RUN_STARTED', () => {
    const parsed = parseAgUiEventPayload(
      JSON.stringify({ type: 'RUN_STARTED', threadId: 't1', runId: 'r1' })
    )

    expect(parsed).toEqual({ type: 'RUN_STARTED', threadId: 't1', runId: 'r1' })
  })

  it('parseAgUiEventPayload: RUN_STARTED 缺 runId 仍可解析', () => {
    const parsed = parseAgUiEventPayload(JSON.stringify({ type: 'RUN_STARTED', threadId: 't1' }))
    expect(parsed).toEqual({ type: 'RUN_STARTED', threadId: 't1' })
  })

  it('parseAgUiEventPayload: RUN_STARTED 支持原生游标与协议字段', () => {
    const native = {
      type: 'RUN_STARTED',
      threadId: 't1',
      sessionId: 'b1',
      runId: 'r1',
      execId: 'e1',
      protocolVersion: '2.0',
      resumeCursor: '1.12',
      liveCursor: '1.20',
      roundAfter: 'm1',
    }
    expect(parseAgUiEventPayload(JSON.stringify(native))).toEqual(native)
    expect(
      parseAgUiEventPayload(
        JSON.stringify({ type: 'RUN_STARTED', threadId: 't1', resumeCursor: 12 })
      )
    ).toBeNull()
    expect(
      parseAgUiEventPayload(JSON.stringify({ type: 'RUN_STARTED', threadId: 't1', liveCursor: 20 }))
    ).toBeNull()
  })

  it('parseAgUiEventPayload: RUN_FINISHED 缺 threadId 仍可解析', () => {
    const parsed = parseAgUiEventPayload(JSON.stringify({ type: 'RUN_FINISHED' }))
    expect(parsed).toEqual({ type: 'RUN_FINISHED' })
  })

  it('parseAgUiEventPayload: 解析 TEXT_MESSAGE_CONTENT', () => {
    const parsed = parseAgUiEventPayload(
      JSON.stringify({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm1', delta: 'hello' })
    )
    expect(parsed).toEqual({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm1', delta: 'hello' })
  })

  it('parseAgUiEventPayload: 解析 reasoning 事件', () => {
    expect(
      parseAgUiEventPayload(JSON.stringify({ type: 'REASONING_START', messageId: 'm1' }))
    ).toBeTruthy()
    expect(
      parseAgUiEventPayload(
        JSON.stringify({ type: 'REASONING_MESSAGE_START', messageId: 'r1', role: 'reasoning' })
      )
    ).toBeTruthy()
    expect(
      parseAgUiEventPayload(
        JSON.stringify({ type: 'REASONING_MESSAGE_CONTENT', messageId: 'r1', delta: 'think' })
      )
    ).toBeTruthy()
    expect(
      parseAgUiEventPayload(JSON.stringify({ type: 'REASONING_MESSAGE_END', messageId: 'r1' }))
    ).toBeTruthy()
    expect(
      parseAgUiEventPayload(JSON.stringify({ type: 'REASONING_END', messageId: 'm1' }))
    ).toBeTruthy()
  })

  it('parseAgUiEventPayload: TOOL_CALL_ARGS 使用 delta 字段', () => {
    const parsed = parseAgUiEventPayload(
      JSON.stringify({ type: 'TOOL_CALL_ARGS', toolCallId: 'tc1', delta: '{"key":"val"}' })
    )
    expect(parsed).toBeTruthy()
  })

  it('parseAgUiEventPayload: TOOL_CALL_END 只需 toolCallId', () => {
    const parsed = parseAgUiEventPayload(
      JSON.stringify({ type: 'TOOL_CALL_END', toolCallId: 'tc1' })
    )
    expect(parsed).toEqual({ type: 'TOOL_CALL_END', toolCallId: 'tc1' })
  })

  it('parseAgUiEventPayload: 解析 provider fallback 自定义事件', () => {
    const parsed = parseAgUiEventPayload(
      JSON.stringify({
        type: 'CUSTOM',
        name: 'provider_fallback',
        value: {
          from_provider_id: 'p1',
          from_provider_name: 'Provider 1',
          from_model: 'api-a',
          to_provider_id: 'p2',
          to_provider_name: 'Provider 2',
          to_model: 'api-b',
          reason: 'run_failed_before_stream',
          attempt: 1,
        },
      })
    )

    expect(parsed).toBeTruthy()
  })

  it('parseAgUiEventPayload: 旧事件名被拒绝', () => {
    expect(
      parseAgUiEventPayload(
        JSON.stringify({ type: 'TEXT_MESSAGE_DELTA', messageId: 'm1', delta: 'x' })
      )
    ).toBeNull()
    expect(
      parseAgUiEventPayload(
        JSON.stringify({ type: 'TEXT_MESSAGE_REASONING_START', messageId: 'm1' })
      )
    ).toBeNull()
  })

  it('parseAgUiEventPayload: 步骤与活动快照事件需带名称字段', () => {
    const step = { type: 'STEP_STARTED', stepName: 'context_compaction' }
    expect(parseAgUiEventPayload(JSON.stringify(step))).toEqual(step)
    expect(parseAgUiEventPayload(JSON.stringify({ type: 'STEP_FINISHED' }))).toBeNull()
    const activity = {
      type: 'ACTIVITY_SNAPSHOT',
      messageId: 'context_compaction',
      activityType: 'context_compaction',
      content: { message_id: 3 },
      replace: true,
    }
    expect(parseAgUiEventPayload(JSON.stringify(activity))).toEqual(activity)
    expect(
      parseAgUiEventPayload(JSON.stringify({ type: 'ACTIVITY_SNAPSHOT', messageId: 'x' }))
    ).toBeNull()
  })
})
