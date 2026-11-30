import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { describe, expect, it, vi } from 'vitest'
import ToolCallAgentView from './ToolCallAgentView.vue'
import ToolCallBubble from './ToolCallBubble.vue'
import type { FriendlyAgentView } from './toolCallFriendly'
import type { Conversation, ToolCallState } from '@/features/chat/types'
import { useChatStore } from '@/features/chat/stores/chatStore'

const push = vi.fn()
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))

function view(overrides: Partial<FriendlyAgentView> = {}): FriendlyAgentView {
  return {
    kind: 'agent',
    displayName: '子 Agent',
    description: 'Kernel info',
    prompt: 'Run uname',
    agentId: '',
    fork: false,
    continuedSessionId: '',
    backgroundWorkPending: false,
    status: 'running',
    round: 0,
    agentName: '',
    result: '',
    error: '',
    ...overrides,
  }
}

describe('ToolCallAgentView', () => {
  it('keeps the task prompt behind the task note and hides the result while running', () => {
    const wrapper = mount(ToolCallAgentView, {
      props: { agent: view({ round: 2, result: 'partial' }), isRunning: true },
    })
    const toggle = wrapper.get('[data-agent-prompt-toggle]')
    expect(toggle.text()).toContain('任务说明')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(wrapper.text()).not.toContain('Run uname')
    expect(wrapper.text()).not.toContain('partial')
  })

  it('opens the task prompt under its note and folds it again', async () => {
    const wrapper = mount(ToolCallAgentView, { props: { agent: view() } })
    const toggle = wrapper.get('[data-agent-prompt-toggle]')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    const prompt = wrapper.get(`[id="${toggle.attributes('aria-controls')}"]`)
    expect(prompt.text()).toBe('Run uname')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('false')
  })

  it('renders the final message as markdown and lists its tags', () => {
    const wrapper = mount(ToolCallAgentView, {
      props: {
        agent: view({
          status: 'completed',
          result: '**aarch64**',
          agentName: 'common',
          fork: true,
        }),
      },
    })
    expect(wrapper.find('.agent-result strong').text()).toBe('aarch64')
    expect(wrapper.get('[data-agent-prompt-toggle]').text()).toContain('common')
    expect(wrapper.get('[data-agent-prompt-toggle]').text()).toContain('继承上下文')
  })

  it('labels a follow-up prompt as message content', () => {
    const wrapper = mount(ToolCallAgentView, {
      props: { agent: view({ continuedSessionId: 'session_c' }) },
    })
    expect(wrapper.get('[data-agent-prompt-toggle]').text()).toContain('消息内容')
    expect(wrapper.text()).not.toContain('任务说明')
  })

  it('shows the error', () => {
    const wrapper = mount(ToolCallAgentView, {
      props: { agent: view({ status: 'error', error: 'upstream 400' }) },
    })
    expect(wrapper.text()).toContain('upstream 400')
  })
})

const agentCall = (overrides: Partial<ToolCallState> = {}): ToolCallState => ({
  id: 'call_a',
  name: 'Agent',
  args: JSON.stringify({ description: 'Kernel info', prompt: 'Run uname' }),
  status: 'done',
  result:
    'status: completed\nsession_id: s\nconversation_id: tree_c\nenvironment_id: none\n\n<result>\nok\n</result>',
  meta: { subagent: { status: 'completed' } },
  ...overrides,
})
// The child's entry, which names the call that started it.
const child = {
  id: 'session_c',
  treeId: 'tree_c',
  title: 'Kernel info',
  updatedAt: 1,
  unreadCount: 0,
  origin: { kind: 'agent', parent_tree_id: 'tree_p', spawned_by_tool_call_id: 'call_a' },
}
// The conversation the card is shown in.
const parent = { id: 'session_p', treeId: 'tree_p', title: 'Parent', updatedAt: 2, unreadCount: 0 }
const mountBubble = (toolCall: ToolCallState, entries: Conversation[] = [child]) => {
  const pinia = createPinia()
  const store = useChatStore(pinia)
  store.setConversations([parent, ...entries])
  store.activeConversationId = parent.id
  return mount(ToolCallBubble, { props: { toolCall }, global: { plugins: [pinia] } })
}

