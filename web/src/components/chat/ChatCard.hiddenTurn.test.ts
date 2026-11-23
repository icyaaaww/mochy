import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import type { Message } from '@/features/chat/types'
import { mapSessionMessages } from '@/features/chat/mappers/sessionMappers'
import { nativeRow } from '@/features/chat/__tests__/nativeRowFixture'
import { FLOW_EASING, MOTION } from '@/shared/motion/tokens'
import { chooseFromMessageMenu, rowsOffering } from '@/test/messageMenu'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const user = (id: string, extra: Partial<Message> = {}): Message => ({
  id,
  conversationId: 'c',
  role: 'user',
  content: id,
  timestamp: 1,
  status: 'sent',
  ...extra,
})

// The replies a retry from some bubble's menu would regenerate, each once.
const retryTargets = async (wrapper: ReturnType<typeof mount>) => {
  const before = wrapper.emitted('regenerate')?.length ?? 0
  for (const id of await rowsOffering(wrapper, 'retry'))
    await chooseFromMessageMenu(wrapper, id, 'retry')
  const emitted = (wrapper.emitted('regenerate') ?? []).slice(before) as [{ messageId: string }][]
  return [...new Set(emitted.map(([{ messageId }]) => messageId))]
}

describe('hidden user-role turns', () => {
  const reply = (id: string) => user(id, { role: 'assistant', model: 'test-model' })
  const notice = (continuesRun = true) =>
    user('notice', { hidden: true, notice: true, continuesRun })
  const setup = (messages: Message[], isRunning: boolean) =>
    mount(ChatCard, {
      props: { messages, isRunning },
      global: {
        plugins: [createPinia()],
        stubs: { ChatInput: true, ModelAvatar: true, MdPreview: true },
      },
    })

  it('keeps an active reply open while a notice and subsequent output arrive', async () => {
    const messages = [user('typed'), reply('before')]
    const wrapper = setup(messages, true)
    await wrapper.setProps({ messages: [...messages, notice()] })
    expect(await retryTargets(wrapper)).toEqual([])
    await wrapper.setProps({ messages: [...messages, notice(), reply('after')] })
    expect(wrapper.findAll('[data-testid="message-sender"]')).toHaveLength(1)
    expect(await retryTargets(wrapper)).toEqual([])
    await wrapper.setProps({ isRunning: false })
    expect(wrapper.findAll('[data-testid="message-sender"]')).toHaveLength(1)
    // The reply goes on past the notice: retrying any of it retries the whole reply.
    expect(await rowsOffering(wrapper, 'retry')).toEqual(['before', 'after'])
    expect(await retryTargets(wrapper)).toEqual(['after'])
    wrapper.unmount()
  })

  it('restores the same reply grouping from saved notices', async () => {
    const messages = mapSessionMessages(
      [
        nativeRow({ no: 1, role: 'assistant', text: 'before', origin: { model: 'test-model' } }),
        nativeRow({
          no: 2,
          role: 'user',
          text: '<system-reminder>done</system-reminder>',
          continues_run: true,
          display: { system_reminder: true },
        }),
        nativeRow({ no: 3, role: 'assistant', text: 'after', origin: { model: 'test-model' } }),
      ],
      'c'
    )
    const wrapper = setup(messages, false)
    expect(wrapper.findAll('[data-testid="message-sender"]')).toHaveLength(1)
    expect(await retryTargets(wrapper)).toHaveLength(1)
    wrapper.unmount()
  })

  it('keeps a new title and the earlier retry when a notice starts a new run', async () => {
    const wrapper = setup([reply('before'), notice(false), reply('after')], true)
    expect(wrapper.findAll('[data-testid="message-sender"]')).toHaveLength(2)
    expect(await retryTargets(wrapper)).toEqual(['before'])
    wrapper.unmount()
  })

  it('still starts a new reply after actual user input', async () => {
    const wrapper = setup([reply('before'), notice(), user('follow-up'), reply('after')], false)
    expect(wrapper.findAll('[data-testid="message-sender"]')).toHaveLength(2)
    expect(await retryTargets(wrapper)).toEqual(['before', 'after'])
    wrapper.unmount()
  })

  it('offers edit only on turns the user typed, not on notices', async () => {
    const wrapper = mount(ChatCard, {
      props: {
        messages: [user('typed'), user('notice', { hidden: true, notice: true })],
        isStreaming: false,
      },
      global: {
        plugins: [createPinia()],
        stubs: { ChatInput: true, ModelAvatar: true, MdPreview: true },
      },
    })
    expect(await rowsOffering(wrapper, 'edit')).toEqual(['typed'])
    expect(wrapper.text()).toContain('后台任务通知')
    wrapper.unmount()
  })
})

