import { parseToolCallPayload } from '@/components/chat/toolCall/toolCallFormat'
import { getToolCallFailure } from '@/components/chat/toolCall/toolCallFriendly'
import {
  toolCallIndicatorStatus,
  toolUnexecutedLabel,
} from '@/features/chat/utils/toolCallDisplayStatus'
import type { ToolCallState } from '@/features/chat/types'

export interface ToolSourceStatus {
  kind: 'running' | 'waiting' | 'error' | 'aborted' | 'not-executed' | 'done'
  label: string
  lampClass: string
  textClass: string
}

/** Resolves a call's status lamp and explicit text label across all lifecycle states. */
export function resolveToolSourceStatus(tc: ToolCallState, runActive?: boolean): ToolSourceStatus {
  const unexecuted = toolUnexecutedLabel(tc)
  if (unexecuted) {
    return {
      kind: 'not-executed',
      label: unexecuted,
      lampClass: 'ms-lamp-off',
      textClass: 'text-ink-3',
    }
  }
  const failure = getToolCallFailure(tc, parseToolCallPayload(tc, 'result'))
  const indicator = toolCallIndicatorStatus(tc, failure)
  if (indicator === 'error') {
    return {
      kind: 'error',
      label: '失败',
      lampClass: 'ms-lamp-err',
      textClass: 'text-danger-ink',
    }
  }
  if (runActive === false && tc.result === undefined) {
    return {
      kind: 'aborted',
      label: '已中止',
      lampClass: 'ms-lamp-off',
      textClass: 'text-ink-3',
    }
  }
  if (indicator === 'waiting') {
    return {
      kind: 'waiting',
      label: '等待你回应',
      lampClass: 'ms-lamp-waiting',
      textClass: 'text-accent-ink',
    }
  }
  if (indicator === 'running') {
    return {
      kind: 'running',
      label: '运行中',
      lampClass: 'ms-lamp-run',
      textClass: 'text-run-ink',
    }
  }
  return {
    kind: 'done',
    label: '已完成',
    lampClass: 'ms-lamp-ok',
    textClass: 'text-ink-2',
  }
}