describe('ToolCallBubble with an Agent call', () => {
  it('opens the branch its sub-agent runs on from the collapsed header', async () => {
    push.mockClear()
    const wrapper = mountBubble(agentCall())
    expect(wrapper.text()).toContain('子 Agent')
    expect(wrapper.text()).toContain('Kernel info')
    await wrapper.get('[data-open-subagent]').trigger('click')
    expect(push).toHaveBeenCalledWith({ name: 'conversation', params: { id: 'session_c' } })
  })

  // A call that went to the background has only a receipt, never the link: the
  // child's entry still names the call.
  it('links a call that moved to the background', () => {
    const wrapper = mountBubble(
      agentCall({ result: 'Task started in background with ID: t1.', meta: undefined })
    )
    expect(wrapper.find('[data-open-subagent]').exists()).toBe(true)
  })

  it('opens the sub-agent a follow-up continues', async () => {
    push.mockClear()
    const args = JSON.stringify({ prompt: 'and then?', session_id: 'session_c' })
    const wrapper = mountBubble(agentCall({ id: 'call_b', args }))
    expect(wrapper.text()).toContain('发消息')
    expect(wrapper.text()).not.toContain('子 Agent')
    await wrapper.get('[data-open-subagent]').trigger('click')
    expect(push).toHaveBeenCalledWith({ name: 'conversation', params: { id: 'session_c' } })
  })

  // The step in progress is one past the rounds ended, the first before any ends.
  it.each([
    [3, '第 4 步'],
    [0, '第 1 步'],
  ])('shows the live step while running after %i rounds', (round, label) => {
    const wrapper = mountBubble(
      agentCall({
        status: 'running',
        result: undefined,
        meta: { progress: { done: 0, total: 0, bytes: 0, total_bytes: 0, round } },
      })
    )
    expect(wrapper.text()).toContain(label)
    expect(wrapper.find('[data-open-subagent]').exists()).toBe(true)
  })

  it.each([
    ['max_iterations', '达到步数上限'],
    ['cancelled', '已取消'],
    ['error', '出错'],
  ])('says in the header that the sub-agent ended %s', (status, label) => {
    expect(mountBubble(agentCall({ meta: { subagent: { status } } })).text()).toContain(label)
  })

  it('adds no ending label to a completed sub-agent', () => {
    const text = mountBubble(agentCall()).text()
    for (const label of ['达到步数上限', '已取消', '出错']) expect(text).not.toContain(label)
  })

  it('offers no open action before the child exists', () => {
    const wrapper = mountBubble(
      agentCall({ status: 'running', result: undefined, meta: undefined }),
      []
    )
    expect(wrapper.find('[data-open-subagent]').exists()).toBe(false)
  })

  it('collapses a reader-opened task prompt when the outer Agent card reopens', async () => {
    const pinia = createPinia()
    const store = useChatStore(pinia)
    store.setConversations([parent, child])
    store.activeConversationId = parent.id
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: agentCall(), autoDetails: 'collapsed' },
      global: { plugins: [pinia] },
    })
    const disclosure = () => wrapper.get('[aria-label="展开工具详情"], [aria-label="收起工具详情"]')
    await disclosure().trigger('click')
    await wrapper.get('[data-agent-prompt-toggle]').trigger('click')
    expect(wrapper.get('[data-agent-prompt-toggle]').attributes('aria-expanded')).toBe('true')
    await disclosure().trigger('click')
    await disclosure().trigger('click')
    expect(wrapper.get('[data-agent-prompt-toggle]').attributes('aria-expanded')).toBe('false')
    wrapper.unmount()
  })
})
