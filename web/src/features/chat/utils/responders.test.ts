import { describe, expect, it } from 'vitest'
import type { Message } from '@/features/chat/types'
import {
  extractConversationAvatars,
  messageResponders,
  resolveAvatarModels,
  responderAvatars,
} from './responders'

const reply = (partial: Partial<Message>): Message => ({
  id: String(Math.random()),
  conversationId: 'c',
  role: 'assistant',
  content: 'x',
  timestamp: 0,
  ...partial,
})

describe('responder avatars', () => {
  it('shows the latest distinct responders, oldest first, an agent over its model', () => {
    expect(
      responderAvatars([
        { mode: 'chat', model: 'a' },
        { mode: 'agent', model: 'b', agent_id: 'writer' },
        { mode: 'chat', model: 'a' },
        { mode: 'agent', model: 'c' },
      ])
    ).toEqual([
      { type: 'agent', id: 'writer', modelId: 'b' },
      { type: 'model', id: 'a' },
      { type: 'agent', id: 'mode:agent:c', modelId: 'c' },
    ])
  })

  it('keeps at most the limit, the most recent ones', () => {
    const many = ['a', 'b', 'c', 'd', 'e'].map((model) => ({ mode: 'chat', model }))
    expect(responderAvatars(many).map((a) => a.id)).toEqual(['b', 'c', 'd', 'e'])
  })

  it('an empty path has no avatars', () => {
    expect(responderAvatars([])).toEqual([])
  })

  it('reads loaded history like the server reads the path: visible replies only', () => {
    const messages = [
      reply({ role: 'user', model: 'ignored' }),
      reply({ mode: 'chat', model: 'a' }),
      reply({ mode: 'chat', model: 'z', hidden: true }),
      reply({ mode: 'agent', model: 'b', agent: 'writer' }),
      reply({ content: 'no responder' }),
    ]
    expect(messageResponders(messages)).toEqual([
      { mode: 'chat', model: 'a', agent_id: undefined },
      { mode: 'agent', model: 'b', agent_id: 'writer' },
    ])
  })

  it('resolves catalog model ids reactively and deduplicates equivalent responders', () => {
    const resolve = (id: string | undefined) => (id === 'mdl_1' ? 'claude-sonnet' : id)
    expect(
      responderAvatars(
        [
          { mode: 'chat', model: 'mdl_1' },
          { mode: 'chat', model: 'claude-sonnet' },
          { mode: 'agent', model: 'mdl_1' },
        ],
        4,
        resolve
      )
    ).toEqual([
      { type: 'model', id: 'claude-sonnet' },
      { type: 'agent', id: 'mode:agent:claude-sonnet', modelId: 'claude-sonnet' },
    ])
    expect(
      resolveAvatarModels(
        [
          { type: 'model', id: 'mdl_1' },
          { type: 'model', id: 'claude-sonnet' },
          { type: 'agent', id: 'mode:agent:mdl_1', modelId: 'mdl_1' },
        ],
        resolve
      )
    ).toEqual([
      { type: 'model', id: 'claude-sonnet' },
      { type: 'agent', id: 'mode:agent:claude-sonnet', modelId: 'claude-sonnet' },
    ])
  })
})

describe('conversation avatars with the listed responders', () => {
  const model = (id: string) => ({ type: 'model' as const, id })
  const listed = (...models: string[]) => models.map((m) => ({ model: m }))
  const page = (...models: string[]) => models.map((m) => reply({ model: m }))

  it('shows what the whole history would: the page, topped up with older responders', () => {
    // The branch answered with a, b, c, d, e; the loaded page holds only d and e.
    expect(
      extractConversationAvatars(page('d', 'e'), undefined, listed('b', 'c', 'd', 'e'))
    ).toEqual(['b', 'c', 'd', 'e'].map(model))
  })

  it('keeps a newer responder the server has not listed yet, newest last', () => {
    expect(
      extractConversationAvatars(page('e', 'x'), undefined, listed('b', 'c', 'd', 'e'))
    ).toEqual(['c', 'd', 'e', 'x'].map(model))
  })

  it('a responder the page reloads moves to its newer place', () => {
    expect(extractConversationAvatars(page('a'), undefined, listed('a', 'b'))).toEqual(
      ['b', 'a'].map(model)
    )
  })
})
