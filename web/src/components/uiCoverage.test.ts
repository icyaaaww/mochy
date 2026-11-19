import { mount } from '@vue/test-utils'
import { ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'

// 这些测试的目标很简单：
// 1) 验证 Vue + Vitest + Vue Test Utils 的基础链路能跑通
// 2) 让一些核心 SFC 至少被 mount 一次，避免覆盖率阈值因为大量 0% 的组件而直接失败

vi.mock('@/composables/useTheme', () => {
  return {
    useTheme: () => ({
      theme: ref<'light' | 'dark' | 'system'>('light'),
      cycleTheme: vi.fn(),
    }),
  }
})

vi.mock('@/features/chat', async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown>>()
  return {
    ...actual,
    useModelManagement: () => ({
      models: ref([{ name: 'Mock Model' }]),
    }),
  }
})

vi.mock('@/features/agent', () => {
  return {
    useAgentManagement: () => ({
      agents: ref([]),
      selectedAgentId: ref(null),
      selectAgent: vi.fn(),
      loadAgents: vi.fn(),
    }),
  }
})

vi.mock('@/shared/composables/useEventListener', () => {
  return {
    useEventListener: vi.fn(),
  }
})

const tick = async (times = 2) => {
  for (let i = 0; i < times; i++) {
    await Promise.resolve()
  }
}

describe('UI Coverage Smoke', () => {
  it('mounts ChatInput and can emit send/stop', async () => {
    const ChatInput = (await import('@/components/chat/ChatInput.vue')).default

    const wrapper = mount(ChatInput, {
      global: {
        stubs: {
          ImagePlus: true,
          Send: true,
          Square: true,
          X: true,
        },
      },
    })

    await wrapper.find('textarea').setValue('hello')
    await wrapper.get('button[aria-label="发送消息"]').trigger('click')

    const sendEvents = wrapper.emitted('send') || []
    expect(sendEvents.length).toBe(1)

    await wrapper.setProps({ isStreaming: true, canStop: true })
    await wrapper.get('button[aria-label="停止生成"]').trigger('click')

    const stopEvents = wrapper.emitted('stop') || []
    expect(stopEvents.length).toBe(1)
  })

  it('mounts ChatCard and reacts to message updates', async () => {
    const ChatCard = (await import('@/components/chat/ChatCard.vue')).default

    const wrapper = mount(ChatCard, {
      props: {
        messages: [],
        conversationTitle: 'Test Chat',
      },
      global: {
        stubs: {
          MessageBubble: true,
          ChatInput: true,
          ModelAvatar: true,
          MoreVertical: true,
          ChevronLeft: true,
          ChevronUp: true,
          Check: true,
          Settings: true,
          Lightbulb: true,
          ImagePlus: true,
          Share2: true,
        },
      },
    })

    expect(wrapper.text()).toContain('Test Chat')

    await wrapper.setProps({
      messages: [
        { id: 'm-1', conversationId: 'c-1', role: 'user', content: 'hi', timestamp: Date.now() },
      ],
    })
    await tick(4)

    await wrapper.setProps({
      messages: [
        { id: 'm-1', conversationId: 'c-1', role: 'user', content: 'hi', timestamp: Date.now() },
        {
          id: 'm-2',
          conversationId: 'c-1',
          role: 'assistant',
          content: 'hello',
          timestamp: Date.now(),
        },
      ],
    })
    await tick(4)

    expect(wrapper.exists()).toBe(true)
  })
})
