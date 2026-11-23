import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import { mount } from '@vue/test-utils'

const api = vi.hoisted(() => ({
  answerQuestion: vi.fn(async () => 'accepted' as const),
  reportQuestionPresence: vi.fn(async () => {}),
}))
vi.mock('../api/chatApi', () => api)

import {
  askUserClientId,
  bindAskUserTransport,
  injectAskUserQuestion,
  provideAskUserQuestion,
  type AskUserContext,
} from './askUserQuestion'

// Mounts a provider for `conversationId` and returns what a card would inject.
const provideFor = (conversationId: ReturnType<typeof ref<string | null>>) => {
  let ctx: AskUserContext | undefined
  const Child = defineComponent({
    setup() {
      ctx = injectAskUserQuestion()
      return () => null
    },
  })
  mount(
    defineComponent({
      setup() {
        provideAskUserQuestion(conversationId)
        return () => h(Child)
      },
    })
  )
  return ctx
}

describe('AskUserQuestion transport', () => {
  beforeEach(() => {
    api.answerQuestion.mockClear()
    api.reportQuestionPresence.mockClear()
  })

  it('keeps a card on the conversation it was bound in after the view switches', async () => {
    const conversationId = ref<string | null>('tree_a')
    const ctx = provideFor(conversationId)
    const transport = ctx?.bind()
    conversationId.value = 'tree_b'
    expect(transport?.conversationId).toBe('tree_a')
    await transport?.presence('q_1', { watching: true, engaged: false })
    await transport?.answer('q_1', [{ selected: ['A'] }])
    expect(api.reportQuestionPresence).toHaveBeenCalledWith('q_1', expect.anything())
    expect(api.answerQuestion).toHaveBeenCalledWith('q_1', [{ selected: ['A'] }], undefined)
    // A card set up after the switch binds to the new conversation.
    const next = ctx?.bind()
    expect(next?.conversationId).toBe('tree_b')
    await next?.presence('q_2', { watching: false, engaged: false })
    expect(api.reportQuestionPresence).toHaveBeenLastCalledWith('q_2', expect.anything())
  })

  it('binds nothing without a conversation', () => {
    expect(provideFor(ref<string | null>(null))?.bind()).toBeUndefined()
  })

  it('injects nothing outside a provider', () => {
    let ctx: AskUserContext | undefined = {} as AskUserContext
    mount(
      defineComponent({
        setup() {
          ctx = injectAskUserQuestion()
          return () => null
        },
      })
    )
    expect(ctx).toBeUndefined()
  })

  it('reports answer results unchanged', async () => {
    api.answerQuestion.mockResolvedValueOnce('settled' as never)
    await expect(bindAskUserTransport('t').answer('c', [])).resolves.toBe('settled')
  })

  it('sends the tab client id and a strictly increasing seq on every report', async () => {
    const a = bindAskUserTransport('t1')
    const b = bindAskUserTransport('t2')
    await a.presence('c1', { watching: true, engaged: false })
    await b.presence('c2', { watching: false, engaged: true })
    await a.presence('c1', { watching: false, engaged: false })
    const bodies = api.reportQuestionPresence.mock.calls.map(
      (call) => (call as unknown[])[1] as { client: string; seq: number }
    )
    expect(bodies.map((body) => body.client)).toEqual([
      askUserClientId,
      askUserClientId,
      askUserClientId,
    ])
    expect(askUserClientId).toBeTruthy()
    const seqs = bodies.map((body) => body.seq)
    expect(seqs.every((seq) => Number.isInteger(seq) && seq > 0)).toBe(true)
    expect(seqs[1]! > seqs[0]! && seqs[2]! > seqs[1]!).toBe(true)
    expect(bodies[1]).toMatchObject({ watching: false, engaged: true })
  })
})
