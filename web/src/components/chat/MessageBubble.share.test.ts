import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import MessageBubble from './MessageBubble.vue'
import type { Message } from '@/features/chat'

vi.mock('@/shared/composables/useTheme', () => ({
  useTheme: () => ({ isDark: ref(false) }),
}))

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ getModelById: () => undefined }),
}))

vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const mdPreviewStub = {
  props: ['modelValue'],
  template: '<div class="md-editor"><p>{{ modelValue }}</p></div>',
}

const message = (role: Message['role']): Message => ({
  id: `${role}-1`,
  conversationId: 'c-1',
  role,
  content: 'hi',
  timestamp: 0,
})

function surfaceClasses(role: 'user' | 'assistant', themeOverride?: 'light' | 'dark') {
  setActivePinia(createPinia())
  const wrapper = mount(MessageBubble, {
    props: { message: message(role), isNew: false, themeOverride },
    global: { stubs: { MdPreview: mdPreviewStub } },
  })
  const classes = wrapper.get(`[data-message-surface="${role}"]`).classes()
  wrapper.unmount()
  return classes
}

// Requirement: an exported image paints each bubble by the same rule as the app, so the
// picture matches what was on screen in either export theme.
describe('shared image bubbles', () => {
  it.each(['user', 'assistant'] as const)('paints a shared %s bubble as the app does', (role) => {
    const inApp = surfaceClasses(role)
    expect(surfaceClasses(role, 'light')).toEqual(inApp)
    expect(surfaceClasses(role, 'dark')).toEqual(inApp)
  })
})
