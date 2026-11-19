import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import { mapSessionMessages } from '@/features/chat/mappers/sessionMappers'
import type { SessionMessage } from '@/shared/types'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const fork = {
  current: 1,
  total: 2,
  options: [
    { message_id: 2, session_id: 's-a' },
    { message_id: 9, session_id: 's-b' },
  ],
}
const call = (id: string) => ({ id, function: { name: 'Bash', arguments: '{}' } })
const result = (id: string): SessionMessage => ({
  role: 'tool',
  content: 'ok',
  tool_call_id: id,
})

const setup = (messages: SessionMessage[]) =>
  mount(ChatCard, {
    props: { messages: mapSessionMessages(messages, 'c'), isRunning: false },
    global: {
      plugins: [createPinia()],
      stubs: { ChatInput: true, ModelAvatar: true, MdPreview: true },
    },
  })
const pagers = (wrapper: ReturnType<typeof setup>) => wrapper.findAll('[aria-label="上一个分支"]')

describe('branch pager on a forked reply', () => {
  it('shows once at the end of a reply whose fork message has text and tool calls', () => {
    const wrapper = setup([
      { id: 1, role: 'user', content: 'go' },
      {
        id: 2,
        role: 'assistant',
        content: 'checking',
        model: 'm',
        branch: fork,
        tool_calls: [call('t1')],
      },
      result('t1'),
      { id: 4, role: 'assistant', content: '', model: 'm', tool_calls: [call('t2')] },
      result('t2'),
      { id: 6, role: 'assistant', content: 'done', model: 'm' },
    ])
    expect(pagers(wrapper)).toHaveLength(1)
    wrapper.unmount()
  })

  it('shows once when the fork message carries only tool calls', () => {
    const wrapper = setup([
      { id: 1, role: 'user', content: 'go' },
      { id: 2, role: 'assistant', content: '', model: 'm', branch: fork, tool_calls: [call('t1')] },
      result('t1'),
      { id: 4, role: 'assistant', content: 'done', model: 'm' },
    ])
    expect(pagers(wrapper)).toHaveLength(1)
    wrapper.unmount()
  })

  it('still shows on a forked plain text reply and on a forked user turn', () => {
    const wrapper = setup([
      { id: 1, role: 'user', content: 'go', branch: fork },
      { id: 2, role: 'assistant', content: 'hi', model: 'm', branch: fork },
    ])
    expect(pagers(wrapper)).toHaveLength(2)
    wrapper.unmount()
  })
})