describe('queued turn handoff', () => {
  it('moves a delivered turn up from its queued placeholder instead of entering fresh', async () => {
    const pinia = createPinia()
    const wrapper = mount(ChatCard, {
      attachTo: document.body,
      props: { messages: [user('first')], isStreaming: true, conversationId: 'handoff' },
      global: { plugins: [pinia], stubs: { ChatInput: true, ModelAvatar: true, MdPreview: true } },
    })
    await wrapper.setProps({ messages: [user('first'), user('second')] })
    const { useChatStore } = await import('@/features/chat/stores/chatStore')
    const store = useChatStore(pinia)
    store.addQueuedInput('handoff', {
      localId: 'q',
      text: 'also B',
      status: 'queued',
      inboxId: 9,
      deliver: 'next_call',
    })
    await wrapper.vm.$nextTick()
    const placeholder = wrapper.get('[data-queued-inbox-id="9"]').element as HTMLElement
    // The move starts from where the placeholder's bubble was painted, not its row
    // (which starts higher, above the bubble's padding).
    vi.spyOn(placeholder, 'getBoundingClientRect').mockReturnValue(
      DOMRect.fromRect({ x: 0, y: 296, width: 100, height: 74 })
    )
    vi.spyOn(
      placeholder.querySelector('.queued-turn-bubble')!,
      'getBoundingClientRect'
    ).mockReturnValue(DOMRect.fromRect({ x: 0, y: 300, width: 100, height: 40 }))
    const calls: Array<{
      target: HTMLElement
      frames: Keyframe[]
      options: KeyframeAnimationOptions
    }> = []
    HTMLElement.prototype.animate = function (
      this: HTMLElement,
      frames: Keyframe[],
      options: KeyframeAnimationOptions
    ) {
      calls.push({ target: this, frames, options })
      return { cancel() {}, finished: new Promise(() => {}) }
    } as unknown as HTMLElement['animate']

    store.takeQueuedByInboxId('handoff', 9)
    await wrapper.setProps({
      messages: [user('first'), user('second'), user('delivered', { inboxId: 9 })],
    })

    const row = wrapper.get('[data-inbox-id="9"]')
    // The row still opens like any new turn; only the bubble's pop becomes a move.
    expect(row.attributes('data-flow-enter')).toBe('true')
    expect(row.find('.user-bubble-animate').exists()).toBe(false)
    // The placeholder's space closes, empty, on the layout spring as the row opens:
    // nothing below the conversation drops out in one frame.
    expect(placeholder.isConnected).toBe(true)
    expect(placeholder.style.visibility).toBe('hidden')
    const closing = calls.find((call) => call.target === placeholder)
    expect(closing?.frames.at(-1)).toMatchObject({ height: '0px' })
    expect(closing?.options).toMatchObject({
      duration: MOTION.layout.duration,
      easing: FLOW_EASING.layout,
    })
    const moves = calls.filter(({ frames }) =>
      String(frames[0]?.transform).startsWith('translate(')
    )
    expect(moves).toHaveLength(1)
    expect(moves[0]!.target).toBe(row.element)
    expect(moves[0]!.frames[0]!.transform).toContain('300px')
    // It lands on the bubble entrance's spring: same length and curve as its pop.
    expect(moves[0]!.options).toMatchObject({
      duration: MOTION.pop.duration,
      easing: FLOW_EASING.pop,
    })
    expect(moves[0]!.frames.at(-1)!.transform).toBe('none')
    wrapper.unmount()
    delete (HTMLElement.prototype as Partial<HTMLElement>).animate
  })
})

describe('queued turn withdrawal', () => {
  it('drops a withdrawn bubble toward the composer and closes the section with it', async () => {
    const pinia = createPinia()
    const wrapper = mount(ChatCard, {
      attachTo: document.body,
      props: { messages: [user('first')], isStreaming: true, conversationId: 'withdraw' },
      // Leave hooks only run under the real TransitionGroup.
      global: {
        plugins: [pinia],
        stubs: {
          ModelAvatar: true,
          MdPreview: true,
          transition: false,
          'transition-group': false,
        },
      },
    })
    const { useChatStore } = await import('@/features/chat/stores/chatStore')
    const store = useChatStore(pinia)
    store.addQueuedInput('withdraw', {
      localId: 'q',
      text: 'oops',
      status: 'queued',
      inboxId: 4,
      deliver: 'next_call',
    })
    await wrapper.vm.$nextTick()
    const finishers: Array<() => void> = []
    const animate = vi.fn(() => ({
      cancel() {},
      finished: new Promise<void>((resolve) => finishers.push(resolve)),
    }))
    HTMLElement.prototype.animate = animate as unknown as HTMLElement['animate']

    store.removeQueuedInput('withdraw', 'q')
    await wrapper.vm.$nextTick()

    const ghost = [...document.body.children].find(
      (el) => el.classList.contains('queued-turn-bubble') && el.getAttribute('aria-hidden')
    ) as HTMLElement | undefined
    expect(ghost?.style.position).toBe('fixed')
    expect(wrapper.get('[aria-label="排队消息"]').isVisible()).toBe(true)
    // The clone's flight and its fade; the row and the tint close together (the
    // dashed header closes on the layout spring, frame by frame, not an animation).
    expect(finishers).toHaveLength(4)
    finishers.forEach((finish) => finish())
    await new Promise((resolve) => setTimeout(resolve, 0))
    await wrapper.vm.$nextTick()
    expect(ghost?.isConnected).toBe(false)
    expect(wrapper.find('[aria-label="排队消息"]').isVisible()).toBe(false)
    wrapper.unmount()
    delete (HTMLElement.prototype as Partial<HTMLElement>).animate
  })
})
