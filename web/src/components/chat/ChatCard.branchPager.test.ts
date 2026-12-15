import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import { mapSessionMessages } from '@/features/chat/mappers/sessionMappers'
import { nativeRow, nativeToolResultRow } from '@/features/chat/__tests__/nativeRowFixture'
import type { NativeMessageRow, NativeSiblings } from '@/features/chat/wire'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const fork: NativeSiblings = {
  current: 1,
  total: 2,
  options: [
    { no: 2, branch_id: 's-a' },
    { no: 9, branch_id: 's-b' },
  ],
}
const call = (id: string) => ({ t: 'tool_call' as const, call: id, name: 'Bash', args: '{}' })
const result = (id: string): NativeMessageRow => nativeToolResultRow(id, 'ok')

const setup = (messages: NativeMessageRow[]) =>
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
      nativeRow({ no: 1, role: 'user', text: 'go' }),
      nativeRow({
        no: 2,
        role: 'assistant',
        parts: [{ t: 'text', text: 'checking' }, call('t1')],
        origin: { model: 'm' },
        siblings: fork,
      }),
      result('t1'),
      nativeRow({ no: 4, role: 'assistant', parts: [call('t2')], origin: { model: 'm' } }),
      result('t2'),
      nativeRow({ no: 6, role: 'assistant', text: 'done', origin: { model: 'm' } }),
    ])
    expect(pagers(wrapper)).toHaveLength(1)
    wrapper.unmount()
  })

  it('shows once when the fork message carries only tool calls', () => {
    const wrapper = setup([
      nativeRow({ no: 1, role: 'user', text: 'go' }),
      nativeRow({
        no: 2,
        role: 'assistant',
        parts: [call('t1')],
        origin: { model: 'm' },
        siblings: fork,
      }),
      result('t1'),
      nativeRow({ no: 4, role: 'assistant', text: 'done', origin: { model: 'm' } }),
    ])
    expect(pagers(wrapper)).toHaveLength(1)
    wrapper.unmount()
  })

  it.each(['assistant', 'user'] as const)(
    'clicks through the %s fork by branch id and disables the outer edges',
    async (role) => {
      const page = (current: number) =>
        nativeRow({
          role,
          no: fork.options[current - 1]?.no,
          text: 'branch',
          siblings: { ...fork, current },
        })
      const wrapper = setup([page(1)])
      const previous = () => wrapper.get<HTMLButtonElement>('[aria-label="上一个分支"]')
      const next = () => wrapper.get<HTMLButtonElement>('[aria-label="下一个分支"]')
      expect(previous().element.disabled).toBe(true)
      expect(next().element.disabled).toBe(false)
      await next().trigger('click')
      expect(wrapper.emitted('switch-branch')).toEqual([['s-b']])

      await wrapper.setProps({ messages: mapSessionMessages([page(2)], 'c') })
      expect(previous().element.disabled).toBe(false)
      expect(next().element.disabled).toBe(true)
      await previous().trigger('click')
      expect(wrapper.emitted('switch-branch')).toEqual([['s-b'], ['s-a']])
      wrapper.unmount()
    }
  )

  it('still shows on a forked plain text reply and on a forked user turn', () => {
    const wrapper = setup([
      nativeRow({ no: 1, role: 'user', text: 'go', siblings: fork }),
      nativeRow({ no: 2, role: 'assistant', text: 'hi', origin: { model: 'm' }, siblings: fork }),
    ])
    expect(pagers(wrapper)).toHaveLength(2)
    wrapper.unmount()
  })
})
