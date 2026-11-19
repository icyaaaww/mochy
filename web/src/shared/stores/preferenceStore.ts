import { setRecordingConsent } from '@/shared/experience/recorder'
import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { ThemeMode } from '@/shared/types'
import {
  DEFAULT_ACCENT,
  isAccentPresetId,
  paletteCss,
  presetById,
  themeColor,
  type AccentPresetId,
} from '@/shared/theme/palette'
import { readAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'
import {
  getPreferences,
  updatePreferences,
  type UserPreferences,
} from '@/shared/api/preferencesApi'

/**
 * 架构约定（为什么这么写）：
 * - 主题属于“全局偏好”，所以放在 Pinia store 里，组件只用读/调用方法，不自己维护一套。
 * - 持久化统一走 appStorage：这样 key、版本迁移、兼容老数据，都集中在一个地方处理。
 * - 这里会直接操作 DOM（给 html 加/去掉 dark class），把副作用集中到 store 里，避免各个组件重复做。
 */
export type SessionPanelLayout = 'drawer' | 'tiles'

const isThemeMode = (value: string): value is ThemeMode =>
  value === 'light' || value === 'dark' || value === 'system'

export const usePreferenceStore = defineStore('preference', () => {
  const theme = ref<ThemeMode>('system')
  const accentPreset = ref<AccentPresetId>(DEFAULT_ACCENT)
  const isDark = ref(false)
  const mediaQuery = ref<MediaQueryList | null>(null)
  const secondaryLongContentAutoCollapse = ref(true)
  const reasoningShowHeader = ref(false)
  const hideTimestamp = ref(false)
  const immersiveChat = ref(true)
  const conversationListCompact = ref(false)
  const conversationRunningHalo = ref(true)
  // Mobile: back to the list leaves the open conversation peeking at the right edge.
  const conversationPeek = ref(true)
  // Sub-agent conversations stay listed unless hidden; the open one always shows.
  const hideSubagentConversations = ref(false)
  const showShadow = ref(true)
  const toolCallCompact = ref(true)
  // Independent of the compact/classic style: whether a run of consecutive tool
  // calls + the first following text reply collapse into one bubble.
  const mergeToolCalls = ref(false)
  // Messages fade out before they reach the title bar (on), or scroll on under its glass.
  const headerFade = ref(true)
  const autoExpandStreamingTools = ref(true)
  // The session panel behind the header capsule: a side drawer, or a tile popover.
  const sessionPanelLayout = ref<SessionPanelLayout>('tiles')
  // This device's own choice: notification permission is granted per browser.
  const systemNotifications = ref(false)
  const memoryEnabled = ref(false)
  const experienceImprovementEnabled = ref(false)
  const manualChannelSwitch = ref(false)
  const memoryLoaded = ref(false)

  const ensureMediaQuery = (): MediaQueryList | null => {
    if (mediaQuery.value) {
      return mediaQuery.value
    }
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
      return null
    }
    mediaQuery.value = window.matchMedia('(prefers-color-scheme: dark)')
    return mediaQuery.value
  }

  const getStoredTheme = (): ThemeMode | null => {
    const savedTheme = readAppStorage('theme')
    return savedTheme && isThemeMode(savedTheme) ? savedTheme : null
  }

  const saveTheme = (nextTheme: ThemeMode): void => {
    writeAppStorage('theme', nextTheme)
  }

  const applyTheme = (): void => {
    const query = ensureMediaQuery()
    const shouldBeDark =
      theme.value === 'system' ? (query?.matches ?? false) : theme.value === 'dark'
    isDark.value = shouldBeDark

    if (typeof document !== 'undefined') {
      document.documentElement.classList.toggle('dark', shouldBeDark)
    }
    applyThemeColor()
  }

  const applyThemeColor = (): void => {
    if (typeof document === 'undefined') return
    const meta = document.querySelector('meta[name="theme-color"]')
    meta?.setAttribute(
      'content',
      themeColor(presetById(accentPreset.value), isDark.value ? 'dark' : 'light')
    )
  }

  // The default preset ships as static CSS (palette-default.css); any other one is
  // generated once per change and outranks it.
  const applyAccent = (): void => {
    if (typeof document === 'undefined') return
    const id = 'accent-preset'
    let style = document.getElementById(id)
    if (accentPreset.value === DEFAULT_ACCENT) {
      style?.remove()
    } else {
      if (!style) {
        style = document.createElement('style')
        style.id = id
        document.head.appendChild(style)
      }
      style.textContent = paletteCss(presetById(accentPreset.value), true)
    }
    applyThemeColor()
  }

  const applyShadow = (): void => {
    if (typeof document !== 'undefined') {
      document.documentElement.classList.toggle('no-shadow', !showShadow.value)
    }
  }

  const handleSystemChange = (): void => {
    if (theme.value === 'system') {
      applyTheme()
    }
  }

  const initTheme = (): void => {
    theme.value = getStoredTheme() ?? 'system'
    const storedAccent = readAppStorage('accentPreset')
    accentPreset.value =
      storedAccent && isAccentPresetId(storedAccent) ? storedAccent : DEFAULT_ACCENT
    applyAccent()

    const query = ensureMediaQuery()
    query?.removeEventListener('change', handleSystemChange)
    query?.addEventListener('change', handleSystemChange)
    applyTheme()

    // 默认折叠：未显式存过值时默认 true，仅当用户存过 'false' 才展开。
    const storedCollapse = readAppStorage('secondaryLongContentAutoCollapse')
    secondaryLongContentAutoCollapse.value = storedCollapse !== 'false'

    const storedShowHeader = readAppStorage('reasoningShowHeader')
    reasoningShowHeader.value = storedShowHeader === 'true'

    const storedHideTimestamp = readAppStorage('hideTimestamp')
    hideTimestamp.value = storedHideTimestamp === 'true'

    const storedImmersive = readAppStorage('immersiveChat')
    immersiveChat.value = storedImmersive !== 'false'

    conversationListCompact.value = readAppStorage('conversationListCompact') === 'true'
    conversationRunningHalo.value = readAppStorage('conversationRunningHalo') !== 'false'
    conversationPeek.value = readAppStorage('conversationPeek') !== 'false'
    hideSubagentConversations.value = readAppStorage('hideSubagentConversations') === 'true'

    const storedShadow = readAppStorage('showShadow')
    showShadow.value = storedShadow !== 'false'
    applyShadow()

    const storedToolCallCompact = readAppStorage('toolCallCompact')
    toolCallCompact.value = storedToolCallCompact !== 'false'

    const storedMergeToolCalls = readAppStorage('mergeToolCalls')
    mergeToolCalls.value = storedMergeToolCalls === 'true'

    headerFade.value = readAppStorage('headerFade') !== 'false'

    autoExpandStreamingTools.value = readAppStorage('autoExpandStreamingTools') !== 'false'

    sessionPanelLayout.value =
      readAppStorage('sessionPanelLayout') === 'drawer' ? 'drawer' : 'tiles'
    systemNotifications.value = readAppStorage('systemNotifications') === 'true'
  }

  const setTheme = (nextTheme: ThemeMode): void => {
    theme.value = nextTheme
    saveTheme(nextTheme)
    applyTheme()
  }

  const setAccentPreset = (id: AccentPresetId): void => {
    accentPreset.value = id
    writeAppStorage('accentPreset', id)
    applyAccent()
  }

  const cycleTheme = (): void => {
    const modes: ThemeMode[] = ['light', 'dark', 'system']
    const nextIndex = (modes.indexOf(theme.value) + 1) % modes.length
    const nextTheme = modes[nextIndex]
    if (nextTheme) {
      setTheme(nextTheme)
    }
  }

  const setSecondaryLongContentAutoCollapse = (value: boolean): void => {
    secondaryLongContentAutoCollapse.value = value
    writeAppStorage('secondaryLongContentAutoCollapse', String(value))
  }

  const setReasoningShowHeader = (value: boolean): void => {
    reasoningShowHeader.value = value
    writeAppStorage('reasoningShowHeader', String(value))
  }

  const setHideTimestamp = (value: boolean): void => {
    hideTimestamp.value = value
    writeAppStorage('hideTimestamp', String(value))
  }

  const setImmersiveChat = (value: boolean): void => {
    immersiveChat.value = value
    writeAppStorage('immersiveChat', String(value))
  }

  const setConversationListCompact = (value: boolean): void => {
    conversationListCompact.value = value
    writeAppStorage('conversationListCompact', String(value))
  }

  const setHideSubagentConversations = (value: boolean): void => {
    hideSubagentConversations.value = value
    writeAppStorage('hideSubagentConversations', String(value))
  }

  const setConversationRunningHalo = (value: boolean): void => {
    conversationRunningHalo.value = value
    writeAppStorage('conversationRunningHalo', String(value))
  }

  const setConversationPeek = (value: boolean): void => {
    conversationPeek.value = value
    writeAppStorage('conversationPeek', String(value))
  }

  const setShowShadow = (value: boolean): void => {
    showShadow.value = value
    writeAppStorage('showShadow', String(value))
    applyShadow()
  }

  const setToolCallCompact = (value: boolean): void => {
    toolCallCompact.value = value
    writeAppStorage('toolCallCompact', String(value))
  }

  const setMergeToolCalls = (value: boolean): void => {
    mergeToolCalls.value = value
    writeAppStorage('mergeToolCalls', String(value))
  }

  const setHeaderFade = (value: boolean): void => {
    headerFade.value = value
    writeAppStorage('headerFade', String(value))
  }

  const setAutoExpandStreamingTools = (value: boolean): void => {
    autoExpandStreamingTools.value = value
    writeAppStorage('autoExpandStreamingTools', String(value))
  }

  const setSessionPanelLayout = (value: SessionPanelLayout): void => {
    sessionPanelLayout.value = value
    writeAppStorage('sessionPanelLayout', value)
  }

  const setSystemNotifications = (value: boolean): void => {
    systemNotifications.value = value
    writeAppStorage('systemNotifications', String(value))
  }

  const applyServerPreferences = (prefs: UserPreferences): void => {
    memoryEnabled.value = prefs.memory_enabled
    experienceImprovementEnabled.value = prefs.experience_improvement_enabled
    manualChannelSwitch.value = prefs.manual_channel_switch
    setRecordingConsent(prefs.experience_improvement_enabled)
    memoryLoaded.value = true
  }
  // Account switch: the previous account's values must not show. Recording
  // consent is bound to its account in the recorder and needs no reset here.
  const resetServerPreferences = (): void => {
    memoryEnabled.value = false
    experienceImprovementEnabled.value = false
    manualChannelSwitch.value = false
    memoryLoaded.value = false
  }
  /** Read once over plain HTTP; false when unavailable or superseded. */
  const loadServerPreferences = async (isCurrent: () => boolean = () => true): Promise<boolean> => {
    try {
      const prefs = await getPreferences()
      if (!isCurrent()) return false
      applyServerPreferences(prefs)
      return true
    } catch {
      return false
    }
  }

  // Server-backed switches take effect only once the server confirms; a
  // failure rejects so the caller can tell the user. A failed answer does not
  // mean a failed save (the response can be lost after the commit, and the
  // change push with it), so one read corrects the shown value either way.
  const updateServerPreference = async (patch: Partial<UserPreferences>): Promise<void> => {
    try {
      applyServerPreferences(await updatePreferences(patch))
    } catch (error) {
      await loadServerPreferences()
      throw error
    }
  }
  const setMemoryEnabled = (value: boolean): Promise<void> =>
    updateServerPreference({ memory_enabled: value })
  const setExperienceImprovementEnabled = (value: boolean): Promise<void> =>
    updateServerPreference({ experience_improvement_enabled: value })
  const setManualChannelSwitch = (value: boolean): Promise<void> =>
    updateServerPreference({ manual_channel_switch: value })
  return {
    experienceImprovementEnabled,
    setExperienceImprovementEnabled,
    applyServerPreferences,
    resetServerPreferences,
    theme,
    accentPreset,
    isDark,
    secondaryLongContentAutoCollapse,
    reasoningShowHeader,
    hideTimestamp,
    immersiveChat,
    conversationListCompact,
    conversationRunningHalo,
    conversationPeek,
    hideSubagentConversations,
    showShadow,
    toolCallCompact,
    mergeToolCalls,
    headerFade,
    autoExpandStreamingTools,
    sessionPanelLayout,
    systemNotifications,
    memoryEnabled,
    manualChannelSwitch,
    initTheme,
    loadServerPreferences,
    setTheme,
    setAccentPreset,
    cycleTheme,
    setSecondaryLongContentAutoCollapse,
    setReasoningShowHeader,
    setHideTimestamp,
    setImmersiveChat,
    setConversationListCompact,
    setConversationRunningHalo,
    setConversationPeek,
    setHideSubagentConversations,
    setShowShadow,
    setToolCallCompact,
    setMergeToolCalls,
    setHeaderFade,
    setAutoExpandStreamingTools,
    setSessionPanelLayout,
    setSystemNotifications,
    setMemoryEnabled,
    setManualChannelSwitch,
  }
})
