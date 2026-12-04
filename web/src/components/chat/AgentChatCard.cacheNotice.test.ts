import { reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AgentChatCard from './AgentChatCard.vue'
import ChatCard from './ChatCard.vue'
import ComposerResponder from './agent/ComposerResponder.vue'
import { useAgentStore } from '@/features/agent/stores/agentStore'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { sha256Hex } from '@/shared/lib/sha256'
import type { Message } from '@/features/chat/types'

const agentApiMocks = vi.hoisted(() => ({
  fetchAgents: vi.fn(),
  fetchRegistryTools: vi.fn(),
  fetchRegistrySkills: vi.fn(),
  createAgent: vi.fn(),
  updateAgent: vi.fn(),
  patchAgentOverrides: vi.fn(),
  reorderAgents: vi.fn(),
}))

vi.mock('@/features/agent/api/agentApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/agent/api/agentApi')>()),
  ...agentApiMocks,
}))

vi.mock('@/features/settings/models/useModelWorld', async () => {
  const { ref } = await import('vue')
  return {
    useModelWorld: () =>
      ref({
        entries: [],
        catalog: [{ id: 'first-model', name: 'First Model' }],
        machines: [],
        machinesLoaded: false,
      }),
  }
})

vi.mock('@/features/chat', async (original) => {
  const actual = await original<Record<string, unknown>>()
  const { ref } = await import('vue')
  return {
    ...actual,
    useModelManagement: () => ({
      models: ref([{ id: 'first-model', name: 'First Model' }]),
    }),
  }
})

const HISTORY_MESSAGE: Message = {
  id: 'a1',
  conversationId: 'branch_1',
  role: 'assistant',
  content: 'previous answer',
  mode: 'agent',
  model: 'first-model',
  timestamp: 1,
}

const ChatInputStub = {
  props: ['sendDisabled'],
  template:
    '<div data-testid="chat-input" :data-send-disabled="String(!!sendDisabled)"><slot name="toolbar" /></div>',
}

function mountCard(conversationId = 'branch_1', messages: Message[] = [HISTORY_MESSAGE]) {
  return mount(AgentChatCard, {
    props: {
      messages,
      conversationId,
      conversation: reactive({ id: conversationId, title: 'Test', updatedAt: 0, unreadCount: 0 }),
      conversationTitle: 'Test',
    },
    global: {
      stubs: {
        MessageBubble: true,
        ModelAvatar: true,
        AgentAvatar: true,
        SessionCapsule: true,
        ChatInput: ChatInputStub,
      },
    },
  })
}

