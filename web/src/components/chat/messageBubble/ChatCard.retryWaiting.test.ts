import { mount } from '@vue/test-utils'
import { createWireStreamHandler } from '@/features/chat/composables/wireStreamHandler'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter, routerKey } from 'vue-router'
import { nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ChatCard from '../ChatCard.vue'
import type { Message } from '@/features/chat/types'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

let wrapper: ReturnType<typeof mount> | undefined
beforeEach(() => {
  // Advance interval ticks and performance.now() on the same clock as animation frames.
  vi.useFakeTimers()
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.useRealTimers()
})
const advance = async (ms: number) => {
  await vi.advanceTimersByTimeAsync(ms)
  await nextTick()
}
const cases = [false, true].flatMap((merge) =>
  [false, true].flatMap((preserved) =>
    [false, true].map((retryFirst) => ({ merge, preserved, retryFirst }))
  )
)

describe('a request retry replaces the waiting dots', () => {
  it.each(cases)(
    'discarded reply: merge=$merge preserved=$preserved retryFirst=$retryFirst',
    async ({ merge, preserved, retryFirst }) => {
      const messagesMap = ref<Record<string, Message[]>>({
        c: [
          {
            id: 'u1',
            conversationId: 'c',
            role: 'user',
            content: 'run',
            timestamp: 1,
            status: 'sent',
          },
        ],
      })
      const handler = createWireStreamHandler({
        getConversationId: () => 'c',
        messagesMap,
        mode: 'agent',
        onRunComplete: () => {},
      })
      const emit = handler.handleEvent
      emit({ type: 'RUN_STARTED', threadId: 'c', mode: 'agent' })
      emit({ type: 'TEXT_MESSAGE_START', messageId: 'm1', role: 'assistant' })
      emit({
        type: 'TOOL_CALL_START',
        toolCallId: 't1',
        toolCallName: 'exec_command',
        parentMessageId: 'm1',
      })
      emit({ type: 'TOOL_CALL_ARGS', toolCallId: 't1', delta: '{"cmd":"pwd"}' })
      emit({ type: 'TOOL_CALL_END', toolCallId: 't1' })
      emit({ type: 'TOOL_CALL_RESULT', toolCallId: 't1', content: 'ok' })
      emit({ type: 'TEXT_MESSAGE_END', messageId: 'm1' })
      const pinia = createPinia()
      usePreferenceStore(pinia).mergeToolCalls = merge
      wrapper = mount(ChatCard, {
        attachTo: document.body,
        props: { messages: messagesMap.value.c!, conversationId: 'c', isStreaming: true },
        global: {
          plugins: [pinia],
          provide: { [routerKey]: createRouter({ history: createMemoryHistory(), routes: [] }) },
          stubs: {
            ChatInput: true,
            ModelAvatar: true,
            ToolCallDetailsTransition: { template: '<div><slot /></div>' },
            MdPreview: { props: ['modelValue'], template: '<p>{{ modelValue }}</p>' },
          },
        },
      })
      // Let the reply pass the tool step before the failed attempt is discarded.
      emit({ type: 'TEXT_MESSAGE_START', messageId: 'm2', role: 'assistant' })
      emit({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm2', delta: 'partial reply' })
      await advance(2000)
      expect(wrapper.text()).toContain('partial reply')
      const retry = () =>
        emit({
          type: 'CUSTOM',
          name: 'run_retry',
          value: {
            reason: 'request_failed',
            attempt: 4,
            max_retries: 10,
            delay_ms: 5000,
            error: 'request failed',
          },
        })
      const discard = () =>
        emit({ type: 'CUSTOM', name: 'round_discard', value: { message_id: 'm2', preserved } })
      if (retryFirst) {
        retry()
        discard()
      } else {
        discard()
        retry()
      }
      const dots = () => wrapper!.findAll('[data-message-id] [data-waiting-indicator]')
      await advance(2000)
      expect(wrapper.get('[data-run-trouble]').text()).toContain('请求失败，重试中 4/10')
      expect(wrapper.get('[data-run-trouble]').text()).toContain('request failed')
      expect(dots()).toHaveLength(0)
      // Sample between second boundaries so the first render can land on any frame.
      await advance(500)
      expect(wrapper.get('[data-run-trouble]').text()).toContain('· 3s')
      await advance(3500)
      emit({ type: 'TEXT_MESSAGE_START', messageId: 'm3', role: 'assistant' })
      await advance(1000)
      expect(wrapper.get('[data-run-trouble]').text()).toContain('请求失败，重试中 4/10')
      expect(wrapper.get('[data-run-trouble]').text()).not.toMatch(/· \d+s/)
      expect(dots()).toHaveLength(0)
      emit({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm3', delta: 'recovered reply' })
      emit({ type: 'TEXT_MESSAGE_END', messageId: 'm3' })
      emit({ type: 'RUN_FINISHED', threadId: 'c' })
      await wrapper.setProps({ isStreaming: false })
      await advance(2000)
      expect(wrapper.text()).toContain('recovered reply')
      expect(wrapper.get('[data-run-trouble]').text()).toContain('重试后恢复')
      expect(dots()).toHaveLength(0)
      const toggle = wrapper.find('[data-testid="superseded-toggle"]')
      expect(toggle.exists()).toBe(preserved)
      if (preserved) {
        const partial = wrapper
          .findAll('[data-message-text]')
          .find((el) => el.text() === 'partial reply')
        expect(toggle.attributes('aria-expanded')).toBe('false')
        expect(partial?.isVisible()).toBe(false)
        await toggle.trigger('click')
        expect(toggle.attributes('aria-expanded')).toBe('true')
        expect(partial?.isVisible()).toBe(true)
      } else {
        expect(wrapper.text()).not.toContain('partial reply')
      }
    }
  )
})
