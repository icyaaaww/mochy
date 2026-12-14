import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ToolCallAskUserView from './ToolCallAskUserView.vue'
import ToolCallBubble from './ToolCallBubble.vue'
import { askUserKey, type AskUserTransport } from '@/features/chat/composables/askUserQuestion'
import type { AskUserMeta, AskUserPendingMeta } from '@/features/chat/types'

const pending = (ms = 30000): AskUserPendingMeta => ({
  status: 'pending',
  expiresAt: Date.now() + ms,
  timeoutMs: 30000,
})

// jsdom reports a visible page; focus is stubbed per test.
let focused = true
const setHidden = (hidden: boolean) => {
  Object.defineProperty(document, 'visibilityState', {
    configurable: true,
    get: () => (hidden ? 'hidden' : 'visible'),
  })
  document.dispatchEvent(new Event('visibilitychange'))
}

describe('ToolCallBubble with a server-written prompt', () => {
  const prompt = {
    kind: 'mount_machine',
    question: '是否允许本会话使用你的电脑「mbp」？',
    detail: '允许后，以你的身份运行命令。拒绝后，继续在容器里工作。',
    header: '使用电脑',
    options: [
      { label: '允许', description: '以你的身份运行命令' },
      { label: '拒绝', description: '继续在容器里工作' },
    ],
    default: '拒绝',
  }
  // The model may put anything in its own arguments; none of it reaches the card.
  const toolCall = (askUser: AskUserMeta) => ({
    id: 'call_1',
    name: 'use_environment',
    args: { environment_id: 'm-1', questions: [{ question: '模型写的问题', options: [] }] },
    status: 'running' as const,
    meta: { askUser },
  })
  const transport = (): AskUserTransport => ({
    conversationId: 'conv-1',
    answer: vi.fn(async () => 'accepted' as const),
    presence: vi.fn(async () => {}),
  })
  const gate = (wrapper: ReturnType<typeof mount>) => wrapper.get('[data-testid="ask-user"]')
  const hasGate = (wrapper: ReturnType<typeof mount>) =>
    wrapper.find('[data-testid="ask-user"]').exists()
  const ctx = () => {
    const t = transport()
    return { bind: () => t }
  }
  // A pending prompt is live even on mount: its gate opens after the dwell, here
  // capped since these calls' args are still running.
  const opened = () => vi.advanceTimersByTimeAsync(4000)

  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-10-03T00:00:00Z'))
    focused = false
    vi.spyOn(document, 'hasFocus').mockImplementation(() => focused)
    setHidden(false)
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    document.body.innerHTML = ''
  })

  it('routes a server prompt to the gate, never to the model question card', async () => {
    const wrapper = mount(ToolCallBubble, {
      props: {
        toolCall: { ...toolCall({ ...pending(), prompt }), name: 'AskUserQuestion' },
      },
      global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
    })
    await opened()
    expect(wrapper.findComponent(ToolCallAskUserView).exists()).toBe(false)
    expect(gate(wrapper).text()).toContain(prompt.question)
    expect(wrapper.text()).not.toContain('模型写的问题')
  })

  it('opens the gate under the call, which stays in view as itself', async () => {
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: toolCall({ ...pending(), prompt }) },
      global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
    })
    await opened()
    const g = gate(wrapper)
    expect(g.attributes('aria-label')).toBe('系统确认：使用电脑')
    expect(g.get('[data-testid="tool-gate-badge"]').text()).toBe('系统确认')
    // Undecided: a question mark in the shield, a rule above the decision.
    expect(g.get('.gate-icon').attributes('data-mark')).toBe('ask')
    expect(g.find('.gate-rule').exists()).toBe(true)
    expect(g.get('legend').text()).toBe(prompt.question)
    expect(g.text()).toContain(prompt.detail)
    // The call's own view sits above the gate.
    const call = wrapper.get('.tool-header')
    expect(call.element.compareDocumentPosition(g.element)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    expect(wrapper.text()).toContain('切换环境')
    expect(wrapper.text()).toContain('m-1')
    expect(g.text()).not.toContain('m-1')
  })

  it('says the call waits on the user while the gate is open, and not after', async () => {
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: toolCall({ ...pending(), prompt }) },
      global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
    })
    const status = () => wrapper.get('.tool-header').attributes('data-status')
    expect(status()).toBe('waiting')
    await wrapper.setProps({
      toolCall: {
        ...toolCall({ status: 'answered', answers: [{ selected: ['允许'] }], prompt }),
        status: 'done',
        result: JSON.stringify({
          environment_id: 'm-1',
          info: { ID: 'm-1', Kind: 'user_machine' },
        }),
      },
    })
    expect(status()).toBe('done')
  })

  it.each([
    [{ status: 'answered', answers: [{ selected: ['允许'] }] }, '已允许', 'allow'],
    [{ status: 'answered', answers: [{ selected: ['拒绝'] }] }, '已拒绝', 'deny'],
    [{ status: 'timed_out' }, '超时驳回', 'deny'],
    [{ status: 'superseded' }, '你发送了新消息，此问题已关闭', 'deny'],
  ] as const)('folds a settled gate to its outcome alone (%o)', (meta, outcome, mark) => {
    const wrapper = mount(ToolCallBubble, {
      props: {
        toolCall: { ...toolCall({ ...meta, prompt } as AskUserMeta), status: 'done' },
      },
      global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
    })
    const g = gate(wrapper)
    expect(g.get('[data-testid="ask-user-status"]').text()).toBe(outcome)
    expect(g.text()).toBe(outcome)
    expect(g.get('.gate-icon').attributes('data-mark')).toBe(mark)
    expect(g.find('.gate-rule').exists()).toBe(false)
    expect(g.find('fieldset').exists()).toBe(false)
    expect(g.find('button').exists()).toBe(false)
    expect(g.text()).not.toContain(prompt.question)
    expect(wrapper.text()).toContain('切换环境')
  })

  it('still shows why the call failed after it was answered', () => {
    const wrapper = mount(ToolCallBubble, {
      props: {
        toolCall: {
          ...toolCall({ status: 'answered', answers: [{ selected: ['允许'] }], prompt }),
          status: 'error',
          error: '你的电脑已离线，挂载失败',
        },
      },
      global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
    })
    expect(gate(wrapper).text()).toBe('已允许')
    expect(wrapper.text()).toContain('你的电脑已离线，挂载失败')
  })

  it('folds the open call with its gate once decided; the result does not reopen it', async () => {
    const gatedCommand = (askUser: AskUserMeta) => ({
      ...toolCall(askUser),
      name: 'exec_command',
      args: { cmd: 'ls' },
    })
    const wrapper = mount(ToolCallBubble, {
      props: {
        toolCall: gatedCommand({ ...pending(), prompt }),
        autoDetails: 'expanded',
      },
      global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
    })
    await opened()
    const details = () => wrapper.get('.tool-details').element as HTMLElement
    expect(details().style.display).not.toBe('none')
    await wrapper.setProps({
      toolCall: {
        ...gatedCommand({ status: 'answered', answers: [{ selected: ['允许'] }], prompt }),
        status: 'done',
        result: 'ok',
      },
    })
    await vi.runAllTimersAsync()
    expect(details().style.display).toBe('none')
    expect(gate(wrapper).get('[data-testid="ask-user-status"]').text()).toBe('已允许')
    // Still the user's to reopen.
    await wrapper.get('[aria-expanded]').trigger('click')
    expect(details().style.display).not.toBe('none')
  })

  describe('when the prompt arrives live', () => {
    const live = (status: 'running' | 'done' = 'done') => {
      const call = { ...toolCall(pending()), status, awaitingResult: true }
      const { meta: _meta, ...bare } = call
      const t = transport()
      const wrapper = mount(ToolCallBubble, {
        props: { toolCall: bare },
        global: {
          plugins: [createPinia()],
          provide: { [askUserKey as symbol]: { bind: () => t } },
        },
      })
      const ask = () =>
        wrapper.setProps({ toolCall: { ...call, meta: { askUser: { ...pending(), prompt } } } })
      return { wrapper, ask, transport: t }
    }

    it('reports the user watching as soon as the prompt arrives, before the gate shows', async () => {
      focused = true
      const { wrapper, ask, transport: t } = live()
      expect(t.presence).not.toHaveBeenCalled()
      await ask()
      expect(hasGate(wrapper)).toBe(false)
      expect(t.presence).toHaveBeenCalledWith('call_1', { watching: true, engaged: false })
    })

    it('shows the call alone first, then opens the gate a few hundred ms later', async () => {
      const { wrapper, ask } = live()
      await ask()
      expect(hasGate(wrapper)).toBe(false)
      await vi.advanceTimersByTimeAsync(250)
      expect(hasGate(wrapper)).toBe(false)
      await vi.advanceTimersByTimeAsync(60)
      expect(hasGate(wrapper)).toBe(true)
      expect(wrapper.text()).toContain('切换环境')
    })

    it('keeps the tool output notice once the gate opens', async () => {
      const toolOutput = {
        path: '/tmp/tool-results/call.txt',
        environment_id: 'sandbox-1',
        original_bytes: 40000,
        saved_bytes: 40000,
        complete: true,
        preview: '正文预览',
      }
      const call = { ...toolCall(pending()), status: 'done' as const, awaitingResult: true }
      const wrapper = mount(ToolCallBubble, {
        props: { toolCall: { ...call, meta: { toolOutput } } },
        global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
      })
      await wrapper.setProps({
        toolCall: { ...call, meta: { toolOutput, askUser: { ...pending(), prompt } } },
      })
      await vi.advanceTimersByTimeAsync(1000)
      expect(hasGate(wrapper)).toBe(true)
      expect(wrapper.text()).toContain('已转存')
      expect(wrapper.text()).toContain('完整结果已保存')
    })

    it('waits for the arguments to finish typing, but not forever', async () => {
      const { wrapper, ask } = live('running')
      await ask()
      await vi.advanceTimersByTimeAsync(3000)
      expect(hasGate(wrapper)).toBe(false)
      await vi.advanceTimersByTimeAsync(1200)
      expect(hasGate(wrapper)).toBe(true)
    })

    it('keeps the cap when the arguments finish just before it', async () => {
      const { wrapper, ask } = live('running')
      await ask()
      await vi.advanceTimersByTimeAsync(3900)
      const call = { ...toolCall({ ...pending(), prompt }), status: 'done' as const }
      await wrapper.setProps({ toolCall: { ...call, awaitingResult: true } })
      await vi.advanceTimersByTimeAsync(120)
      expect(hasGate(wrapper)).toBe(true)
    })

    it('opens no gate if the prompt goes away during the dwell', async () => {
      const { wrapper, ask } = live()
      await ask()
      await vi.advanceTimersByTimeAsync(200)
      const { meta: _meta, ...bare } = wrapper.props('toolCall')
      await wrapper.setProps({ toolCall: bare })
      await vi.advanceTimersByTimeAsync(500)
      expect(hasGate(wrapper)).toBe(false)
    })
  })

  it('frames a merged call and its gate as one: one frame around both', async () => {
    for (const framed of [false, true]) {
      const wrapper = mount(ToolCallBubble, {
        props: { toolCall: toolCall({ ...pending(), prompt }), framed },
        global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
      })
      await opened()
      expect(wrapper.findAll('.tool-term')).toHaveLength(framed ? 1 : 0)
      if (framed)
        expect(wrapper.get('.tool-term').find('[data-testid="ask-user"]').exists()).toBe(true)
    }
  })

  it('opens a gate already settled on mount right away, folded', () => {
    const answered = { status: 'answered' as const, answers: [{ selected: ['允许'] }], prompt }
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: { ...toolCall(answered), status: 'done' } },
      global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
    })
    expect(gate(wrapper).text()).toBe('已允许')
  })

  it('treats a prompt still pending on mount as live: the call first, then the gate', async () => {
    // The row mounts once its step reveals, which may be after the prompt arrived.
    const wrapper = mount(ToolCallBubble, {
      props: {
        toolCall: { ...toolCall({ ...pending(), prompt }), status: 'done', awaitingResult: true },
      },
      global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
    })
    expect(hasGate(wrapper)).toBe(false)
    expect(wrapper.text()).toContain('切换环境')
    await vi.advanceTimersByTimeAsync(310)
    expect(hasGate(wrapper)).toBe(true)
  })

  it('closes the gate when the prompt is withdrawn, leaving the call', async () => {
    const call = toolCall({ ...pending(), prompt })
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: call },
      global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
    })
    await opened()
    expect(hasGate(wrapper)).toBe(true)
    await wrapper.setProps({ toolCall: { ...call, meta: {} } })
    await vi.advanceTimersByTimeAsync(50) // the leave transition's frame
    expect(hasGate(wrapper)).toBe(false)
    expect(wrapper.text()).toContain('切换环境')
  })

  it('shows no gate without a server prompt', () => {
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: { ...toolCall(pending()), meta: {} } },
      global: { plugins: [createPinia()], provide: { [askUserKey as symbol]: ctx() } },
    })
    expect(hasGate(wrapper)).toBe(false)
    expect(wrapper.find('[data-testid="tool-gate-badge"]').exists()).toBe(false)
  })
})