describe('AgentChatCard instructions cache-rebuild notice', () => {
  beforeEach(() => {
    localStorage.clear()
    HTMLDialogElement.prototype.close = vi.fn()
    HTMLDialogElement.prototype.showModal = vi.fn()
    HTMLElement.prototype.setPointerCapture = vi.fn()

    agentApiMocks.fetchAgents.mockResolvedValue({
      agents: [
        {
          id: 'reviewer',
          version: 1,
          mode: 'agent',
          name: 'Reviewer',
          system_prompt: 'You are a strict reviewer.',
          model: 'first-model',
          created_at: '',
          updated_at: '',
        },
        {
          id: 'spaced',
          version: 1,
          mode: 'agent',
          name: 'Spaced',
          system_prompt: '  be concise  ',
          model: 'first-model',
          created_at: '',
          updated_at: '',
        },
      ],
      default_config: {
        model: 'first-model',
        thinking: null,
        system_prompt: '',
        tools: ['web'],
        skills: [],
      },
    })
    agentApiMocks.fetchRegistryTools.mockResolvedValue({ tools: ['web'] })
    agentApiMocks.fetchRegistrySkills.mockResolvedValue({ skills: [] })
  })

  it('stays hidden on a new conversation with no history even when switching presets or editing instructions', async () => {
    const store = useChatStore()
    store.setInstructionsHash('branch_empty', sha256Hex(''))

    const w = mountCard('branch_empty', [])
    await flushPromises()

    w.findComponent(ComposerResponder).vm.$emit('select', 'reviewer')
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(false)
    w.unmount()
  })

  it('stays hidden when the branch has no recorded instructions_hash', async () => {
    const w = mountCard('branch_legacy', [HISTORY_MESSAGE])
    await flushPromises()

    w.findComponent(ComposerResponder).vm.$emit('select', 'reviewer')
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(false)
    w.unmount()
  })

  it('shows a non-blocking notice on preset switch and draft edits, clears when matching, and never blocks send', async () => {
    const store = useChatStore()
    store.setInstructionsHash('branch_1', sha256Hex(''))

    const w = mountCard('branch_1', [HISTORY_MESSAGE])
    await flushPromises()

    // Initial temporary draft instruction ('') matches recorded sha256('').
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(false)
    expect(w.get('[data-testid="chat-input"]').attributes('data-send-disabled')).toBe('false')

    // Switching to saved preset with different system_prompt triggers the non-blocking banner.
    w.findComponent(ComposerResponder).vm.$emit('select', 'reviewer')
    await flushPromises()
    const notice = w.get('[data-testid="instructions-cache-notice"]')
    expect(notice.attributes('role')).toBe('status')
    expect(notice.text()).toContain('重建上下文缓存')
    // Sending stays completely unblocked.
    expect(w.get('[data-testid="chat-input"]').attributes('data-send-disabled')).toBe('false')
    w.findComponent(ChatCard).vm.$emit('send', { text: 'continue with reviewer' })
    expect(w.emitted('send')?.length).toBe(1)

    // Live context_state update matching the new preset clears the banner immediately.
    store.setInstructionsHash('branch_1', sha256Hex('You are a strict reviewer.'))
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(false)

    // Live preset update in store (e.g. from SSE refresh) updates the banner immediately.
    const agentStore = useAgentStore()
    agentStore.upsertAgent({
      ...agentStore.agents[0]!,
      version: 2,
      system_prompt: 'Updated reviewer prompt',
    })
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(true)

    // Matching the updated prompt clears the banner again.
    store.setInstructionsHash('branch_1', sha256Hex('Updated reviewer prompt'))
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(false)

    w.unmount()
  })

  it('does not trim saved preset system_prompt in Chat mode, and trims temporary Chat default prompt', async () => {
    const store = useChatStore()
    const untrimmed = '  be concise  '
    store.setInstructionsHash('branch_1', sha256Hex(untrimmed))
    agentApiMocks.fetchAgents.mockResolvedValueOnce({
      agents: [
        {
          id: 'spaced',
          version: 1,
          mode: 'agent',
          name: 'Spaced',
          system_prompt: untrimmed,
          model: 'first-model',
          created_at: '',
          updated_at: '',
        },
      ],
      default_config: {
        model: 'first-model',
        thinking: null,
        system_prompt: untrimmed,
        tools: ['web'],
        skills: [],
      },
    })

    const w = mountCard('branch_1', [HISTORY_MESSAGE])
    await flushPromises()

    // Temporary Agent: untrimmed default prompt matches Agent mode, differs from trimmed Chat mode.
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(false)
    w.findComponent(ComposerResponder).vm.$emit('mode-change', 'chat')
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(true)

    // Saved preset in Chat mode: server uses raw preset system_prompt (not trimmed), so no false notice.
    w.findComponent(ComposerResponder).vm.$emit('select', 'spaced')
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(false)

    w.findComponent(ComposerResponder).vm.$emit('mode-change', 'agent')
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(false)

    w.unmount()
  })

  // A view over the branch (a map node, an edit, a retry): its send writes a new branch.
  it('hides the notice while a view (a historical map node) shows over the branch, and restores it when it goes', async () => {
    const store = useChatStore()
    store.setInstructionsHash('branch_1', sha256Hex(''))

    const w = mountCard('branch_1', [HISTORY_MESSAGE])
    await flushPromises()

    w.findComponent(ComposerResponder).vm.$emit('select', 'reviewer')
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(true)

    store.showView({ sourceId: 'branch_1', anchor: 101, path: [], messages: [] })
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(false)

    store.leaveView()
    await flushPromises()
    expect(w.find('[data-testid="instructions-cache-notice"]').exists()).toBe(true)

    w.unmount()
  })
})
