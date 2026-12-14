import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { profile2 } from '@/features/chat/__tests__/profile2'
import { effectScope } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { useChat } from './useChat'
import { useChatStore } from '../stores/chatStore'
import { useDraftStore } from '../stores/draftStore'
import { conversationTitle } from '../utils/conversationPreview'
import { fetchSessionMessages, streamChatMessage } from '../api/chatApi'
import type { StreamChatCallbacks } from '@/features/chat/api/chatApi'

vi.mock('../api/chatApi', () => ({
  streamChatMessage: vi.fn(),
  fetchSessionMessages: vi.fn(),
}))

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(fetchSessionMessages).mockResolvedValue({ messages: [] })
})
afterEach(() => localStorage.clear())

it.each(['原始问题', ''])('首轮失败后重试保留会话名称（标题 %j）', async (title) => {
  const scope = effectScope()
  const chat = scope.run(() => useChat())!
  const source = {
    id: 'original',
    treeId: 'tree',
    title,
    updatedAt: 1,
    unreadCount: 0,
    lastMessage: {
      id: 'question',
      dbId: 1,
      conversationId: 'original',
      role: 'user' as const,
      content: '原始问题',
      timestamp: 1,
    },
  }
  chat.conversations.value.push(source)
  chat.messages.value.original = [
    source.lastMessage,
    {
      id: 'failed',
      conversationId: 'original',
      role: 'assistant',
      content: '',
      timestamp: 2,
      status: 'error',
    },
  ]
  chat.activeConversationId.value = source.id
  let callbacks!: StreamChatCallbacks
  let finish!: () => void
  vi.mocked(streamChatMessage).mockImplementation(
    (_request, events) =>
      new Promise<void>((resolve) => {
        callbacks = events
        finish = resolve
      })
  )
  const name = conversationTitle(source)
  const retry = chat.regenerateMessage(source.id, 'failed', {
    kind: 'temporary',
    chat: false,
    model: 'model-a',
  })
  const drafts = useDraftStore()
  try {
    // Until the server names its branch the retry shows over its source: no row of its own.
    expect(chat.activeConversationId.value).toBe(source.id)
    expect(useChatStore().viewOf(source.id)).toBeDefined()
    expect(drafts.rows).toEqual([])
    // The feed lists the new branch before its 202 does.
    useChatStore().applyActivities({
      tree: {
        version: 1,
        branches: [
          {
            session_id: 'retry',
            tree_id: 'tree',
            title,
            last_message: '',
            pinned: false,
            updated_at: new Date(2).toISOString(),
            running: false,
            has_unread: false,
            unread_runs: [],
          },
        ],
      },
    })
    callbacks.onAccepted?.({ tree: 'tree', branch: 'retry', queued: false })
    const opened = chat.conversations.value.find((c) => c.id === 'retry')!
    expect(chat.activeConversationId.value).toBe('retry')
    expect(conversationTitle(opened)).toBe(name)
    profile2(callbacks)({ type: 'RUN_STARTED', threadId: 'tree', runId: 'retry-run' })
    expect(conversationTitle(opened)).toBe(name)
    profile2(callbacks)({ type: 'RUN_ERROR', message: '服务暂时不可用' })
    finish()
    await retry
    expect(conversationTitle(opened)).toBe(name)
  } finally {
    finish()
    await retry
    scope.stop()
  }
})
