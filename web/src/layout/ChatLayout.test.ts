import { afterEach, describe, expect, it, vi } from 'vitest'
import { h, ref, type Ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import type { Conversation, Message } from '@/features/chat/types'

// Opening a terminal reads its container over the network first; the layout has no
// part in that. Hoisted, so every import of the store sees it, also after resetModules
// (a vi.doMock registered per test did not always reach the store).
vi.mock('@/features/container-terminal/api/terminalApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/container-terminal/api/terminalApi')>()),
  preflightTerminal: async () => {},
}))

const setupMocks = (
  mobile = false,
  initialConversation: string | null = 'c-1',
  reducedMotion = false
) => {
  if (mobile) {
    const media = window.matchMedia('(max-width: 767.98px)')
    vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
      ...media,
      media: query,
      matches:
        query === '(max-width: 767.98px)' ||
        (reducedMotion && query === '(prefers-reduced-motion: reduce)'),
    }))
  }
  const activeConversationId = ref<string | null>(null)
  const conversations = ref<Conversation[]>([
    {
      id: 'c-1',
      title: 'Restored conversation',
      updatedAt: 1,
      unreadCount: 0,
    },
  ])
  const messages = ref<Record<string, Message[]>>({
    'c-1': [
      {
        id: 'm-1',
        conversationId: 'c-1',
        role: 'assistant',
        content: 'loaded message',
        timestamp: 1,
        status: 'sent',
      },
    ],
  })
  const isLoadingMessages = ref(false)
  const isSettings = ref(false)
  const isDestination = ref(false)
  const openConversation = vi.fn((id: string) => {
    activeConversationId.value = id
  })
  const createConversation = vi.fn(() => {
    activeConversationId.value = 'local-new'
  })
  const sidebarView = ref<'conversations' | 'cloud-space' | 'containers'>('conversations')
  const setSidebarView = vi.fn((view: 'conversations' | 'cloud-space' | 'containers') => {
    sidebarView.value = view
  })
  const cloudSpace = ref(false)
  const sandboxes = ref<string[]>([])
  const state = {
    activeConversationId,
    showChatSidebar: ref(true),
    sidebarView,
    setSidebarView,
    cloudSpace,
    sandboxes,
    loadCapabilities: vi.fn(async () => {}),
    conversations,
    messages,
    isLoadingMessages,
    isSettings,
    isDestination,
    leaveDestination: vi.fn<() => Promise<unknown>>(async () => undefined),
    settingsSection: ref(''),
    nativeTraversal: ref(false),
    openConversation,
    navigateBack: vi.fn(() => {
      activeConversationId.value = null
    }),
    createConversation,
    selectConversation: vi.fn((id: string) => {
      activeConversationId.value = id
    }),
    loadCatalog: vi.fn(async () => {}),
    loadProviders: vi.fn(async () => {}),
    loadOfficialChannels: vi.fn(async () => {}),
    loadRequestFormats: vi.fn(async () => {}),
    idle: [] as Array<() => void>,
    historyLayers: {} as Record<string, { open: Readonly<Ref<boolean>>; close: () => void }>,
  }

  vi.doMock('@/shared/stores/capabilitiesStore', () => ({
    useCapabilitiesStore: () => ({
      get cloudSpace() {
        return state.cloudSpace.value
      },
      get sandboxes() {
        return state.sandboxes.value
      },
      load: state.loadCapabilities,
    }),
  }))

  vi.doMock('@/features/provider', () => ({
    useModelCatalogStore: () => ({
      syncing: false,
      loadFromApi: state.loadCatalog,
    }),
    useProviderStore: () => ({
      syncing: false,
      loadFromApi: state.loadProviders,
      loadRequestFormats: state.loadRequestFormats,
    }),
    useOfficialChannelStore: () => ({
      loadFromApi: state.loadOfficialChannels,
    }),
  }))

  vi.doMock('@/shared/composables/useDestinationNav', () => ({
    useDestinationNav: () => ({
      isSettings: state.isSettings,
      isDestination: state.isDestination,
      settingsSection: state.settingsSection,
      settingsSub: ref([]),
      leaveDestination: state.leaveDestination,
      toggleSettings: vi.fn(),
      goToSettings: vi.fn(),
      leaveSettingsSection: vi.fn(),
    }),
  }))

  // Idle work runs only when a test runs it.
  vi.doMock('@/shared/lib/mermaidLoader', async (importOriginal) => ({
    ...(await importOriginal<typeof import('@/shared/lib/mermaidLoader')>()),
    whenIdle: (task: () => void) => state.idle.push(task),
  }))

  vi.doMock('@/shared/composables/useNativeTraversal', () => ({
    useNativeTraversal: () => state.nativeTraversal,
  }))

  vi.doMock('@/shared/composables/useHistoryLayer', () => ({
    useHistoryLayer: (key: string, open: Readonly<Ref<boolean>>, close: () => void) => {
      state.historyLayers[key] = { open, close }
    },
  }))

  vi.doMock('@/features/chat', () => ({
    useChatShell: () => ({
      conversations: state.conversations,
      messages: state.messages,
      displayMessages: (id: string) => state.messages.value[id],
      activeConversationId: state.activeConversationId,
      isLoadingMessages: state.isLoadingMessages,
      sendMessage: vi.fn(),
      regenerateMessage: vi.fn(),
      createConversation: state.createConversation,
      selectConversation: state.selectConversation,
      isConversationStreaming: vi.fn(() => false),
      isConversationRunning: vi.fn(() => false),
      stopStreaming: vi.fn(),
      showChatSidebar: state.showChatSidebar,
      sidebarView: state.sidebarView,
      setSidebarView: state.setSidebarView,
      activityFeed: { state: ref('live'), sync: vi.fn(async () => {}) },
    }),
    useSidebarResize: () => ({
      sidebarWidth: ref(344),
      isDragging: ref(false),
      setContainer: vi.fn(),
      onPointerDown: vi.fn(),
      nudgeWidth: vi.fn(),
      toggleCollapse: vi.fn(),
      hidden: ref(false),
    }),
  }))

  vi.doMock('@/features/chat/composables/useConversationRoute', () => ({
    useConversationRoute: (
      _activeConversationId: Ref<string | null>,
      selectConversation: (id: string) => void
    ) => {
      if (initialConversation) selectConversation(initialConversation)
      return {
        openConversation: state.openConversation,
        goBack: state.navigateBack,
      }
    },
  }))

  return state
}

