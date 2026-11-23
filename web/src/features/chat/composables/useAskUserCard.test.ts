import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { computed, defineComponent, h, nextTick, ref } from 'vue'
import type { AskUserMeta, AskUserPrompt } from '@/features/chat/types'
import { askUserKey, type AskUserTransport } from './askUserQuestion'
import { findAskUserCard, settledAnswers, useAskUserCard } from './useAskUserCard'
import { forgetSettledQuestion, questionRecovery } from '../questionRecoveryStorage'

const prompt: AskUserPrompt = {
  kind: 'mount_machine',
  question: '是否允许本会话使用你的电脑？',
  detail: '',
  header: '使用电脑',
  options: [
    { label: '允许', description: 'a' },
    { label: '拒绝', description: 'b' },
  ],
  default: '拒绝',
}
describe('settledAnswers', () => {
  it('is undefined while pending or unknown', () => {
    expect(settledAnswers(undefined)).toBeUndefined()
    expect(settledAnswers({ status: 'pending' })).toBeUndefined()
  })

  it('shows the answers once answered, nothing until they arrive', () => {
    expect(settledAnswers({ status: 'answered', answers: [{ selected: ['A'] }] })).toEqual([
      { selected: ['A'] },
    ])
    expect(settledAnswers({ status: 'answered' })).toEqual([])
  })

  it('shows the default a timed-out prompt settled on', () => {
    expect(settledAnswers({ status: 'timed_out', prompt })).toEqual([{ selected: ['拒绝'] }])
  })

  it.each(['timed_out', 'cancelled', 'superseded'] as const)(
    'shows nothing picked for a %s model question',
    (status) => {
      expect(settledAnswers({ status })).toEqual([])
    }
  )

  it.each(['cancelled', 'superseded'] as const)(
    'shows nothing picked for a %s prompt',
    (status) => {
      expect(settledAnswers({ status, prompt })).toEqual([])
    }
  )
})

