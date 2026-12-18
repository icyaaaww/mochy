import { describe, expect, it, vi } from 'vitest'
import { createWireStreamHandler } from '@/features/chat/composables/wireStreamHandler'
import type { Message } from '@/features/chat/types'

describe('agUiStreamHandler context_state custom event', () => {
  it('forwards valid instructions_hash updates and ignores malformed payloads', () => {
    const onContextState = vi.fn()
    const messagesMap = { value: { c1: [] as Message[] } }
    const handler = createWireStreamHandler({
      getConversationId: () => 'c1',
      messagesMap,
      onRunComplete: vi.fn(),
      onContextState,
    })

    const validHash = 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'context_state',
      value: { instructions_hash: validHash },
    })
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'context_state',
      value: { instructions_hash: validHash, epoch_has_memory: true },
    })

    // Malformed or empty values must be ignored cleanly.
    handler.handleEvent({ type: 'CUSTOM', name: 'context_state', value: null })
    handler.handleEvent({ type: 'CUSTOM', name: 'context_state', value: {} })
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'context_state',
      value: { instructions_hash: '' },
    })
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'context_state',
      value: { instructions_hash: 42 },
    })

    expect(onContextState).toHaveBeenCalledTimes(2)
    expect(onContextState).toHaveBeenNthCalledWith(1, {
      instructionsHash: validHash,
      epochHasMemory: false,
    })
    expect(onContextState).toHaveBeenNthCalledWith(2, {
      instructionsHash: validHash,
      epochHasMemory: true,
    })
  })
})
