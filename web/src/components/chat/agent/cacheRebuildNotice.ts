import type { WorkMode } from '@/features/agent/sessionTypes'
import type { Message } from '@/features/chat/types'
import type { HeaderNotice } from '../notice/ChatHeaderNotice.vue'

export interface CacheRebuildNoticeInput {
  ready: boolean
  messages: readonly Message[]
  activeInstructionsHash: string
  draftInstructionsHash: string
  activeEpochHasMemory: boolean
  draftMode: WorkMode
}

/**
 * Returns a non-blocking warning notice when the next send on a branch with
 * history will mutate the request head and rebuild the upstream prompt cache:
 * either because the effective system instructions diverged from the active
 * epoch/delta, or because the active epoch carries memory and switching
 * between Agent and Chat adds or strips memory from the head snapshot.
 */
export function resolveCacheRebuildNotice(input: CacheRebuildNoticeInput): HeaderNotice | null {
  if (!input.ready || input.messages.length === 0 || input.activeInstructionsHash === '') {
    return null
  }
  if (input.draftInstructionsHash !== input.activeInstructionsHash.toLowerCase()) {
    return { kind: 'warning', message: '提示词已变更，下次发送将重建上下文缓存' }
  }
  if (input.activeEpochHasMemory) {
    const lastRunMode = input.messages.findLast(
      (m) => m.role === 'assistant' && m.mode && !m.hidden
    )?.mode
    if (lastRunMode && input.draftMode !== lastRunMode) {
      return { kind: 'warning', message: '模式切换将变更记忆上下文，下次发送将重建上下文缓存' }
    }
  }
  return null
}
