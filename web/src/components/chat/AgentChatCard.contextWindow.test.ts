import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, ref, type PropType } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import AgentChatCard from './AgentChatCard.vue'
import type { ConversationUsage } from '@/features/chat/usage'

const draft = ref({ model: 'big', tools: [], skills: [], thinking: 'high', imageModel: '' })
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
vi.mock('@/features/chat', () => ({
  useModelManagement: () => ({
    models: ref([
      { id: 'big', name: 'Big', description: '', contextWindow: 1_000_000 },
      { id: 'plain', name: 'Plain', description: '' },
    ]),
  }),
}))
vi.mock('@/features/agent/composables/useAgentSession', () => ({
  useAgentSession: () => ({
    ready: ref(true),
    loading: ref(false),
    loadError: ref(''),
    mode: ref('agent'),
    draft,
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
    settings: () => ({ kind: 'temporary', chat: false, model: draft.value.model }),
    load: vi.fn(),
  }),
}))

const ChatCard = defineComponent({
  props: { usage: { type: Object as PropType<ConversationUsage>, default: undefined } },
  methods: { canShare: () => false, startShare: () => {} },
  template: '<div data-window>{{ usage?.window ?? "none" }}</div>',
})

describe('AgentChatCard context window', () => {
  it('forwards edited pictures in their selected order', async () => {
    draft.value = { ...draft.value, model: 'big' }
    const w = mount(AgentChatCard, {
      props: { messages: [], conversationId: 'c' },
      global: {
        plugins: [createPinia()],
        stubs: { ChatCard, ConversationMap: true, SaveAgentDialog: true },
      },
    })
    const attachments = ['second', 'first'].map((s3Key) => ({
      mimeType: 'image/png',
      data: '',
      s3Key,
    }))
    w.getComponent(ChatCard).vm.$emit('edit-message', { messageId: 'user', text: '', attachments })
    expect(w.emitted('edit-message')).toEqual([
      [
        {
          messageId: 'user',
          text: '',
          attachments,
          selection: { kind: 'temporary', chat: false, model: 'big' },
        },
      ],
    ])
    w.unmount()
  })

  it('passes the window of the model the next request goes to', async () => {
    draft.value = { ...draft.value, model: 'big' }
    const w = mount(AgentChatCard, {
      props: {
        messages: [
          {
            id: 'a1',
            conversationId: 'c',
            role: 'assistant',
            content: 'ok',
            timestamp: 1,
            status: 'sent',
            usage: { prompt: 1000, completion: 50, cached: 0 },
          },
        ],
        conversationId: 'c',
      },
      global: {
        plugins: [createPinia()],
        stubs: { ChatCard, ConversationMap: true, SaveAgentDialog: true },
      },
    })
    expect(w.get('[data-window]').text()).toBe('1000000')
    draft.value = { ...draft.value, model: 'plain' }
    await w.vm.$nextTick()
    expect(w.get('[data-window]').text()).toBe('none')
    w.unmount()
  })
})
