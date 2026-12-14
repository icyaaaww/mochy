import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import MessageBubble from './MessageBubble.vue'
import AgentIcon from './AgentIcon.vue'
import type { Message } from '@/features/chat'
import { useModelCatalogStore } from '@/features/provider/stores/modelCatalogStore'

vi.mock('@/shared/composables/useTheme', () => ({
  useTheme: () => ({ isDark: ref(false) }),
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

function mountBubble(message: Message, props: Record<string, unknown> = {}) {
  setActivePinia(createPinia())
  useModelCatalogStore().models = [
    {
      id: 'gpt-4o',
      catalogId: 'mdl_1',
      name: 'GPT-4o',
      description: '',
      providerPriorityEnabled: false,
      thinkingLevels: null,
      officialThinkingLevels: null,
      position: 0,
      createdAt: '',
      updatedAt: '',
    },
  ]
  return mount(MessageBubble, {
    props: { message, isNew: false, ...props },
    global: { stubs: { MdPreview: mdPreviewStub } },
  })
}
function sender(message: Message, props: Record<string, unknown> = {}) {
  return mountBubble(message, props).find('[data-testid="message-sender"]')
}
const texts = (row: ReturnType<typeof sender>) => row.findAll('span.truncate').map((s) => s.text())

describe('MessageBubble sender label', () => {
  it('signs an Agent reply with its name over its model, on the 20px Agent avatar', () => {
    const row = sender(assistant({ mode: 'agent', agent_name: 'Writer', model: 'gpt-4o' }))
    expect(texts(row)).toEqual(['Writer', 'GPT-4o'])
    const avatar = row.findComponent(AgentIcon)
    expect(avatar.props()).toMatchObject({ size: 'sm', modelId: 'gpt-4o' })
  })

  it.each(['agent', 'chat'] as const)(
    'keeps the %s sender when history adds an upstream alias',
    async (mode) => {
      const reply = assistant({ mode, agent_name: 'Writer', model: 'gpt-4o', status: 'streaming' })
      const wrapper = mountBubble(reply)
      const row = wrapper.find('[data-testid="message-sender"]')
      const expected = mode === 'agent' ? ['Writer', 'GPT-4o'] : ['GPT-4o']
      expect(texts(row)).toEqual(expected)
      await wrapper.setProps({
        message: { ...reply, status: 'sent', speakerModel: 'mdl_1', model: 'route/alias' },
      })
      expect(texts(row)).toEqual(expected)
      expect(row.getComponent(AgentIcon).props('modelId')).toBe('gpt-4o')
    }
  )

  it('falls back to the upstream ID when the selected model has been removed', () => {
    const row = sender(
      assistant({ mode: 'chat', speakerModel: 'mdl_removed', model: 'route/alias' })
    )
    expect(texts(row)).toEqual(['route/alias'])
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
