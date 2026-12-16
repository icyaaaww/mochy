import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import AgentChatCard from './AgentChatCard.vue'
import type { Conversation } from '@/features/chat/types'
import { useChatStore } from '@/features/chat/stores/chatStore'

const push = vi.fn()
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))
vi.mock('@/features/chat', () => ({
  useModelManagement: () => ({ models: ref([]) }),
}))
vi.mock('@/features/agent/composables/useAgentSession', () => ({
  useAgentSession: () => ({
    ready: ref(true),
    loading: ref(false),
    loadError: ref(''),
    mode: ref('agent'),
    draft: ref({ model: '', tools: [], skills: [], thinking: 'high', imageModel: '' }),
    activeId: ref(''),
    activeSaved: ref(undefined),
    activeInstruction: ref(''),
    effectiveInstruction: ref(''),
    currentName: ref(''),
    modified: ref(false),
    instances: ref([]),
    tools: ref([]),
    skills: ref([]),
    setField: vi.fn(),
    captureSaveSnapshot: vi.fn(),
    select: vi.fn(),
    save: vi.fn(),
    resetCurrent: vi.fn(),
    newSession: vi.fn(),
    resume: vi.fn(),
    bindBranch: vi.fn(),
    beginCommit: vi.fn(),
    settings: () => ({ kind: 'temporary', chat: false }),
    load: vi.fn(),
  }),
}))

const base: Conversation = { id: 'child', title: 'Explore', updatedAt: 1, unreadCount: 0 }

function setup(conversation: Conversation, listed: Conversation[] = []) {
  const pinia = createPinia()
  useChatStore(pinia).setConversations(listed)
  return mount(AgentChatCard, {
    props: { messages: [], conversationId: conversation.id, conversation },
    global: {
      plugins: [pinia],
      stubs: {
        ChatCard: {
          methods: { canShare: () => false, startShare: () => {} },
          template: '<div><slot name="header-actions" /></div>',
        },
        ConversationMap: true,
        SaveAgentDialog: true,
      },
    },
  })
}

describe('AgentChatCard parent link', () => {
  const origin = {
    kind: 'agent',
    parent_tree_id: 'tree_p',
    parent_session_id: 'parent',
    spawned_by_agent_name: 'common',
  }

  it('names the parent branch and opens it', async () => {
    push.mockClear()
    const w = setup({ ...base, origin }, [
      { id: 'other', treeId: 'tree_p', title: '同树另一枝', updatedAt: 2, unreadCount: 0 },
      { id: 'parent', treeId: 'tree_p', title: '重构登录流程', updatedAt: 1, unreadCount: 0 },
    ])
    const link = w.get('[data-parent-conversation]')
    expect(link.text()).toBe('重构登录流程')
    expect(link.attributes('aria-label')).toBe('返回父会话：重构登录流程')
    await link.trigger('click')
    expect(push).toHaveBeenCalledWith({ name: 'conversation', params: { id: 'parent' } })
  })

  it('falls back to the spawning agent, then a plain label, when the parent is not loaded', () => {
    expect(
      setup({ ...base, origin })
        .get('[data-parent-conversation]')
        .text()
    ).toBe('common')
    const bare = setup({
      ...base,
      origin: { kind: 'agent', parent_tree_id: 'tree_p', parent_session_id: 'parent' },
    })
    expect(bare.get('[data-parent-conversation]').text()).toBe('父会话')
  })

  // A fork shares its parent's tree: another branch of that tree is not its parent.
  it('never names a sibling branch of the same tree', () => {
    const w = setup({ ...base, origin }, [
      { id: 'other', treeId: 'tree_p', title: '同树另一枝', updatedAt: 2, unreadCount: 0 },
    ])
    expect(w.get('[data-parent-conversation]').text()).toBe('common')
  })

  it('shows no link for a user conversation', () => {
    expect(setup(base).find('[data-parent-conversation]').exists()).toBe(false)
  })
})
