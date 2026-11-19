import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { computed, defineComponent, h, toRef, type PropType } from 'vue'
import { useAskUserCard } from '@/features/chat/composables/useAskUserCard'
import ToolCallAskUserView from './ToolCallAskUserView.vue'
import ToolCallBubble from './ToolCallBubble.vue'
import {
  ASK_USER_HEARTBEAT_MS,
  ASK_USER_IDLE_MS,
} from '@/features/chat/composables/useAskUserPresence'
import { askUserKey, type AskUserTransport } from '@/features/chat/composables/askUserQuestion'
import type { AskUserMeta, AskUserPendingMeta } from '@/features/chat/types'
import type { FriendlyAskUserView } from './toolCallFriendly'

const single: FriendlyAskUserView = {
  kind: 'ask-user',
  displayName: '提问',
  questions: [
    {
      question: 'Which DB?',
      header: 'DB',
      multiSelect: false,
      options: [
        { label: 'Postgres', description: 'relational', preview: 'CREATE TABLE pg ()' },
        { label: 'MySQL', description: 'also relational' },
      ],
    },
  ],
}

const multi: FriendlyAskUserView = {
  ...single,
  questions: [
    single.questions[0]!,
    {
      question: 'Features?',
      header: 'Features',
      multiSelect: true,
      options: [
        { label: 'Auth', description: '' },
        { label: 'Billing', description: '' },
      ],
    },
  ],
}

const pending = (ms = 30000): AskUserPendingMeta => ({
  status: 'pending',
  expiresAt: Date.now() + ms,
  timeoutMs: 30000,
})

// jsdom reports a visible page; focus is stubbed per test.
let focused = true
const setFocus = (value: boolean) => {
  focused = value
  window.dispatchEvent(new Event(value ? 'focus' : 'blur'))
}
const setHidden = (hidden: boolean) => {
  Object.defineProperty(document, 'visibilityState', {
    configurable: true,
    get: () => (hidden ? 'hidden' : 'visible'),
  })
  document.dispatchEvent(new Event('visibilitychange'))
}

// The view renders a card its tool call owns; host one the same way.
const CardHost = defineComponent({
  props: {
    view: { type: Object as PropType<FriendlyAskUserView>, required: true },
    askUser: { type: Object as PropType<AskUserMeta>, default: undefined },
  },
  setup(props) {
    const card = useAskUserCard({
      toolCallId: computed(() => 'call_1'),
      askUser: toRef(props, 'askUser'),
    })
    return () => h(ToolCallAskUserView, { view: props.view, card })
  },
})

function setup(
  view: FriendlyAskUserView,
  askUser: AskUserMeta | undefined,
  context: Partial<AskUserTransport> | null = {}
) {
  const ctx: AskUserTransport = {
    conversationId: 'conv-1',
    answer: vi.fn(async () => 'accepted' as const),
    presence: vi.fn(async () => {}),
    ...context,
  }
  const wrapper = mount(CardHost, {
    props: { view, askUser },
    global: {
      // Render enter/leave synchronously; the motion itself is CSS only.
      stubs: { transition: true },
      provide: context === null ? {} : { [askUserKey as symbol]: { bind: () => ctx } },
    },
    attachTo: document.body,
  })
  return { wrapper, ctx }
}

const option = (wrapper: Pick<VueWrapper, 'findAll'>, q: number, label: string) =>
  wrapper
    .findAll('fieldset')
    [q]!.findAll('input')
    .find((i) => i.element.value === label)!

const seconds = (wrapper: ReturnType<typeof setup>['wrapper']) =>
  wrapper.get('[data-testid="ask-user-seconds"]').text()

const reports = (ctx: AskUserTransport) =>
  vi.mocked(ctx.presence).mock.calls.map(([id, p]) => ({ id, ...p }))