describe('findAskUserCard', () => {
  it('restores an unconfirmed answer after refresh and clears it after acceptance', async () => {
    const answers = [{ selected: ['A'], other: 'keep this answer' }]
    const saved = questionRecovery('restore-conv', 'restore-call')
    saved.write({
      drafts: [{ selected: ['A'], otherChosen: true, other: 'keep this answer' }],
      submitted: answers,
    })
    let accept!: (value: 'accepted') => void
    const transport: AskUserTransport = {
      conversationId: 'restore-conv',
      answer: vi.fn(
        () =>
          new Promise<'accepted'>((resolve) => {
            accept = resolve
          })
      ),
      presence: vi.fn(async () => {}),
    }
    let card!: ReturnType<typeof useAskUserCard>
    const wrapper = mount(
      defineComponent({
        setup() {
          card = useAskUserCard({
            toolCallId: ref('restore-call'),
            askUser: ref({ status: 'pending' }),
          })
          return () => null
        },
      }),
      { global: { provide: { [askUserKey as symbol]: { bind: () => transport } } } }
    )
    expect(transport.answer).toHaveBeenCalledWith('restore-call', answers)
    expect(card.drafts[0]?.other).toBe('keep this answer')
    expect(card.phase.value).toBe('submitting')
    expect(saved.read()?.submitted).toEqual(answers)
    accept('accepted')
    await flushPromises()
    expect(saved.read()).toBeUndefined()
    wrapper.unmount()
  })

  it('keeps a restored answer while unconfirmed and clears it when the server settled first', async () => {
    const answers = [{ selected: ['A'] }]
    const saved = questionRecovery('settled-conv', 'settled-call')
    saved.write({
      drafts: [{ selected: ['A'], otherChosen: false, other: '' }],
      submitted: answers,
    })
    let settle!: (value: 'settled') => void
    const transport: AskUserTransport = {
      conversationId: 'settled-conv',
      answer: vi.fn(() => new Promise<'settled'>((resolve) => (settle = resolve))),
      presence: vi.fn(async () => {}),
    }
    const wrapper = mount(
      defineComponent({
        setup() {
          useAskUserCard({ toolCallId: ref('settled-call'), askUser: ref({ status: 'pending' }) })
          return () => null
        },
      }),
      { global: { provide: { [askUserKey as symbol]: { bind: () => transport } } } }
    )
    await flushPromises()
    expect(saved.read()?.submitted).toEqual(answers)
    // 409: another tab, a timeout or a new message closed it.
    settle('settled')
    await flushPromises()
    expect(saved.read()).toBeUndefined()
    wrapper.unmount()
  })

  // A stream that ends marks an open question cancelled locally; the server has not
  // settled it, so the kept answer stays until the settlement arrives.
  it('keeps the kept draft when its card sees the question close, until the server settles it', async () => {
    const saved = questionRecovery('close-conv', 'close-call')
    saved.write({ drafts: [{ selected: ['A'], otherChosen: false, other: '' }] })
    const askUser = ref<AskUserMeta>({ status: 'pending' })
    const transport: AskUserTransport = {
      conversationId: 'close-conv',
      answer: vi.fn(),
      presence: vi.fn(async () => {}),
    }
    const wrapper = mount(
      defineComponent({
        setup() {
          useAskUserCard({ toolCallId: ref('close-call'), askUser })
          return () => null
        },
      }),
      { global: { provide: { [askUserKey as symbol]: { bind: () => transport } } } }
    )
    expect(saved.read()?.drafts[0]?.selected).toEqual(['A'])
    askUser.value = { status: 'cancelled' }
    await nextTick()
    expect(saved.read()?.drafts[0]?.selected).toEqual(['A'])
    forgetSettledQuestion('close-conv', 'close-call', 'cancelled')
    expect(saved.read()).toBeUndefined()
    wrapper.unmount()
  })

  it('keeps an unfinished answer across remount without submitting it', async () => {
    const transport: AskUserTransport = {
      conversationId: 'draft-conv',
      answer: vi.fn(),
      presence: vi.fn(async () => {}),
    }
    let card!: ReturnType<typeof useAskUserCard>
    const Host = defineComponent({
      setup() {
        card = useAskUserCard({
          toolCallId: ref('draft-call'),
          askUser: ref({ status: 'pending' }),
        })
        return () => null
      },
    })
    const options = { global: { provide: { [askUserKey as symbol]: { bind: () => transport } } } }
    const first = mount(Host, options)
    card.drafts.push({ selected: [], otherChosen: true, other: 'unfinished' })
    first.unmount()
    const second = mount(Host, options)
    expect(card.drafts[0]?.other).toBe('unfinished')
    expect(transport.answer).not.toHaveBeenCalled()
    second.unmount()
  })

  // Every tool call hosts the composable; only one carrying a question is a card.
  it('finds a tool call only while it carries a question', async () => {
    const askUser = ref<AskUserMeta | undefined>()
    const transport: AskUserTransport = {
      conversationId: 'conv-1',
      answer: vi.fn(async () => 'accepted' as const),
      presence: vi.fn(async () => {}),
    }
    const Host = defineComponent({
      setup() {
        useAskUserCard({ toolCallId: computed(() => 'call_1'), askUser })
        return () => h('div')
      },
    })
    const wrapper = mount(Host, {
      global: { provide: { [askUserKey as symbol]: { bind: () => transport } } },
    })
    expect(() => findAskUserCard('conv-1', 'call_1')).toThrow('回放找不到问答卡片：call_1')
    askUser.value = { status: 'pending', expiresAt: Date.now() + 60000, timeoutMs: 60000 }
    await nextTick()
    expect(findAskUserCard('conv-1', 'call_1').answerable()).toBe(true)
    wrapper.unmount()
    expect(() => findAskUserCard('conv-1', 'call_1')).toThrow('回放找不到问答卡片：call_1')
  })

  it('passes explicit approval options only when kind is approval', async () => {
    const transport: AskUserTransport = {
      conversationId: 'kind-conv',
      answer: vi.fn(async () => 'accepted' as const),
      presence: vi.fn(async () => {}),
    }
    const askUser = ref<AskUserMeta>({ status: 'pending', kind: 'approval', prompt })
    let card!: ReturnType<typeof useAskUserCard>
    const wrapper = mount(
      defineComponent({
        setup() {
          card = useAskUserCard({ toolCallId: ref('call_kind'), askUser })
          return () => null
        },
      }),
      { global: { provide: { [askUserKey as symbol]: { bind: () => transport } } } }
    )
    await card.submit([{ selected: ['允许'] }])
    expect(transport.answer).toHaveBeenLastCalledWith('call_kind', [{ selected: ['允许'] }], {
      kind: 'approval',
      prompt,
    })

    // Settle before switching to a plain question so phase resets from awaiting to idle.
    askUser.value = { status: 'answered', kind: 'approval', prompt }
    await nextTick()
    askUser.value = { status: 'pending', kind: 'question', prompt }
    await nextTick()
    await card.submit([{ selected: ['允许'] }])
    expect(transport.answer).toHaveBeenLastCalledWith('call_kind', [{ selected: ['允许'] }])
    wrapper.unmount()
  })
})
