import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

const apiMocks = vi.hoisted(() => ({
  getPreferences: vi.fn(),
  updatePreferences: vi.fn(),
  setRecordingConsent: vi.fn(),
}))
vi.mock('@/shared/api/preferencesApi', () => ({
  getPreferences: apiMocks.getPreferences,
  updatePreferences: apiMocks.updatePreferences,
}))
vi.mock('@/shared/experience/recorder', () => ({
  setRecordingConsent: apiMocks.setRecordingConsent,
}))

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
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
    vi.clearAllMocks()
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

  it('opens links to other sites in a new tab by default and restores this device’s choice', () => {
    const store = usePreferenceStore()
    store.initTheme()
    expect(store.openLinksInNewTab).toBe(true)
    store.setOpenLinksInNewTab(false)
    setActivePinia(createPinia())
    const reloaded = usePreferenceStore()
    reloaded.initTheme()
    expect(reloaded.openLinksInNewTab).toBe(false)
    reloaded.setOpenLinksInNewTab(true)
    expect(readAppStorage('openLinksInNewTab')).toBe('true')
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
      '#ededf1'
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
    expect(meta()).toBe('#0d0d0e')
    store.setAccentPreset('champagne')
    expect(meta()).toBe('#0e0d0c')
    store.setTheme('light')
    expect(meta()).toBe('#f0edea')
  })

  it('preserves confirmed consent when a partial load omits capture', async () => {
    const store = usePreferenceStore()
    apiMocks.updatePreferences.mockResolvedValueOnce({ experience_improvement_enabled: true })
    await store.setExperienceImprovementEnabled(true)
    expect(apiMocks.setRecordingConsent).toHaveBeenCalledWith(true)
    apiMocks.setRecordingConsent.mockClear()

    apiMocks.getPreferences.mockResolvedValue({
      memory_enabled: true,
      manual_channel_switch: true,
    })
    await expect(store.loadServerPreferences()).resolves.toBe(false)
    expect(store.memoryEnabled).toBe(true)
    expect(store.manualChannelSwitch).toBe(true)
    expect(store.experienceImprovementEnabled).toBe(true)
    expect(apiMocks.setRecordingConsent).not.toHaveBeenCalled()
  })

  it('reloads wildcard and individual topics independently', async () => {
    const store = usePreferenceStore()
    apiMocks.getPreferences.mockResolvedValueOnce({
      memory_enabled: true,
      experience_improvement_enabled: false,
      manual_channel_switch: true,
    })
    await expect(store.reloadPreferenceTopic('*')).resolves.toBe(true)
    expect(apiMocks.getPreferences).toHaveBeenCalledTimes(1)
    expect(store.memoryEnabled).toBe(true)
    expect(store.manualChannelSwitch).toBe(true)

    apiMocks.getPreferences.mockResolvedValueOnce({ memory_enabled: false })
    await expect(store.reloadPreferenceTopic('memory')).resolves.toBe(true)
    expect(apiMocks.getPreferences).toHaveBeenLastCalledWith('memory')
    expect(store.memoryEnabled).toBe(false)
    expect(store.manualChannelSwitch).toBe(true)
  })

  it('discards an in-flight load superseded by an account switch reset', async () => {
    const store = usePreferenceStore()
    let resolveLoad!: (value: {
      memory_enabled: boolean
      experience_improvement_enabled: boolean
      manual_channel_switch: boolean
    }) => void
    apiMocks.getPreferences.mockReturnValueOnce(
      new Promise((resolve) => {
        resolveLoad = resolve
      })
    )
    const loading = store.loadServerPreferences()
    store.resetServerPreferences()
    resolveLoad({
      memory_enabled: true,
      experience_improvement_enabled: true,
      manual_channel_switch: true,
    })
    await expect(loading).resolves.toBe(false)
    expect(store.memoryEnabled).toBe(false)
    expect(store.experienceImprovementEnabled).toBe(false)
    expect(store.manualChannelSwitch).toBe(false)
  })

  it('ignores a stale in-flight load after consent revocation while applying other topics', async () => {
    const store = usePreferenceStore()
    apiMocks.updatePreferences.mockResolvedValueOnce({ experience_improvement_enabled: true })
    await store.setExperienceImprovementEnabled(true)
    apiMocks.setRecordingConsent.mockClear()

    let resolveLoad!: (value: {
      memory_enabled: boolean
      experience_improvement_enabled: boolean
      manual_channel_switch: boolean
    }) => void
    apiMocks.getPreferences.mockReturnValueOnce(
      new Promise((resolve) => {
        resolveLoad = resolve
      })
    )
    apiMocks.updatePreferences.mockResolvedValueOnce({
      experience_improvement_enabled: false,
    })

    const loading = store.loadServerPreferences()
    await store.setExperienceImprovementEnabled(false)
    expect(store.experienceImprovementEnabled).toBe(false)
    expect(apiMocks.setRecordingConsent).toHaveBeenLastCalledWith(false)
    apiMocks.setRecordingConsent.mockClear()

    resolveLoad({
      memory_enabled: true,
      experience_improvement_enabled: true,
      manual_channel_switch: true,
    })
    await expect(loading).resolves.toBe(false)
    expect(store.experienceImprovementEnabled).toBe(false)
    expect(apiMocks.setRecordingConsent).not.toHaveBeenCalled()
    expect(store.memoryEnabled).toBe(true)
    expect(store.manualChannelSwitch).toBe(true)
  })

  it('ignores a topic reload started while a consent revocation write is in flight', async () => {
    const store = usePreferenceStore()
    apiMocks.updatePreferences.mockResolvedValueOnce({ experience_improvement_enabled: true })
    await store.setExperienceImprovementEnabled(true)
    apiMocks.setRecordingConsent.mockClear()

    let resolvePut!: (value: { experience_improvement_enabled: boolean }) => void
    apiMocks.updatePreferences.mockReturnValueOnce(
      new Promise((resolve) => {
        resolvePut = resolve
      })
    )
    let resolveReload!: (value: { experience_improvement_enabled: boolean }) => void
    apiMocks.getPreferences.mockReturnValueOnce(
      new Promise((resolve) => {
        resolveReload = resolve
      })
    )

    const revoking = store.setExperienceImprovementEnabled(false)
    const reloading = store.reloadPreferenceTopic('capture')

    // Reload returns stale true while PUT is still in flight: must be dropped.
    resolveReload({ experience_improvement_enabled: true })
    await expect(reloading).resolves.toBe(false)
    expect(apiMocks.setRecordingConsent).not.toHaveBeenCalled()

    // Now PUT finishes and confirms false.
    resolvePut({ experience_improvement_enabled: false })
    await revoking
    expect(store.experienceImprovementEnabled).toBe(false)
    expect(apiMocks.setRecordingConsent).toHaveBeenCalledWith(false)
  })

  it('ignores an out-of-order older write superseded by a newer consent revocation', async () => {
    const store = usePreferenceStore()
    let resolveEnable!: (value: { experience_improvement_enabled: boolean }) => void
    let resolveDisable!: (value: { experience_improvement_enabled: boolean }) => void
    apiMocks.updatePreferences
      .mockReturnValueOnce(
        new Promise((resolve) => {
          resolveEnable = resolve
        })
      )
      .mockReturnValueOnce(
        new Promise((resolve) => {
          resolveDisable = resolve
        })
      )

    const enable = store.setExperienceImprovementEnabled(true)
    const disable = store.setExperienceImprovementEnabled(false)

    resolveDisable({ experience_improvement_enabled: false })
    await disable
    expect(store.experienceImprovementEnabled).toBe(false)
    apiMocks.setRecordingConsent.mockClear()

    resolveEnable({ experience_improvement_enabled: true })
    await enable
    expect(store.experienceImprovementEnabled).toBe(false)
    expect(apiMocks.setRecordingConsent).not.toHaveBeenCalled()
  })

  it('drops a read started while an older superseded write was still in flight', async () => {
    const store = usePreferenceStore()
    let resolveEnable!: (value: { experience_improvement_enabled: boolean }) => void
    let resolveDisable!: (value: { experience_improvement_enabled: boolean }) => void
    let resolveRead!: (value: { experience_improvement_enabled: boolean }) => void
    apiMocks.updatePreferences
      .mockReturnValueOnce(
        new Promise((resolve) => {
          resolveEnable = resolve
        })
      )
      .mockReturnValueOnce(
        new Promise((resolve) => {
          resolveDisable = resolve
        })
      )
    apiMocks.getPreferences.mockReturnValueOnce(
      new Promise((resolve) => {
        resolveRead = resolve
      })
    )

    const enable = store.setExperienceImprovementEnabled(true)
    const disable = store.setExperienceImprovementEnabled(false)
    resolveDisable({ experience_improvement_enabled: false })
    await disable
    apiMocks.setRecordingConsent.mockClear()

    // Start a read while the older enable write is still in flight.
    const reading = store.reloadPreferenceTopic('capture')
    // Older write completes and exits early; it must still invalidate `reading`.
    resolveEnable({ experience_improvement_enabled: true })
    await enable

    resolveRead({ experience_improvement_enabled: true })
    await expect(reading).resolves.toBe(false)
    expect(store.experienceImprovementEnabled).toBe(false)
    expect(apiMocks.setRecordingConsent).not.toHaveBeenCalled()
  })

  it('recovers authoritative state once overlapping writes finish after the latest write fails', async () => {
    const store = usePreferenceStore()
    let resolveFirst!: (value: { experience_improvement_enabled: boolean }) => void
    let rejectSecond!: (reason?: unknown) => void
    apiMocks.updatePreferences
      .mockReturnValueOnce(
        new Promise((resolve) => {
          resolveFirst = resolve
        })
      )
      .mockReturnValueOnce(
        new Promise((_resolve, reject) => {
          rejectSecond = reject
        })
      )
    apiMocks.getPreferences.mockResolvedValueOnce({ experience_improvement_enabled: true })

    const first = store.setExperienceImprovementEnabled(true)
    const second = store.setExperienceImprovementEnabled(false)

    rejectSecond(new Error('network'))
    await expect(second).rejects.toThrow('network')
    // First write is still in flight, so recovery reload waits until it settles.
    expect(apiMocks.getPreferences).not.toHaveBeenCalled()

    resolveFirst({ experience_improvement_enabled: true })
    await first
    expect(apiMocks.getPreferences).toHaveBeenCalledWith('capture')
    expect(store.experienceImprovementEnabled).toBe(true)
    expect(apiMocks.setRecordingConsent).toHaveBeenLastCalledWith(true)
  })
})

