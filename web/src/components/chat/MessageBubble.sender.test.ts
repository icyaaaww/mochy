import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import MessageBubble from './MessageBubble.vue'
import AgentIcon from './AgentIcon.vue'
import type { Message } from '@/features/chat'

vi.mock('@/composables/useTheme', () => ({
  useTheme: () => ({ isDark: ref(false) }),
}))

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({
    getModelById: (id: string) => (id === 'gpt-4o' ? { name: 'GPT-4o' } : undefined),
  }),
}))

vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const mdPreviewStub = {
  props: ['modelValue'],
  template: '<div class="md-editor"><p>{{ modelValue }}</p></div>',
}

const assistant = (overrides: Partial<Message>): Message => ({
  id: 'a-1',
  conversationId: 'c-1',
  role: 'assistant',
  content: 'hi',
  timestamp: 0,
  ...overrides,
})

function sender(message: Message, props: Record<string, unknown> = {}) {
  setActivePinia(createPinia())
  const wrapper = mount(MessageBubble, {
    props: { message, isNew: false, ...props },
    global: { stubs: { MdPreview: mdPreviewStub } },
  })
  return wrapper.find('[data-testid="message-sender"]')
}
const texts = (row: ReturnType<typeof sender>) => row.findAll('span.truncate').map((s) => s.text())

describe('MessageBubble sender label', () => {
  it('signs an Agent reply with its name over its model, on the 20px Agent avatar', () => {
    const row = sender(assistant({ mode: 'agent', agent_name: 'Writer', model: 'gpt-4o' }))
    expect(texts(row)).toEqual(['Writer', 'GPT-4o'])
    const avatar = row.findComponent(AgentIcon)
    expect(avatar.props()).toMatchObject({ size: 'sm', modelId: 'gpt-4o' })
  })

  it('falls back to "Agent" and drops the subtitle when the Agent has no model', () => {
    const row = sender(assistant({ mode: 'agent' }))
    expect(texts(row)).toEqual(['Agent'])
    expect(row.findComponent(AgentIcon).exists()).toBe(true)
  })

  it('shows a bare model as the sender, in the same 20px circle as an Agent', () => {
    const row = sender(assistant({ mode: 'chat', model: 'gpt-4o' }))
    const agentRow = sender(assistant({ mode: 'agent', agent_name: 'Writer', model: 'gpt-4o' }))
    expect(texts(row)).toEqual(['GPT-4o'])
    const circle = row.findComponent(AgentIcon)
    expect(circle.props('size')).toBe(agentRow.findComponent(AgentIcon).props('size'))
    expect(circle.props('mark')).toBe(false)
    expect(agentRow.findComponent(AgentIcon).props('mark')).toBe(true)
  })

  it('gives both senders the same name weight', () => {
    const agent = sender(assistant({ mode: 'agent', agent_name: 'Writer', model: 'gpt-4o' }))
    const chat = sender(assistant({ mode: 'chat', model: 'gpt-4o' }))
    expect(agent.find('span.truncate').classes()).toEqual(chat.find('span.truncate').classes())
  })

  it('uses the raw model id when the model is not in the catalog', () => {
    expect(texts(sender(assistant({ mode: 'chat', model: 'claude-x' })))).toEqual(['claude-x'])
  })

  it.each([
    ['a user message', { role: 'user', model: 'gpt-4o' }, {}],
    ['a chat reply without a model', { mode: 'chat' }, {}],
    ['a continued reply', { mode: 'agent', model: 'gpt-4o' }, { hideLabel: true }],
  ] as const)('has no sender label on %s', (_, overrides, props) => {
    expect(sender(assistant(overrides as Partial<Message>), props).exists()).toBe(false)
  })
})
