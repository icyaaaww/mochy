import { describe, expect, it, vi } from 'vitest'
import { createWireStreamHandler } from '@/features/chat/composables/wireStreamHandler'
import type { Message } from '../types'

describe('agUiStreamHandler image_undeliverable error fallback', () => {
  it('shows server message when present and falls back to Chinese copy when empty', () => {
    const messagesMap = { value: {} as Record<string, Message[]> }
    const handler = createWireStreamHandler({
      getConversationId: () => 'conv-1',
      messagesMap,
      onRunComplete: vi.fn(),
    })

    handler.handleEvent({ type: 'RUN_STARTED', threadId: 't1', runId: 'r1' })
    handler.handleEvent({
      type: 'RUN_ERROR',
      code: 'image_undeliverable',
      message: '第 1 张图片无法发送给模型：大小超过上限 32.0 MiB',
    })
    const first = messagesMap.value['conv-1']?.findLast((m) => m.role === 'assistant')
    expect(first?.errorText).toBe('第 1 张图片无法发送给模型：大小超过上限 32.0 MiB')

    handler.resetForNewStream('')
    handler.handleEvent({ type: 'RUN_STARTED', threadId: 't1', runId: 'r2' })
    handler.handleEvent({ type: 'RUN_ERROR', code: 'image_undeliverable', message: '' })
    const second = messagesMap.value['conv-1']?.findLast((m) => m.role === 'assistant')
    expect(second?.errorText).toBe('图片无法发送给模型')
    expect(second?.trouble?.attempts.at(-1)?.error).toBe('图片无法发送给模型')
  })
})