const makeStub = (name: string) => ({
  name,
  setup() {
    return () => h('div')
  },
})

const ChatSidebarCreateStub = {
  name: 'ChatSidebar',
  emits: ['create'],
  setup(_props: unknown, { emit }: { emit: (event: 'create') => void }) {
    return () =>
      h(
        'button',
        {
          'data-testid': 'new-chat',
          onClick: () => emit('create'),
        },
        'new'
      )
  },
}

const ChatCardStub = {
  name: 'ChatCard',
  emits: ['back'],
  props: {
    conversationId: String,
    historyLoading: Boolean,
    conversationTitle: String,
    messages: {
      type: Array,
      default: () => [],
    },
  },
  setup(props: {
    conversationId?: string
    conversationTitle?: string
    messages?: unknown[]
    historyLoading?: boolean
  }) {
    return () =>
      h('section', {
        'data-testid': 'chat-card',
        'data-conversation-id': props.conversationId,
        'data-title': props.conversationTitle,
        'data-history-loading': String(!!props.historyLoading),
        'data-message-count': String((props.messages ?? []).length),
      })
  },
}

describe('ChatLayout', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.resetModules()
    vi.clearAllMocks()
  })

  it('prepares the initial mobile sheet offscreen and reuses its card and navigation', async () => {
    const state = setupMocks(true, null)
    const ChatLayout = (await import('./ChatLayout.vue')).default
    const wrapper = mount(ChatLayout, {
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: makeStub('ChatSidebar'),
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()
    const sheet = wrapper.get('.conversation-sheet').element
    const card = wrapper.get('[data-testid="chat-card"]').element
    const nav = wrapper.get('.mobile-nav-shell').element
    const list = wrapper.findComponent({ name: 'ChatSidebar' }).element
    state.isSettings.value = true
    state.isDestination.value = true
    await flushPromises()
    expect(wrapper.findComponent({ name: 'ChatSidebar' }).element).toBe(list)
    expect((list as HTMLElement).style.display).toBe('none')
    state.isSettings.value = false
    state.isDestination.value = false
    await flushPromises()
    expect(wrapper.findComponent({ name: 'ChatSidebar' }).element).toBe(list)
    expect((list as HTMLElement).style.display).not.toBe('none')
    expect(wrapper.find('.mobile-sheet-parked').exists()).toBe(true)
    expect(wrapper.find('.conversation-resume').exists()).toBe(false)
    expect(wrapper.get('.conversation-sheet').attributes('inert')).toBeDefined()

    state.openConversation('c-1')
    await flushPromises()
    expect(wrapper.find('.mobile-sheet-parked').exists()).toBe(false)
    expect(wrapper.get('.conversation-sheet').element).toBe(sheet)
    expect(wrapper.get('[data-testid="chat-card"]').element).toBe(card)
    expect(wrapper.get('.mobile-nav-shell').element).toBe(nav)
    // Hiding a conversation's nav must preserve its rendered offscreen origin.
    expect((nav as HTMLElement).style.display).not.toBe('none')
    expect(nav.classList.contains('mobile-nav-hidden')).toBe(true)
    expect(nav.hasAttribute('inert')).toBe(true)
    expect(nav.getAttribute('aria-hidden')).toBe('true')
    // Rendering the first history waits for the lightweight sheet to arrive.
    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-message-count')).toBe('0')
    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-history-loading')).toBe('true')
    expect(wrapper.find('.mobile-message-list').exists()).toBe(false)
    await wrapper
      .get('.conversation-sheet')
      .trigger('transitionend', { propertyName: 'border-radius' })
    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-message-count')).toBe('0')
    await wrapper.get('.conversation-sheet').trigger('transitionend', { propertyName: 'transform' })
    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-message-count')).toBe('1')
    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-history-loading')).toBe(
      'false'
    )
    expect(wrapper.find('.mobile-message-list').exists()).toBe(true)

    // Edge-swipe back: the router flags the traversal before the route clears the id.
    state.nativeTraversal.value = true
    state.activeConversationId.value = null
    await flushPromises()
    expect(wrapper.find('.mobile-list-revealed').exists()).toBe(true)
    expect(wrapper.get('[data-testid="chat-card"]').element).toBe(card)
    expect(wrapper.get('.mobile-nav-shell').element).toBe(nav)
    expect((nav as HTMLElement).style.display).not.toBe('none')
    expect(nav.classList.contains('mobile-nav-hidden')).toBe(false)
    expect(nav.hasAttribute('inert')).toBe(false)
    expect(nav.hasAttribute('aria-hidden')).toBe(false)
    expect(nav.classList.contains('mobile-nav-instant')).toBe(true)
    wrapper.unmount()
  })

  it.each([false, true])(
    'settles the first sheet when back interrupts entry (reduced motion: %s)',
    async (reducedMotion) => {
      const state = setupMocks(true, null, reducedMotion)
      const ChatLayout = (await import('./ChatLayout.vue')).default
      const wrapper = mount(ChatLayout, {
        global: {
          stubs: {
            ChatCard: ChatCardStub,
            ChatSidebar: makeStub('ChatSidebar'),
            CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
            ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
            SidebarNavBar: makeStub('SidebarNavBar'),
            SettingsList: makeStub('SettingsList'),
            SettingsView: makeStub('SettingsView'),
          },
        },
      })
      await flushPromises()
      state.openConversation('c-1')
      await flushPromises()
      if (reducedMotion) {
        expect(wrapper.get('[data-testid="chat-card"]').attributes('data-message-count')).toBe('1')
        expect(wrapper.find('.mobile-message-list').exists()).toBe(true)
      }
      state.activeConversationId.value = null
      await flushPromises()
      expect(wrapper.find('.mobile-list-revealed').exists()).toBe(true)
      expect(wrapper.find('.mobile-message-list').exists()).toBe(true)
      expect(wrapper.get('[data-testid="chat-card"]').attributes('data-history-loading')).toBe(
        'false'
      )
      wrapper.unmount()
    }
  )

  it('starts button-back motion before the browser completes history navigation', async () => {
    const state = setupMocks(true)
    state.navigateBack.mockImplementation(() => {})
    const frames: FrameRequestCallback[] = []
    const raf = vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
      frames.push(callback)
      return frames.length
    })
    const ChatLayout = (await import('./ChatLayout.vue')).default
    const wrapper = mount(ChatLayout, {
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: makeStub('ChatSidebar'),
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()
    wrapper.findComponent(ChatCardStub).vm.$emit('back')
    await flushPromises()
    expect(state.navigateBack).toHaveBeenCalledOnce()
    expect(state.activeConversationId.value).toBe('c-1')
    expect(wrapper.find('.mobile-list-revealed').exists()).toBe(true)
    expect(wrapper.find('.mobile-native-back').exists()).toBe(false)
    expect(wrapper.get('.mobile-nav-shell').classes()).not.toContain('mobile-nav-instant')
    expect(wrapper.get('.mobile-nav-shell').classes()).toContain('mobile-nav-hidden')
    frames.shift()?.(16)
    await flushPromises()
    expect(wrapper.get('.mobile-nav-shell').classes()).toContain('mobile-nav-hidden')
    frames.shift()?.(32)
    await flushPromises()
    expect(wrapper.get('.mobile-nav-shell').classes()).not.toContain('mobile-nav-hidden')

    // Delayed popstate finishes without replaying or reversing the slide.
    state.activeConversationId.value = null
    await flushPromises()
    expect(wrapper.find('.mobile-list-revealed').exists()).toBe(true)
    expect(wrapper.find('.mobile-native-back').exists()).toBe(false)
    expect(wrapper.get('.mobile-nav-shell').classes()).not.toContain('mobile-nav-instant')
    expect(wrapper.get('.mobile-nav-shell').classes()).not.toContain('mobile-nav-hidden')
    raf.mockRestore()
    wrapper.unmount()
  })

  describe('leaving a mobile settings section', () => {
    const mountInSection = async () => {
      const state = setupMocks(true, null)
      state.isSettings.value = true
      state.isDestination.value = true
      state.settingsSection.value = 'display'
      const ChatLayout = (await import('./ChatLayout.vue')).default
      const wrapper = mount(ChatLayout, {
        global: {
          stubs: {
            ChatCard: ChatCardStub,
            ChatSidebar: makeStub('ChatSidebar'),
            CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
            ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
            SidebarNavBar: makeStub('SidebarNavBar'),
            SettingsList: makeStub('SettingsList'),
            SettingsView: makeStub('SettingsView'),
          },
        },
      })
      await flushPromises()
      expect(wrapper.get('.mobile-nav-shell').classes()).toContain('mobile-nav-hidden')
      return { state, wrapper }
    }

    it('lands on the settings list without replaying motion after an edge swipe', async () => {
      const { state, wrapper } = await mountInSection()
      state.nativeTraversal.value = true
      state.settingsSection.value = ''
      await flushPromises()
      const nav = wrapper.get('.mobile-nav-shell')
      expect(nav.classes()).not.toContain('mobile-nav-hidden')
      expect(nav.classes()).toContain('mobile-nav-instant')
      expect(wrapper.get('.file-preview-track').classes()).toContain('transition-none')
      wrapper.unmount()
    })

    it('keeps the animated reveal for the in-app back button', async () => {
      const frames: FrameRequestCallback[] = []
      const raf = vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
        frames.push(callback)
        return frames.length
      })
      const { state, wrapper } = await mountInSection()
      state.settingsSection.value = ''
      await flushPromises()
      const nav = wrapper.get('.mobile-nav-shell')
      expect(nav.classes()).not.toContain('mobile-nav-instant')
      expect(nav.classes()).toContain('mobile-nav-hidden')
      expect(wrapper.get('.file-preview-track').classes()).toContain('transition-transform')
      for (let i = 0; i < 2; i++) {
        frames.splice(0).forEach((frame) => frame(16 * (i + 1)))
        await flushPromises()
      }
      expect(nav.classes()).not.toContain('mobile-nav-hidden')
      raf.mockRestore()
      wrapper.unmount()
    })
  })

  it('keeps the mobile conversation mounted beside the list and restores it on tap', async () => {
    vi.useFakeTimers()
    const state = setupMocks(true)
    const ChatLayout = (await import('./ChatLayout.vue')).default
    const wrapper = mount(ChatLayout, {
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: makeStub('ChatSidebar'),
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()
    const card = wrapper.get('[data-testid="chat-card"]').element
    expect(wrapper.get('.sidebar-container').attributes('inert')).toBeDefined()

    // A native browser back updates the active route without invoking the button.
    state.activeConversationId.value = null
    await flushPromises()
    await vi.advanceTimersByTimeAsync(500)
    expect(wrapper.find('.mobile-list-revealed').exists()).toBe(true)
    expect(wrapper.get('[data-testid="chat-card"]').element).toBe(card)
    expect(wrapper.get('.conversation-content').attributes('inert')).toBeDefined()
    expect(wrapper.get('.sidebar-container').attributes('inert')).toBeUndefined()

    await wrapper.get('[aria-label="回到当前对话"]').trigger('click')
    expect(state.openConversation).toHaveBeenCalledWith('c-1')
    expect(wrapper.find('.mobile-list-revealed').exists()).toBe(false)
    expect(wrapper.get('[data-testid="chat-card"]').element).toBe(card)
    expect(wrapper.get('.conversation-content').attributes('inert')).toBeUndefined()

    state.activeConversationId.value = null
    state.isDestination.value = true
    state.isSettings.value = true
    await flushPromises()
    expect(wrapper.get('[data-testid="chat-card"]').element).toBe(card)
    expect(wrapper.find('.conversation-resume').exists()).toBe(false)
    expect(wrapper.find('.mobile-sheet-parked').exists()).toBe(true)
    expect(wrapper.get('.conversation-sheet').attributes('inert')).toBeDefined()

    state.settingsSection.value = 'display'
    await flushPromises()
    expect(wrapper.find('.conversation-resume').exists()).toBe(false)
    expect(wrapper.find('.mobile-conversation-stack').exists()).toBe(false)

    const settings = wrapper.findComponent({ name: 'SettingsView' }).element
    state.settingsSection.value = ''
    await flushPromises()
    // Preserve the outgoing page AND its section while the list slides back in.
    expect(wrapper.findComponent({ name: 'SettingsView' }).element).toBe(settings)
    expect(wrapper.findComponent({ name: 'SettingsView' }).attributes('retained-section')).toBe(
      'display'
    )
    expect(wrapper.find('[data-testid="chat-card"]').exists()).toBe(false)
    expect(wrapper.find('.mobile-conversation-stack').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(150)
    expect(wrapper.find('[data-testid="chat-card"]').exists()).toBe(false)
    await wrapper.get('.file-preview-track').trigger('transitionend', { propertyName: 'translate' })
    expect(wrapper.findComponent({ name: 'SettingsView' }).exists()).toBe(false)
    expect(wrapper.find('.mobile-sheet-parked.mobile-native-back').exists()).toBe(true)
    expect(wrapper.find('[data-testid="chat-card"]').exists()).toBe(true)

    // Re-entering a section cancels the old exit timer instead of unmounting it later.
    state.settingsSection.value = 'display'
    await flushPromises()
    state.settingsSection.value = ''
    await flushPromises()
    state.settingsSection.value = 'models'
    await flushPromises()
    await vi.advanceTimersByTimeAsync(400)
    expect(wrapper.findComponent({ name: 'SettingsView' }).exists()).toBe(true)
    expect(
      wrapper.findComponent({ name: 'SettingsView' }).attributes('retained-section')
    ).toBeUndefined()
    expect(wrapper.find('[data-testid="chat-card"]').exists()).toBe(false)

    // A missing transition event still releases the outgoing page (its fallback outlasts
    // the layout spring's slide).
    state.settingsSection.value = ''
    await flushPromises()
    await vi.advanceTimersByTimeAsync(500)
    expect(wrapper.findComponent({ name: 'SettingsView' }).exists()).toBe(false)
    expect(wrapper.find('.mobile-sheet-parked').exists()).toBe(true)
    wrapper.unmount()
  })

  describe('the conversation parked beside the mobile list', () => {
    afterEach(() => vi.restoreAllMocks())
    // Open c-1, then leave it for the list with the peek off so the card parks offscreen.
    const parkFrom = async ({ native }: { native: boolean }) => {
      vi.useFakeTimers()
      const state = setupMocks(true)
      const { usePreferenceStore } = await import('@/shared/stores/preferenceStore')
      usePreferenceStore().setConversationPeek(false)
      const frames: FrameRequestCallback[] = []
      vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
        frames.push(callback)
        return frames.length
      })
      const ChatLayout = (await import('./ChatLayout.vue')).default
      const wrapper = mount(ChatLayout, {
        global: {
          stubs: {
            ChatCard: ChatCardStub,
            ChatSidebar: makeStub('ChatSidebar'),
            CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
            ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
            SidebarNavBar: makeStub('SidebarNavBar'),
            SettingsList: makeStub('SettingsList'),
            SettingsView: makeStub('SettingsView'),
          },
        },
      })
      await flushPromises()
      const sheet = wrapper.get('.conversation-sheet')
      await sheet.trigger('transitionend', { propertyName: 'transform' })
      frames.splice(0)
      state.nativeTraversal.value = native
      state.activeConversationId.value = null
      await flushPromises()
      const frame = async () => {
        frames.splice(0).forEach((callback) => callback(0))
        await flushPromises()
      }
      const hidden = () =>
        (wrapper.get('.conversation-content').element as HTMLElement).style.display === 'none'
      return { state, wrapper, sheet, frame, hidden }
    }

    it('keeps the card rendered while it slides away, then drops it', async () => {
      const { wrapper, sheet, hidden } = await parkFrom({ native: false })
      expect(wrapper.find('.mobile-sheet-parked').exists()).toBe(true)
      expect(hidden()).toBe(false)
      await sheet.trigger('transitionend', { propertyName: 'background-color' })
      expect(hidden()).toBe(false)
      await sheet.trigger('transitionend', { propertyName: 'transform' })
      expect(hidden()).toBe(true)
      wrapper.unmount()
    })

    it('drops it even when the slide never reports its end', async () => {
      const { wrapper, hidden } = await parkFrom({ native: false })
      await vi.advanceTimersByTimeAsync(999)
      expect(hidden()).toBe(false)
      await vi.advanceTimersByTimeAsync(1)
      expect(hidden()).toBe(true)
      wrapper.unmount()
    })

    it('keeps the card for the first live frame after an edge swipe', async () => {
      const { wrapper, frame, hidden } = await parkFrom({ native: true })
      // That frame is measured against the list snapshot recorded on leaving.
      expect(hidden()).toBe(false)
      await frame()
      expect(hidden()).toBe(false)
      await frame()
      expect(hidden()).toBe(true)
      wrapper.unmount()
    })

    it('renders it again in the same frame the card is reopened', async () => {
      const { state, wrapper, sheet, hidden } = await parkFrom({ native: false })
      await sheet.trigger('transitionend', { propertyName: 'transform' })
      expect(hidden()).toBe(true)
      state.openConversation('c-1')
      await flushPromises()
      expect(wrapper.find('.mobile-sheet-parked').exists()).toBe(false)
      expect(hidden()).toBe(false)
      wrapper.unmount()
    })

    it('never drops a card that peeks beside the list', async () => {
      vi.useFakeTimers()
      const state = setupMocks(true)
      const ChatLayout = (await import('./ChatLayout.vue')).default
      const wrapper = mount(ChatLayout, {
        global: {
          stubs: {
            ChatCard: ChatCardStub,
            ChatSidebar: makeStub('ChatSidebar'),
            CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
            ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
            SidebarNavBar: makeStub('SidebarNavBar'),
            SettingsList: makeStub('SettingsList'),
            SettingsView: makeStub('SettingsView'),
          },
        },
      })
      await flushPromises()
      state.activeConversationId.value = null
      await flushPromises()
      await vi.advanceTimersByTimeAsync(2000)
      expect(wrapper.find('.mobile-list-revealed').exists()).toBe(true)
      expect((wrapper.get('.conversation-content').element as HTMLElement).style.display).not.toBe(
        'none'
      )
      wrapper.unmount()
    })
  })

  it('with the peek turned off, back to the list parks the conversation and gives the list its full width', async () => {
    vi.useFakeTimers()
    const state = setupMocks(true)
    const { usePreferenceStore } = await import('@/shared/stores/preferenceStore')
    usePreferenceStore().setConversationPeek(false)
    const ChatLayout = (await import('./ChatLayout.vue')).default
    const wrapper = mount(ChatLayout, {
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: makeStub('ChatSidebar'),
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()
    await wrapper.get('.conversation-sheet').trigger('transitionend', { propertyName: 'transform' })
    const card = wrapper.get('[data-testid="chat-card"]').element
    expect(wrapper.find('.mobile-message-list').exists()).toBe(false)

    state.activeConversationId.value = null
    await flushPromises()
    await vi.advanceTimersByTimeAsync(500)
    expect(wrapper.find('.mobile-list-revealed').exists()).toBe(false)
    expect(wrapper.find('.mobile-sheet-parked').exists()).toBe(true)
    expect(wrapper.find('.conversation-resume').exists()).toBe(false)
    expect(wrapper.find('.mobile-message-list').exists()).toBe(false)
    // Still mounted offscreen, so reopening it is instant.
    expect(wrapper.get('[data-testid="chat-card"]').element).toBe(card)
    expect(wrapper.get('.conversation-sheet').attributes('inert')).toBeDefined()
    wrapper.unmount()
  })

  it('renders the active conversation when route sync selects it during setup', async () => {
    const state = setupMocks()
    const ChatLayout = (await import('./ChatLayout.vue')).default

    const wrapper = mount(ChatLayout, {
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: makeStub('ChatSidebar'),
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsPanel: makeStub('SettingsPanel'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()

    const chatCard = wrapper.get('[data-testid="chat-card"]')
    expect(chatCard.attributes('data-conversation-id')).toBe('c-1')
    expect(chatCard.attributes('data-title')).toBe('Restored conversation')
    expect(chatCard.attributes('data-message-count')).toBe('1')
    expect(state.activeConversationId.value).toBe('c-1')
  })

  it('shows a spinner while uncached conversation history is loading', async () => {
    const state = setupMocks()
    state.messages.value = {}
    state.isLoadingMessages.value = true
    const ChatLayout = (await import('./ChatLayout.vue')).default

    const wrapper = mount(ChatLayout, {
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: makeStub('ChatSidebar'),
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsPanel: makeStub('SettingsPanel'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-history-loading')).toBe('true')

    state.messages.value['c-1'] = [
      {
        id: 'm-loaded',
        conversationId: 'c-1',
        role: 'assistant',
        content: 'history loaded',
        timestamp: 2,
        status: 'sent',
      },
    ]
    state.isLoadingMessages.value = false
    await flushPromises()

    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-history-loading')).toBe(
      'false'
    )
    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-message-count')).toBe('1')
  })

  it('keeps cached messages visible during a background history refresh', async () => {
    const state = setupMocks()
    state.isLoadingMessages.value = true
    const ChatLayout = (await import('./ChatLayout.vue')).default

    const wrapper = mount(ChatLayout, {
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: makeStub('ChatSidebar'),
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsPanel: makeStub('SettingsPanel'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-history-loading')).toBe('true')
    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-message-count')).toBe('1')
  })

  it('hides the spinner when an empty history request finishes', async () => {
    const state = setupMocks()
    state.messages.value = {}
    state.isLoadingMessages.value = true
    const ChatLayout = (await import('./ChatLayout.vue')).default

    const wrapper = mount(ChatLayout, {
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: makeStub('ChatSidebar'),
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsPanel: makeStub('SettingsPanel'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-history-loading')).toBe('true')

    state.isLoadingMessages.value = false
    await flushPromises()

    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-history-loading')).toBe(
      'false'
    )
    expect(wrapper.get('[data-testid="chat-card"]').attributes('data-message-count')).toBe('0')
  })

  it('on desktop the list widens over a closed conversation on the layout spring, then drops it', async () => {
    let now = 0
    let frames: FrameRequestCallback[] = []
    vi.spyOn(performance, 'now').mockImplementation(() => now)
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => frames.push(cb))
    vi.stubGlobal('cancelAnimationFrame', () => {})
    const step = () => {
      now += 1000 / 60
      const run = frames
      frames = []
      for (const cb of run) cb(now)
    }
    const state = setupMocks()
    const ChatLayout = (await import('./ChatLayout.vue')).default
    const wrapper = mount(ChatLayout, {
      attachTo: document.body,
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: makeStub('ChatSidebar'),
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()
    const sidebar = wrapper.get('.sidebar-container').element as HTMLElement
    // jsdom has no layout: the list is 344px beside the conversation, the row 1000px.
    Object.defineProperty(sidebar, 'offsetWidth', { configurable: true, get: () => 344 })
    Object.defineProperty(sidebar.parentElement!, 'clientWidth', {
      configurable: true,
      get: () => 1000,
    })
    state.activeConversationId.value = null
    await flushPromises()
    // The first frame still shows the list where it was; the conversation stays.
    expect(sidebar.style.width).toBe('344px')
    expect(wrapper.find('[data-testid="chat-card"]').attributes('data-conversation-id')).toBe('c-1')
    const widths: number[] = []
    for (let i = 0; i < 60 && frames.length; i++) {
      step()
      await flushPromises()
      if (sidebar.style.width) widths.push(parseFloat(sidebar.style.width))
    }
    // Widens without a jump and never past the row.
    expect(widths.length).toBeGreaterThan(5)
    for (let i = 1; i < widths.length; i++) {
      expect(widths[i]!).toBeGreaterThanOrEqual(widths[i - 1]!)
      expect(widths[i]! - widths[i - 1]!).toBeLessThan(1000 / 6)
    }
    expect(Math.max(...widths)).toBeLessThanOrEqual(1000)
    // At rest the list falls back to its own full width and the conversation is let go.
    expect(sidebar.style.width).toBe('')
    expect(wrapper.find('[data-testid="chat-card"]').exists()).toBe(false)
    wrapper.unmount()
    vi.unstubAllGlobals()
  })

  it('on desktop a list mode change mid-step carries on from where the list is', async () => {
    let now = 0
    let frames: FrameRequestCallback[] = []
    vi.spyOn(performance, 'now').mockImplementation(() => now)
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => frames.push(cb))
    vi.stubGlobal('cancelAnimationFrame', () => {})
    const step = () => {
      now += 1000 / 60
      const run = frames
      frames = []
      for (const cb of run) cb(now)
    }
    const state = setupMocks()
    state.activeConversationId.value = null
    const ChatLayout = (await import('./ChatLayout.vue')).default
    const wrapper = mount(ChatLayout, {
      attachTo: document.body,
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: makeStub('ChatSidebar'),
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()
    const sidebar = wrapper.get('.sidebar-container').element as HTMLElement
    // jsdom has no layout: the list fills the 1000px row, then narrows to its width.
    let shown = 1000
    Object.defineProperty(sidebar, 'offsetWidth', { configurable: true, get: () => shown })
    Object.defineProperty(sidebar.parentElement!, 'clientWidth', {
      configurable: true,
      get: () => 1000,
    })
    state.activeConversationId.value = 'c-1'
    await flushPromises()
    for (let i = 0; i < 6; i++) {
      step()
      await flushPromises()
    }
    const mid = parseFloat(sidebar.style.width)
    expect(mid).toBeLessThan(1000)
    shown = mid
    // The list changes mode again mid-step (collapsed to its icon rail): it bends from
    // the frame on screen, not from where the old offset lands on the new width.
    state.showChatSidebar.value = false
    await flushPromises()
    expect(parseFloat(sidebar.style.width)).toBeCloseTo(mid, 0)
    step()
    await flushPromises()
    expect(Math.abs(parseFloat(sidebar.style.width) - mid)).toBeLessThan(1000 / 6)
    wrapper.unmount()
    vi.unstubAllGlobals()
  })

  it('opens the newly created conversation from a settings destination', async () => {
    const state = setupMocks()
    state.isSettings.value = true
    state.isDestination.value = true
    const ChatLayout = (await import('./ChatLayout.vue')).default

    const wrapper = mount(ChatLayout, {
      global: {
        stubs: {
          ChatCard: ChatCardStub,
          ChatSidebar: ChatSidebarCreateStub,
          CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
          ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
          SidebarNavBar: makeStub('SidebarNavBar'),
          SettingsList: makeStub('SettingsList'),
          SettingsPanel: makeStub('SettingsPanel'),
          SettingsView: makeStub('SettingsView'),
        },
      },
    })
    await flushPromises()

    await wrapper.get('[data-testid="new-chat"]').trigger('click')
    await flushPromises()

    expect(state.createConversation).toHaveBeenCalledTimes(1)
    expect(state.openConversation).toHaveBeenCalledWith('local-new')
  })

  describe('back over the workspace', () => {
    const mountWorkspace = async (mobile: boolean) => {
      const state = setupMocks(mobile)
      const ChatLayout = (await import('./ChatLayout.vue')).default
      const { useFilePreviewStore } = await import('@/features/file-preview')
      const { useContainerTerminalStore } = await import('@/features/container-terminal')
      const wrapper = mount(ChatLayout, {
        global: {
          stubs: {
            ChatCard: ChatCardStub,
            ChatSidebar: makeStub('ChatSidebar'),
            SidebarNavBar: makeStub('SidebarNavBar'),
            FilePreviewPane: makeStub('FilePreviewPane'),
            ContainerTerminalPane: makeStub('ContainerTerminalPane'),
          },
        },
      })
      await flushPromises()
      const preview = useFilePreviewStore()
      const terminal = useContainerTerminalStore()
      const openFile = () =>
        preview.open({
          source: 'cloud-space',
          id: 'f-1',
          name: 'notes.bin',
          path: '/notes.bin',
          size: 1,
          contentType: 'application/octet-stream',
          previewKind: 'unsupported',
          previewable: false,
        })
      const openTerminal = () => terminal.open({ id: 'container-1', state: 'running' })
      const layer = state.historyLayers.workspace
      if (!layer) throw new Error('workspace history layer not registered')
      return { wrapper, layer, preview, terminal, openFile, openTerminal }
    }

    it.each([true, false])(
      'takes the layer for the file preview only on mobile (mobile: %s)',
      async (mobile) => {
        const { wrapper, layer, preview, openFile } = await mountWorkspace(mobile)
        expect(layer.open.value).toBe(false)
        await openFile()
        await flushPromises()
        expect(layer.open.value).toBe(mobile)
        if (mobile) {
          layer.close()
          await flushPromises()
          expect(preview.currentFile).toBeNull()
          expect(layer.open.value).toBe(false)
        }
        wrapper.unmount()
      }
    )

    it('closes the shown terminal tab on mobile', async () => {
      const { wrapper, layer, terminal, openTerminal } = await mountWorkspace(true)
      await openTerminal()
      await flushPromises()
      expect(layer.open.value).toBe(true)
      layer.close()
      await flushPromises()
      expect(terminal.hasTabs).toBe(false)
      expect(layer.open.value).toBe(false)
      wrapper.unmount()
    })

    it('closes the terminal first, then the preview it was opened over', async () => {
      const { wrapper, layer, preview, terminal, openFile, openTerminal } =
        await mountWorkspace(true)
      await openFile()
      await openTerminal()
      await flushPromises()
      expect(layer.open.value).toBe(true)

      layer.close()
      await flushPromises()
      expect(terminal.hasTabs).toBe(false)
      expect(preview.currentFile).not.toBeNull()
      expect(layer.open.value).toBe(true)

      layer.close()
      await flushPromises()
      expect(preview.currentFile).toBeNull()
      expect(layer.open.value).toBe(false)
      wrapper.unmount()
    })
  })

  it('loads the panes its first screen does not show only once idle, then shows them', async () => {
    const state = setupMocks()
    const panes: Record<string, string> = {
      SettingsView: '@/components/chat/SettingsView.vue',
      SettingsList: '@/components/chat/SettingsList.vue',
      CloudSpaceSidebar: '@/components/chat/CloudSpaceSidebar.vue',
      ContainerInspectorSidebar: '@/components/chat/ContainerInspectorSidebar.vue',
      FilePreviewPane: '@/components/file-preview/FilePreviewPane.vue',
      ContainerTerminalPane: '@/components/container-terminal/ContainerTerminalPane.vue',
    }
    const loaded: string[] = []
    for (const [name, path] of Object.entries(panes)) {
      vi.doMock(path, () => {
        loaded.push(name)
        return { __esModule: true, default: makeStub(name) }
      })
    }
    try {
      const ChatLayout = (await import('./ChatLayout.vue')).default
      const wrapper = mount(ChatLayout, {
        global: {
          stubs: {
            ChatCard: ChatCardStub,
            ChatSidebar: makeStub('ChatSidebar'),
            SidebarNavBar: makeStub('SidebarNavBar'),
          },
        },
      })
      await flushPromises()
      expect(wrapper.find('[data-testid="chat-card"]').exists()).toBe(true)
      expect(loaded).toEqual([])

      state.idle.forEach((task) => task())
      await flushPromises()
      expect(loaded.sort()).toEqual(Object.keys(panes).sort())

      state.isSettings.value = true
      state.isDestination.value = true
      await flushPromises()
      expect(wrapper.findComponent({ name: 'SettingsView' }).exists()).toBe(true)
      wrapper.unmount()
    } finally {
      for (const path of Object.values(panes)) vi.doUnmock(path)
    }
  })

  describe('deployment capability gating for cloud space and containers', () => {
    it('hides cloud space and containers until capabilities enable them, and loads capabilities on mount', async () => {
      const state = setupMocks()
      const ChatLayout = (await import('./ChatLayout.vue')).default
      const wrapper = mount(ChatLayout, {
        global: {
          stubs: {
            ChatCard: ChatCardStub,
            ChatSidebar: makeStub('ChatSidebar'),
            CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
            ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
            SettingsList: makeStub('SettingsList'),
            SettingsView: makeStub('SettingsView'),
          },
        },
      })
      await flushPromises()

      expect(state.loadCapabilities).toHaveBeenCalledTimes(1)

      const desktopNav = wrapper.get('nav[aria-label="主导航"]')
      expect(desktopNav.findAll('button').map((b) => b.attributes('title'))).toEqual([
        '消息',
        '设置',
      ])
      expect(wrapper.findComponent({ name: 'CloudSpaceSidebar' }).exists()).toBe(false)
      expect(wrapper.findComponent({ name: 'ContainerInspectorSidebar' }).exists()).toBe(false)

      // Enable cloud space only (e.g., single server without Docker sandbox).
      state.cloudSpace.value = true
      state.sandboxes.value = []
      await flushPromises()
      expect(desktopNav.findAll('button').map((b) => b.attributes('title'))).toEqual([
        '消息',
        '云空间',
        '设置',
      ])

      await desktopNav.get('button[title="云空间"]').trigger('click')
      await flushPromises()
      expect(state.sidebarView.value).toBe('cloud-space')
      expect(wrapper.findComponent({ name: 'CloudSpaceSidebar' }).exists()).toBe(true)
      expect(wrapper.findComponent({ name: 'ContainerInspectorSidebar' }).exists()).toBe(false)

      // Enable containers too via deployment sandboxes.
      state.sandboxes.value = ['docker']
      await flushPromises()
      expect(desktopNav.findAll('button').map((b) => b.attributes('title'))).toEqual([
        '消息',
        '云空间',
        '容器',
        '设置',
      ])
      await desktopNav.get('button[title="容器"]').trigger('click')
      await flushPromises()
      expect(state.sidebarView.value).toBe('containers')
      expect(wrapper.findComponent({ name: 'ContainerInspectorSidebar' }).exists()).toBe(true)
      expect(wrapper.findComponent({ name: 'CloudSpaceSidebar' }).exists()).toBe(false)

      wrapper.unmount()
    })

    it('falls back to conversations and unmounts sidebars when an active optional view becomes unavailable', async () => {
      const state = setupMocks()
      state.cloudSpace.value = true
      state.sandboxes.value = ['docker']
      state.sidebarView.value = 'cloud-space'

      const ChatLayout = (await import('./ChatLayout.vue')).default
      const wrapper = mount(ChatLayout, {
        global: {
          stubs: {
            ChatCard: ChatCardStub,
            ChatSidebar: makeStub('ChatSidebar'),
            CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
            ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
            SettingsList: makeStub('SettingsList'),
            SettingsView: makeStub('SettingsView'),
          },
        },
      })
      await flushPromises()
      expect(wrapper.findComponent({ name: 'CloudSpaceSidebar' }).exists()).toBe(true)

      // Disabling cloud space falls back immediately to conversations.
      state.cloudSpace.value = false
      await flushPromises()
      expect(state.sidebarView.value).toBe('conversations')
      expect(wrapper.findComponent({ name: 'CloudSpaceSidebar' }).exists()).toBe(false)

      // Switch to containers, then empty sandboxes -> falls back to conversations.
      state.sidebarView.value = 'containers'
      await flushPromises()
      expect(wrapper.findComponent({ name: 'ContainerInspectorSidebar' }).exists()).toBe(true)

      state.sandboxes.value = []
      await flushPromises()
      expect(state.sidebarView.value).toBe('conversations')
      expect(wrapper.findComponent({ name: 'ContainerInspectorSidebar' }).exists()).toBe(false)

      wrapper.unmount()
    })

    it('keeps the previous sidebar view when leaving a destination is cancelled', async () => {
      const state = setupMocks()
      state.cloudSpace.value = true
      state.sandboxes.value = ['docker']
      state.isDestination.value = true
      state.isSettings.value = true
      state.sidebarView.value = 'cloud-space'
      state.leaveDestination.mockResolvedValueOnce(true)

      const ChatLayout = (await import('./ChatLayout.vue')).default
      const wrapper = mount(ChatLayout, {
        global: {
          stubs: {
            ChatCard: ChatCardStub,
            ChatSidebar: makeStub('ChatSidebar'),
            CloudSpaceSidebar: makeStub('CloudSpaceSidebar'),
            ContainerInspectorSidebar: makeStub('ContainerInspectorSidebar'),
            SettingsList: makeStub('SettingsList'),
            SettingsView: makeStub('SettingsView'),
          },
        },
      })
      await flushPromises()

      await wrapper.get('nav[aria-label="主导航"] button[title="容器"]').trigger('click')
      await flushPromises()

      expect(state.leaveDestination).toHaveBeenCalledTimes(1)
      expect(state.sidebarView.value).toBe('cloud-space')
      wrapper.unmount()
    })
  })
})
