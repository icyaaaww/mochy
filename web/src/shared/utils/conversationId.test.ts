import { describe, expect, it } from 'vitest'
import { DEMO_CONVERSATION_ID, isEphemeralConversationId } from './conversationId'

describe('isEphemeralConversationId', () => {
  it.each([
    ['local_123', false],
    [DEMO_CONVERSATION_ID, true],
    ['tree_1', false],
    ['', false],
    ['capability-demo-2', false],
  ])('%s -> %s', (id, expected) => {
    expect(isEphemeralConversationId(id)).toBe(expected)
  })
})