describe('ToolCallAskUserView', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-10-03T00:00:00Z'))
    focused = true
    vi.spyOn(document, 'hasFocus').mockImplementation(() => focused)
    setHidden(false)
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    document.body.innerHTML = ''
  })

  describe('answering', () => {
    it('only selects on click; the submit button sends a single question', async () => {
      const { wrapper, ctx } = setup(single, pending())
      const submit = wrapper.get('.ask-user-submit')
      expect(submit.attributes('disabled')).toBeDefined()
      await option(wrapper, 0, 'Postgres').setValue()
      await option(wrapper, 0, 'MySQL').setValue()
      await flushPromises()
      expect(ctx.answer).not.toHaveBeenCalled()
      expect(wrapper.get('.ask-user-option.is-selected').text()).toContain('MySQL')
      await submit.trigger('click')
      await flushPromises()
      expect(ctx.answer).toHaveBeenCalledWith('call_1', [{ selected: ['MySQL'] }])
      expect(wrapper.find('.ask-user-submit').exists()).toBe(false)
      expect(wrapper.get('[data-testid="ask-user-status"]').text()).toBe('正在提交…')
      expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
    })

    it('always offers "其他" as a visible text field, on single and multi-select questions', () => {
      const { wrapper } = setup(multi, pending())
      for (const fieldset of wrapper.findAll('fieldset')) {
        const other = fieldset.findAll('input').find((i) => i.element.value === '__other__')
        const field = other?.element.closest('label')?.querySelector('input[type="text"]')
        expect(field?.getAttribute('placeholder')).toContain('其他')
        // The field replaces the visible "其他" text, so the mark carries the name.
        expect(other?.attributes('aria-label')).toBe('其他')
      }
    })

    it('submits on Enter', async () => {
      const { wrapper, ctx } = setup(single, pending())
      await option(wrapper, 0, 'Postgres').trigger('keydown', { key: 'Enter' })
      await flushPromises()
      expect(ctx.answer).toHaveBeenCalledWith('call_1', [{ selected: ['Postgres'] }])
    })

    it('moves focus to the status line announcing the result, without scrolling', async () => {
      const focus = vi.spyOn(HTMLElement.prototype, 'focus')
      const { wrapper } = setup(single, pending())
      await option(wrapper, 0, 'MySQL').setValue()
      await wrapper.get('.ask-user-submit').trigger('click')
      await flushPromises()
      const status = wrapper.get('[data-testid="ask-user-status"]')
      expect(status.attributes('role')).toBe('status')
      expect(document.activeElement).toBe(status.element)
      expect(focus).toHaveBeenLastCalledWith({ preventScroll: true })
    })

    it('marks no option as a default', () => {
      const { wrapper } = setup(multi, pending())
      expect(wrapper.text()).not.toContain('默认')
    })

    it('requires every question answered before a multi-question submit', async () => {
      const { wrapper, ctx } = setup(multi, pending())
      const submit = wrapper.get('.ask-user-submit')
      expect(submit.attributes('disabled')).toBeDefined()
      await option(wrapper, 0, 'Postgres').setValue()
      expect(ctx.answer).not.toHaveBeenCalled()
      expect(submit.attributes('disabled')).toBeDefined()
      await option(wrapper, 1, 'Auth').trigger('change')
      await option(wrapper, 1, 'Billing').trigger('change')
      await option(wrapper, 1, 'Auth').trigger('change')
      expect(submit.attributes('disabled')).toBeUndefined()
      await submit.trigger('click')
      await flushPromises()
      expect(ctx.answer).toHaveBeenCalledWith('call_1', [
        { selected: ['Postgres'] },
        { selected: ['Billing'] },
      ])
    })

    it('does not submit an incomplete multi-question card on Enter', async () => {
      const { wrapper, ctx } = setup(multi, pending())
      await option(wrapper, 0, 'Postgres').trigger('keydown', { key: 'Enter' })
      await flushPromises()
      expect(ctx.answer).not.toHaveBeenCalled()
      expect(wrapper.get('.ask-user-option.is-selected').text()).toContain('Postgres')
    })

    it('submits free text through "其他" and requires it to be non-empty', async () => {
      const { wrapper, ctx } = setup(single, pending())
      await option(wrapper, 0, '__other__').setValue()
      expect(ctx.answer).not.toHaveBeenCalled()
      const input = wrapper.get('.ask-user-input')
      expect(wrapper.get('.ask-user-submit').attributes('disabled')).toBeDefined()
      await input.trigger('keydown', { key: 'Enter' })
      expect(ctx.answer).not.toHaveBeenCalled()
      await input.setValue('  SQLite  ')
      await input.trigger('keydown', { key: 'Enter' })
      await flushPromises()
      expect(ctx.answer).toHaveBeenCalledWith('call_1', [{ selected: [], other: 'SQLite' }])
    })

    it('picks "其他" on typing, replacing a single-select pick', async () => {
      const { wrapper, ctx } = setup(single, pending())
      await option(wrapper, 0, 'MySQL').setValue()
      await wrapper.get('.ask-user-input').setValue('SQLite')
      expect((option(wrapper, 0, '__other__').element as HTMLInputElement).checked).toBe(true)
      expect((option(wrapper, 0, 'MySQL').element as HTMLInputElement).checked).toBe(false)
      await wrapper.get('.ask-user-submit').trigger('click')
      await flushPromises()
      expect(ctx.answer).toHaveBeenCalledWith('call_1', [{ selected: [], other: 'SQLite' }])
    })

    it('stays silent when the question was already settled and waits for the result', async () => {
      const { wrapper } = setup(single, pending(), {
        answer: vi.fn(async () => 'settled' as const),
      })
      await option(wrapper, 0, 'MySQL').setValue()
      await wrapper.get('.ask-user-submit').trigger('click')
      await flushPromises()
      expect(wrapper.find('[role="alert"]').exists()).toBe(false)
      expect(wrapper.get('[data-testid="ask-user-status"]').text()).toBe('正在提交…')
    })

    it('shows a retryable error and keeps the selection for the next submit', async () => {
      const answer = vi
        .fn<AskUserTransport['answer']>()
        .mockRejectedValueOnce(new Error('network'))
        .mockResolvedValueOnce('accepted')
      const { wrapper } = setup(single, pending(), { answer })
      await option(wrapper, 0, 'MySQL').setValue()
      await wrapper.get('.ask-user-submit').trigger('click')
      await flushPromises()
      expect(wrapper.get('[role="alert"]').text()).toBe('提交失败，请重试')
      expect(wrapper.get('fieldset').attributes('disabled')).toBeUndefined()
      expect(wrapper.get('.ask-user-option.is-selected').text()).toContain('MySQL')
      await wrapper.get('.ask-user-submit').trigger('click')
      await flushPromises()
      expect(answer).toHaveBeenCalledTimes(2)
      expect(answer).toHaveBeenLastCalledWith('call_1', [{ selected: ['MySQL'] }])
      expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    })

    it('ignores clicks while a submission is in flight', async () => {
      let resolve: (v: 'accepted') => void = () => {}
      const answer = vi.fn(() => new Promise<'accepted'>((r) => (resolve = r)))
      const { wrapper } = setup(single, pending(), { answer })
      const submit = wrapper.get('.ask-user-submit')
      await option(wrapper, 0, 'MySQL').setValue()
      await submit.trigger('click')
      await option(wrapper, 0, 'Postgres').setValue()
      await submit.trigger('click')
      expect(answer).toHaveBeenCalledTimes(1)
      expect(answer).toHaveBeenCalledWith('call_1', [{ selected: ['MySQL'] }])
      resolve('accepted')
      await flushPromises()
    })
  })

  describe('presence', () => {
    it('reports watching on mount and renews the lease while watched', async () => {
      const { ctx } = setup(single, pending())
      expect(reports(ctx)).toEqual([{ id: 'call_1', watching: true, engaged: false }])
      vi.advanceTimersByTime(ASK_USER_HEARTBEAT_MS)
      expect(ctx.presence).toHaveBeenCalledTimes(2)
    })

    it('reports away when the page is hidden or loses focus, and back on return', async () => {
      const { ctx } = setup(single, pending())
      setHidden(true)
      expect(reports(ctx).at(-1)).toMatchObject({ watching: false })
      // No lease renewals while away.
      const before = vi.mocked(ctx.presence).mock.calls.length
      vi.advanceTimersByTime(3 * ASK_USER_HEARTBEAT_MS)
      expect(ctx.presence).toHaveBeenCalledTimes(before)
      setHidden(false)
      expect(reports(ctx).at(-1)).toMatchObject({ watching: true })
      setFocus(false)
      expect(reports(ctx).at(-1)).toMatchObject({ watching: false })
      setFocus(true)
      expect(reports(ctx).at(-1)).toMatchObject({ watching: true })
    })

    it('treats a visible but untouched page as away after the idle window', async () => {
      const { ctx } = setup(single, pending())
      vi.advanceTimersByTime(ASK_USER_IDLE_MS - 1000)
      expect(reports(ctx).at(-1)).toMatchObject({ watching: true })
      window.dispatchEvent(new Event('pointermove'))
      vi.advanceTimersByTime(ASK_USER_IDLE_MS - 1000)
      expect(reports(ctx).at(-1)).toMatchObject({ watching: true })
      vi.advanceTimersByTime(1000)
      expect(reports(ctx).at(-1)).toMatchObject({ watching: false })
      window.dispatchEvent(new Event('keydown'))
      expect(reports(ctx).at(-1)).toMatchObject({ watching: true })
    })

    it('reports engagement on the first action, once', async () => {
      const { wrapper, ctx } = setup(multi, pending())
      await option(wrapper, 1, 'Auth').trigger('change')
      await option(wrapper, 0, 'MySQL').setValue()
      expect(reports(ctx)).toEqual([
        { id: 'call_1', watching: true, engaged: false },
        { id: 'call_1', watching: true, engaged: true },
      ])
    })

    it('stops reporting once the question settles and says away on unmount', async () => {
      const { wrapper, ctx } = setup(single, pending())
      wrapper.unmount()
      expect(reports(ctx).at(-1)).toMatchObject({ watching: false })
      const settledCase = setup(single, pending())
      await settledCase.wrapper.setProps({ askUser: { status: 'timed_out' } })
      const calls = vi.mocked(settledCase.ctx.presence).mock.calls.length
      vi.advanceTimersByTime(3 * ASK_USER_HEARTBEAT_MS)
      setHidden(true)
      expect(settledCase.ctx.presence).toHaveBeenCalledTimes(calls)
    })
  })

  describe('countdown', () => {
    const awayPending = (ms = 30000): AskUserPendingMeta => pending(ms)

    it('hides the countdown while this tab is watching', () => {
      const { wrapper } = setup(single, awayPending())
      expect(wrapper.find('.ask-user-countdown').exists()).toBe(false)
    })

    it('shows the server countdown while nobody watches', async () => {
      const { wrapper } = setup(single, awayPending())
      setHidden(true)
      await flushPromises()
      expect(seconds(wrapper)).toBe('30s')
      expect(wrapper.get('.ask-user-countdown').text()).toContain('无人查看')
      vi.advanceTimersByTime(10_000)
      await flushPromises()
      expect(seconds(wrapper)).toBe('20s')
    })

    it('keeps the countdown when the watching report fails to reach the server', async () => {
      const { wrapper } = setup(single, awayPending(), {
        presence: vi.fn(async () => Promise.reject(new Error('offline'))),
      })
      await flushPromises()
      expect(seconds(wrapper)).toBe('30s')
    })

    it('hides the countdown once the server says nobody is counting', async () => {
      const { wrapper } = setup(single, awayPending())
      setHidden(true)
      await flushPromises()
      await wrapper.setProps({ askUser: { status: 'pending' } })
      expect(wrapper.find('.ask-user-countdown').exists()).toBe(false)
    })

    it('never shows a countdown after the user has started answering', async () => {
      const { wrapper } = setup(multi, awayPending())
      await option(wrapper, 1, 'Auth').trigger('change')
      setHidden(true)
      await flushPromises()
      expect(wrapper.find('.ask-user-countdown').exists()).toBe(false)
      const engagedCase = setup(multi, { ...awayPending(), engaged: true })
      setHidden(true)
      await flushPromises()
      expect(engagedCase.wrapper.find('.ask-user-countdown').exists()).toBe(false)
    })

    it('warns in the final ten seconds and announces only then', async () => {
      const { wrapper } = setup(single, awayPending())
      setHidden(true)
      await flushPromises()
      const live = wrapper.get('[aria-live="polite"]')
      expect(live.text()).toBe('')
      expect(wrapper.get('.ask-user-countdown').classes()).not.toContain('is-warning')
      vi.advanceTimersByTime(20_000)
      await flushPromises()
      expect(wrapper.get('.ask-user-countdown').classes()).toContain('is-warning')
      expect(live.text()).toContain('10 秒内无人查看')
      vi.advanceTimersByTime(10_000)
      await flushPromises()
      expect(live.text()).toBe('无人作答，问题已跳过')
    })

    it('never answers at zero and waits for the server', async () => {
      const { wrapper, ctx } = setup(single, awayPending(1000))
      setHidden(true)
      vi.advanceTimersByTime(1500)
      await flushPromises()
      expect(ctx.answer).not.toHaveBeenCalled()
      expect(wrapper.find('.ask-user-countdown').exists()).toBe(false)
      expect(wrapper.get('[data-testid="ask-user-status"]').text()).toBe('无人作答，正在跳过…')
      expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
    })
  })

  describe('settled', () => {
    it('renders the answered state read-only with the chosen option', () => {
      const { wrapper, ctx } = setup(single, {
        status: 'answered',
        answers: [{ selected: ['MySQL'] }],
      })
      expect(wrapper.get('[data-testid="ask-user-status"]').text()).toBe('已回答')
      expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
      const selected = wrapper.findAll('.ask-user-option.is-selected')
      expect(selected.map((o) => o.get('.ask-user-label').text())).toEqual(['MySQL'])
      expect(wrapper.find('.ask-user-countdown').exists()).toBe(false)
      expect(ctx.answer).not.toHaveBeenCalled()
      expect(ctx.presence).not.toHaveBeenCalled()
    })

    it('shows a timed-out question with nothing picked, even over a local draft', async () => {
      const { wrapper } = setup(multi, pending())
      await option(wrapper, 0, 'MySQL').setValue()
      await wrapper.setProps({ askUser: { status: 'timed_out' } })
      expect(wrapper.get('[data-testid="ask-user-status"]').text()).toBe(
        '无人作答，模型已自行判断继续'
      )
      expect(wrapper.findAll('.ask-user-option.is-selected')).toHaveLength(0)
      expect(wrapper.find('.ask-user-preview').exists()).toBe(false)
    })

    it('shows a settled "其他" answer text', () => {
      const { wrapper } = setup(single, {
        status: 'answered',
        answers: [{ selected: [], other: 'SQLite' }],
      })
      expect(wrapper.get('.ask-user-option.is-selected').text()).toContain('SQLite')
    })

    it('greys out a cancelled question', () => {
      const { wrapper, ctx } = setup(single, { status: 'cancelled' })
      expect(wrapper.get('[data-testid="ask-user"]').classes()).toContain('ask-user--closed')
      expect(wrapper.get('[data-testid="ask-user-status"]').text()).toBe('已取消')
      expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
      expect(ctx.presence).not.toHaveBeenCalled()
    })

    it('closes a question superseded by a new message, with its own text', async () => {
      const { wrapper, ctx } = setup(single, pending())
      await option(wrapper, 0, '__other__').setValue()
      await wrapper.setProps({ askUser: { status: 'superseded' } })
      expect(wrapper.get('[data-testid="ask-user"]').classes()).toContain('ask-user--closed')
      expect(wrapper.get('[data-testid="ask-user-status"]').text()).toBe(
        '你发送了新消息，此问题已关闭'
      )
      expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
      expect(wrapper.findAll('.ask-user-option.is-selected')).toHaveLength(0)
      expect(wrapper.find('.ask-user-input').exists()).toBe(false)
      const calls = vi.mocked(ctx.presence).mock.calls.length
      vi.advanceTimersByTime(3 * ASK_USER_HEARTBEAT_MS)
      expect(ctx.presence).toHaveBeenCalledTimes(calls)
    })

    it('ignores clicks on a closed question', async () => {
      const { wrapper, ctx } = setup(single, { status: 'superseded' })
      await option(wrapper, 0, 'MySQL').trigger('click')
      await flushPromises()
      expect(ctx.answer).not.toHaveBeenCalled()
    })

    it('stays read-only without an answering context', () => {
      const { wrapper } = setup(single, pending(), null)
      expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
    })
  })

  it('previews the selected single-select option', async () => {
    const { wrapper } = setup(multi, pending())
    expect(wrapper.find('.ask-user-preview').exists()).toBe(false)
    await option(wrapper, 0, 'Postgres').setValue()
    expect(wrapper.get('.ask-user-preview').text()).toBe('CREATE TABLE pg ()')
  })

  it('exposes options as labelled native radios and checkboxes for keyboard use', () => {
    const { wrapper } = setup(multi, pending())
    const [first, second] = wrapper.findAll('fieldset')
    expect(first!.findAll('input[type="radio"]')).toHaveLength(3)
    expect(second!.findAll('input[type="checkbox"]')).toHaveLength(3)
    const names = new Set(first!.findAll('input[type="radio"]').map((i) => i.attributes('name')))
    expect(names.size).toBe(1)
    expect(first!.get('legend').text()).toContain('Which DB?')
    for (const input of wrapper.findAll('input[type="radio"], input[type="checkbox"]')) {
      expect(input.element.closest('label')).not.toBeNull()
    }
  })
  it('keeps AskUserQuestion wording when there is no prompt', () => {
    const { wrapper } = setup(single, { status: 'timed_out' })
    expect(wrapper.get('[data-testid="ask-user-status"]').text()).toBe(
      '无人作答，模型已自行判断继续'
    )
  })
})

