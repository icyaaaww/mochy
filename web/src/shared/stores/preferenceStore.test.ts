import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { readAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'

const installMatchMediaMock = (matches: boolean): void => {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: vi.fn().mockImplementation(() => ({
      matches,
      media: '(prefers-color-scheme: dark)',
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  })
}

describe('usePreferenceStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    document.documentElement.classList.remove('dark')
    document.getElementById('accent-preset')?.remove()
    document.head.innerHTML = '<meta name="theme-color" content="#000000" />'
    installMatchMediaMock(false)
  })

  it('defaults live tool expansion on and remembers an explicit opt-out', () => {
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.autoExpandStreamingTools).toBe(true)
    store.setAutoExpandStreamingTools(false)
    setActivePinia(createPinia())
    const reloaded = usePreferenceStore()
    reloaded.initTheme()
    expect(reloaded.autoExpandStreamingTools).toBe(false)
    reloaded.setAutoExpandStreamingTools(true)
    expect(readAppStorage('autoExpandStreamingTools')).toBe('true')
  })

  it('opens the session panel as tiles by default and restores a saved drawer choice', () => {
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.sessionPanelLayout).toBe('tiles')
    store.setSessionPanelLayout('drawer')
    setActivePinia(createPinia())
    const reloaded = usePreferenceStore()
    reloaded.initTheme()
    expect(reloaded.sessionPanelLayout).toBe('drawer')
    reloaded.setSessionPanelLayout('tiles')
    expect(readAppStorage('sessionPanelLayout')).toBe('tiles')
  })

  it('keeps system notifications off by default and restores this device’s choice', () => {
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.systemNotifications).toBe(false)
    store.setSystemNotifications(true)
    setActivePinia(createPinia())
    const reloaded = usePreferenceStore()
    reloaded.initTheme()
    expect(reloaded.systemNotifications).toBe(true)
    reloaded.setSystemNotifications(false)
    expect(readAppStorage('systemNotifications')).toBe('false')
  })

  it('reads an unknown stored session panel layout as tiles', () => {
    writeAppStorage('sessionPanelLayout', 'grid')
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.sessionPanelLayout).toBe('tiles')
  })

  it('defaults to avatar halos and restores the saved spinner choice', () => {
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.conversationRunningHalo).toBe(true)
    store.setConversationRunningHalo(false)
    setActivePinia(createPinia())
    const reloaded = usePreferenceStore()
    reloaded.initTheme()
    expect(reloaded.conversationRunningHalo).toBe(false)
    reloaded.setConversationRunningHalo(true)
    expect(readAppStorage('conversationRunningHalo')).toBe('true')
  })

  it('fades messages under the title bar by default and restores the saved choice', () => {
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.headerFade).toBe(true)
    store.setHeaderFade(false)
    setActivePinia(createPinia())
    const reloaded = usePreferenceStore()
    reloaded.initTheme()
    expect(reloaded.headerFade).toBe(false)
    reloaded.setHeaderFade(true)
    expect(readAppStorage('headerFade')).toBe('true')
  })

  it('peeks the open conversation by default and restores the saved choice', () => {
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.conversationPeek).toBe(true)
    store.setConversationPeek(false)
    setActivePinia(createPinia())
    const reloaded = usePreferenceStore()
    reloaded.initTheme()
    expect(reloaded.conversationPeek).toBe(false)
    reloaded.setConversationPeek(true)
    expect(readAppStorage('conversationPeek')).toBe('true')
  })

  it('lists sub-agent conversations by default and restores the saved choice', () => {
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.hideSubagentConversations).toBe(false)
    store.setHideSubagentConversations(true)
    setActivePinia(createPinia())
    const reloaded = usePreferenceStore()
    reloaded.initTheme()
    expect(reloaded.hideSubagentConversations).toBe(true)
  })

  it('initTheme 会按系统主题更新暗色状态', () => {
    installMatchMediaMock(true)
    localStorage.setItem('theme', 'system')

    const store = usePreferenceStore()
    store.initTheme()

    expect(store.theme).toBe('system')
    expect(store.isDark).toBe(true)
    expect(document.documentElement.classList.contains('dark')).toBe(true)
  })

  it('cycleTheme 会按顺序切换并持久化', () => {
    const store = usePreferenceStore()
    store.initTheme()

    store.cycleTheme()
    expect(store.theme).toBe('light')
    expect(readAppStorage('theme')).toBe('light')

    store.cycleTheme()
    expect(store.theme).toBe('dark')
    expect(store.isDark).toBe(true)
    expect(readAppStorage('theme')).toBe('dark')
  })
  it('defaults to the static violet palette without injecting styles', () => {
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.accentPreset).toBe('violet')
    expect(document.getElementById('accent-preset')).toBeNull()
    expect(document.querySelector('meta[name="theme-color"]')?.getAttribute('content')).toBe(
      '#eeeff3'
    )
  })

  it('injects a non-default preset, persists it and restores it on reload', () => {
    const store = usePreferenceStore()
    store.initTheme()
    store.setAccentPreset('pine')
    expect(readAppStorage('accentPreset')).toBe('pine')
    expect(document.getElementById('accent-preset')?.textContent).toContain('html:root')

    document.getElementById('accent-preset')?.remove()
    setActivePinia(createPinia())
    const reloaded = usePreferenceStore()
    reloaded.initTheme()
    expect(reloaded.accentPreset).toBe('pine')
    expect(document.querySelectorAll('#accent-preset')).toHaveLength(1)

    reloaded.setAccentPreset('violet')
    expect(document.getElementById('accent-preset')).toBeNull()
  })

  it('ignores an unknown stored preset', () => {
    localStorage.setItem('eino_flow_ui:v1:accent_preset', 'neon')
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.accentPreset).toBe('violet')
    expect(document.getElementById('accent-preset')).toBeNull()
  })

  it('keeps the status-bar color on the current scheme and preset', () => {
    const store = usePreferenceStore()
    store.initTheme()
    const meta = () => document.querySelector('meta[name="theme-color"]')?.getAttribute('content')
    store.setTheme('dark')
    expect(meta()).toBe('#0d0d0f')
    store.setAccentPreset('champagne')
    expect(meta()).toBe('#0f0d0b')
    store.setTheme('light')
    expect(meta()).toBe('#f2eeec')
  })
})