// The inline <script id="first-paint-theme"> in index.html sets the first frame's scheme before
// any bundle runs. It is tested as shipped: whatever it picks, initTheme must pick too, or the
// page paints one scheme and flips to the other on boot.
describe('first-paint theme script in index.html', () => {
  const html = readFileSync(resolve(__dirname, '../../../index.html'), 'utf-8')
  const source = html.match(/<script id="first-paint-theme">([\s\S]*?)<\/script>/)?.[1] ?? ''
  const firstPaint = (storage: Pick<Storage, 'getItem'>, systemDark: boolean, initial = '') => {
    const root = document.createElement('html')
    root.className = initial
    new Function('document', 'localStorage', 'matchMedia', source)(
      { documentElement: root },
      storage,
      () => ({ matches: systemDark })
    )
    return root.classList.contains('dark')
  }

  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
  })

  it('is in index.html, and <html> carries no scheme of its own', () => {
    expect(source).toContain('classList')
    expect(html).toMatch(/<html lang="en">/)
  })

  it.each([
    ['light', false],
    ['light', true],
    ['dark', false],
    ['dark', true],
    ['system', false],
    ['system', true],
    [null, false],
    [null, true],
    ['not-a-theme', true],
  ])('stored %s, system dark %s: picks what initTheme applies', (stored, systemDark) => {
    if (stored !== null) writeAppStorage('theme', stored)
    installMatchMediaMock(systemDark)
    const store = usePreferenceStore()
    store.initTheme()

    expect(firstPaint(localStorage, systemDark)).toBe(store.isDark)
    expect(firstPaint(localStorage, systemDark, 'dark')).toBe(store.isDark)
  })

  it('follows the system when storage cannot be read', () => {
    const blocked = {
      getItem: () => {
        throw new DOMException('denied', 'SecurityError')
      },
    }
    expect(firstPaint(blocked, true)).toBe(true)
    expect(firstPaint(blocked, false, 'dark')).toBe(false)
  })
})