describe('ToolCallBubble with AskUserQuestion', () => {
  const toolCall = (askUser?: AskUserMeta) => ({
    id: 'call_1',
    name: 'AskUserQuestion',
    args: { questions: single.questions },
    status: 'running' as const,
    ...(askUser ? { meta: { askUser } } : {}),
  })

  it('forces the card open while pending and hides the toggle', () => {
    vi.useFakeTimers()
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: toolCall(pending()), autoDetails: 'collapsed' },
      global: {
        plugins: [createPinia()],
        provide: {
          [askUserKey as symbol]: {
            bind: () => ({ answer: vi.fn(), presence: vi.fn(async () => {}) }),
          },
        },
      },
    })
    expect(wrapper.text()).toContain('提问')
    expect(wrapper.find('[data-testid="ask-user"]').isVisible()).toBe(true)
    expect(wrapper.find('[aria-controls]').exists()).toBe(false)
    vi.useRealTimers()
  })

  it('waits on the user while pending, then keeps the settled card open with the toggle back', async () => {
    vi.useFakeTimers()
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: toolCall(pending()), autoDetails: 'collapsed' },
      global: {
        plugins: [createPinia()],
        provide: {
          [askUserKey as symbol]: {
            bind: () => ({ answer: vi.fn(), presence: vi.fn(async () => {}) }),
          },
        },
      },
    })
    const header = () => wrapper.get('.tool-header')
    expect(header().attributes('data-status')).toBe('waiting')
    expect(header().get('.tool-status-tick').attributes('aria-label')).toBe('等待你回应')
    await wrapper.setProps({
      toolCall: {
        ...toolCall({ status: 'answered', answers: [{ selected: ['MySQL'] }] }),
        status: 'done',
        result: 'User has answered',
      },
    })
    expect(header().attributes('data-status')).toBe('done')
    const toggle = wrapper.get('[aria-controls]')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(wrapper.find('[data-testid="ask-user"]').isVisible()).toBe(true)
    vi.useRealTimers()
  })
  it('keeps reporting presence across a raw-view toggle', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    const presence = vi.fn(async () => {})
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: toolCall(pending()) },
      global: {
        plugins: [createPinia()],
        provide: { [askUserKey as symbol]: { bind: () => ({ answer: vi.fn(), presence }) } },
      },
    })
    await flushPromises()
    expect(presence).toHaveBeenCalledWith('call_1', { watching: true, engaged: false })
    const raw = wrapper.get('[aria-label="查看原始数据"]')
    await raw.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="ask-user"]').exists()).toBe(false)
    // Leaving the card's view is not leaving the question: no away report.
    expect(presence).not.toHaveBeenCalledWith(
      'call_1',
      expect.objectContaining({ watching: false })
    )
    // The raw view's dot agrees with the header: held on the user, not running.
    expect(wrapper.get('.tool-header').attributes('data-status')).toBe('waiting')
    expect(wrapper.find('.tool-status-running').exists()).toBe(false)
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('keeps an unsent draft across a raw-view toggle', async () => {
    vi.useFakeTimers()
    const answer = vi.fn(async () => 'accepted' as const)
    const wrapper = mount(ToolCallBubble, {
      props: {
        toolCall: { ...toolCall(pending()), args: { questions: multi.questions } },
      },
      global: {
        plugins: [createPinia()],
        provide: {
          [askUserKey as symbol]: { bind: () => ({ answer, presence: vi.fn(async () => {}) }) },
        },
      },
    })
    await option(wrapper, 0, 'MySQL').trigger('change')
    const features = () => wrapper.findAll('fieldset')[1]!
    await features().get('input[value="__other__"]').setValue()
    await features().get('.ask-user-input').setValue('Search')

    await wrapper.get('[aria-label="查看原始数据"]').trigger('click')
    expect(wrapper.find('[data-testid="ask-user"]').exists()).toBe(false)
    await wrapper.get('[aria-label="查看易读视图"]').trigger('click')

    expect((option(wrapper, 0, 'MySQL').element as HTMLInputElement).checked).toBe(true)
    expect((features().get('.ask-user-input').element as HTMLInputElement).value).toBe('Search')
    await wrapper.get('.ask-user-submit').trigger('click')
    await flushPromises()
    expect(answer).toHaveBeenCalledWith('call_1', [
      { selected: ['MySQL'] },
      { selected: [], other: 'Search' },
    ])
    vi.useRealTimers()
  })
})
