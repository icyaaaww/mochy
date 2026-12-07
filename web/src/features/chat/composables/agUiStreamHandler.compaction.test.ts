import { ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { createAgUiStreamHandler } from './agUiStreamHandler'
import { createWireStreamHandler } from './wireStreamHandler'
import type { Message } from '@/features/chat/types'
import { systemNoticeLabel } from '@/features/chat/utils/systemNotice'

const CONV = 'conv-compact'

const baseUser = (): Message => ({
  id: 'u1',
  conversationId: CONV,
  role: 'user',
  content: 'hi',
  timestamp: 1,
  status: 'sent',
})

const baseAssistant = (id = 'a1', dbId = 2): Message => ({
  id,
  sourceMessageId: id,
  dbId,
  conversationId: CONV,
  role: 'assistant',
  content: 'hello',
  timestamp: 2,
  status: 'sent',
})

describe('agUiStreamHandler compaction and context notices', () => {
  it('skips creating an empty assistant placeholder on manual compact RUN_STARTED (profile 3 and profile 2)', () => {
    const messagesMap = ref<Record<string, Message[]>>({ [CONV]: [baseUser(), baseAssistant()] })
    const handler = createAgUiStreamHandler({
      getConversationId: () => CONV,
      messagesMap,
      onRunComplete: () => {},
    })
    handler.handleEvent({
      type: 'RUN_STARTED',
      threadId: CONV,
      runId: 'r-compact',
      metadata: { 'mochy.profile': 3, 'mochy.runKind': 'compact' },
    })
    expect(messagesMap.value[CONV]).toHaveLength(2)

    // Profile 2 upcast via createWireStreamHandler behaves identically.
    const map2 = ref<Record<string, Message[]>>({ [CONV]: [baseUser(), baseAssistant()] })
    const wire = createWireStreamHandler({
      getConversationId: () => CONV,
      messagesMap: map2,
      onRunComplete: () => {},
    })
    wire.handleEvent({
      type: 'RUN_STARTED',
      threadId: CONV,
      runId: 'r-compact-2',
      runKind: 'compact',
    })
    expect(map2.value[CONV]).toHaveLength(2)

    // RUN_ERROR still creates an error bubble on demand.
    wire.handleEvent({ type: 'RUN_ERROR', message: 'summary failed' })
    expect(map2.value[CONV]).toHaveLength(3)
    expect(map2.value[CONV]![2]).toMatchObject({ status: 'error', errorText: 'summary failed' })
  })

  it('forwards compaction_started and ACTIVITY_SNAPSHOT summary to callbacks', () => {
    const messagesMap = ref<Record<string, Message[]>>({ [CONV]: [baseUser(), baseAssistant()] })
    const onCompactionStarted = vi.fn()
    const onCompactionCompleted = vi.fn()
    const handler = createWireStreamHandler({
      getConversationId: () => CONV,
      messagesMap,
      onCompactionStarted,
      onCompactionCompleted,
      onRunComplete: () => {},
    })
    handler.handleEvent({ type: 'RUN_STARTED', threadId: CONV, runId: 'r1', runKind: 'compact' })
    handler.handleEvent({ type: 'STEP_STARTED', stepName: 'context_compaction' })
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'compaction_started',
      value: { message_id: 2, message_uid: 'a1' },
    })
    expect(onCompactionStarted).toHaveBeenCalledWith({ no: 2, uid: 'a1' })

    handler.handleEvent({
      type: 'ACTIVITY_SNAPSHOT',
      messageId: 'context_compaction',
      activityType: 'context_compaction',
      content: { message_id: 2, message_uid: 'a1', summary: 'Compacted summary text' },
    })
    expect(messagesMap.value[CONV]![1]!.compactedAbove).toBe(true)
    expect(messagesMap.value[CONV]![1]!.compactionSummary).toBe('Compacted summary text')
    expect(onCompactionCompleted).toHaveBeenCalledWith({
      no: 2,
      uid: 'a1',
      summary: 'Compacted summary text',
    })
  })

  it('inserts live skill_update context_notice above an empty streaming placeholder and dedups by id', () => {
    const messagesMap = ref<Record<string, Message[]>>({ [CONV]: [baseUser()] })
    const handler = createWireStreamHandler({
      getConversationId: () => CONV,
      messagesMap,
      onRunComplete: () => {},
    })
    handler.handleEvent({ type: 'RUN_STARTED', threadId: CONV, runId: 'r1' })
    // RUN_STARTED appended an empty streaming placeholder at index 1.
    expect(messagesMap.value[CONV]).toHaveLength(2)

    const noticeEvent = {
      type: 'CUSTOM' as const,
      name: 'context_notice',
      value: {
        id: 'ctx:b1:7',
        kind: 'skill_update',
        skills: { updated: ['pdf'], added: ['sql'] },
        text: '<system-reminder>\nSkills updated\n</system-reminder>',
      },
    }
    handler.handleEvent(noticeEvent)
    handler.handleEvent(noticeEvent) // duplicate id ignored

    const list = messagesMap.value[CONV]!
    expect(list).toHaveLength(3)
    expect(list[1]).toMatchObject({
      id: 'ctx:b1:7',
      hidden: true,
      notice: true,
      continuesRun: true,
      content: '<system-reminder>\nSkills updated\n</system-reminder>',
      systemReminder: { type: 'skill_update', added: ['sql'], updated: ['pdf'] },
    })
    expect(systemNoticeLabel(list[1]!)).toBe('Skill 已变更：新增 sql；更新 pdf')
    // Empty streaming placeholder remains below the notice.
    expect(list[2]!.role).toBe('assistant')
    expect(list[2]!.status).toBe('streaming')
  })
})
