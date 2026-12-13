const STORAGE_NAMESPACE = 'eino_flow_ui'
const STORAGE_VERSION = 1
const STORAGE_VERSION_KEY = `${STORAGE_NAMESPACE}:storage_version`

const KEY_MAP = {
  theme: 'theme',
  apiBaseUrl: 'api_base_url',
  chatModels: 'chat_models',
  providerData: 'provider_data',
  modelCatalog: 'model_catalog',
  // 统一控制 reasoning / hidden 消息 / 工具长结果的折叠。
  secondaryLongContentAutoCollapse: 'secondary_long_content_auto_collapse',
  reasoningShowHeader: 'reasoning_show_header',
  hideTimestamp: 'hide_timestamp',
  immersiveChat: 'immersive_chat',
  conversationListCompact: 'conversation_list_compact',
  conversationRunningHalo: 'conversation_running_halo',
  conversationPeek: 'conversation_peek',
  hideSubagentConversations: 'hide_subagent_conversations',
  showShadow: 'show_shadow',
  toolCallCompact: 'tool_call_compact',
  mergeToolCalls: 'merge_tool_calls',
  headerFade: 'header_fade',
  autoExpandStreamingTools: 'auto_expand_streaming_tools',
  sessionPanelLayout: 'session_panel_layout',
  systemNotifications: 'system_notifications',
  openLinksInNewTab: 'open_links_in_new_tab',
  accentPreset: 'accent_preset',
  lightStyle: 'light_style',
  lastConversationId: 'last_conversation_id',
  lastConversationMessages: 'last_conversation_messages',
  conversationList: 'conversation_list',
  requestFormats: 'request_formats',
  sidebarMetrics: 'sidebar_metrics',
  filePreviewMetrics: 'file_preview_metrics',
  lastManualChatSelection: 'last_manual_chat_selection',
  authUser: 'auth_user',
} as const

const LEGACY_KEY_MAP: Record<keyof typeof KEY_MAP, string[]> = {
  theme: ['theme'],
  apiBaseUrl: ['devops_api_base_url'],
  chatModels: ['chat_models'],
  providerData: [],
  modelCatalog: [],
  secondaryLongContentAutoCollapse: [],
  reasoningShowHeader: [],
  hideTimestamp: [],
  immersiveChat: [],
  conversationListCompact: [],
  conversationRunningHalo: [],
  conversationPeek: [],
  hideSubagentConversations: [],
  showShadow: [],
  toolCallCompact: [],
  mergeToolCalls: [],
  headerFade: [],
  autoExpandStreamingTools: [],
  sessionPanelLayout: [],
  systemNotifications: [],
  openLinksInNewTab: [],
  accentPreset: [],
  lightStyle: [],
  lastConversationId: [],
  lastConversationMessages: [],
  conversationList: [],
  requestFormats: [],
  sidebarMetrics: [],
  filePreviewMetrics: [],
  lastManualChatSelection: [],
  authUser: [],
}

export type AppStorageKey = keyof typeof KEY_MAP

const getStorage = (): Storage | null => {
  if (typeof window === 'undefined') {
    return null
  }
  try {
    return window.localStorage
  } catch {
    return null
  }
}

const toScopedKey = (key: AppStorageKey): string =>
  `${STORAGE_NAMESPACE}:v${STORAGE_VERSION}:${KEY_MAP[key]}`

const safeGetItem = (storage: Storage, key: string): string | null => {
  try {
    return storage.getItem(key)
  } catch {
    return null
  }
}

const safeSetItem = (storage: Storage, key: string, value: string): void => {
  try {
    storage.setItem(key, value)
  } catch {
    // Ignore storage write errors so app bootstrap will not crash.
  }
}

const safeRemoveItem = (storage: Storage, key: string): void => {
  try {
    storage.removeItem(key)
  } catch {
    // Ignore storage remove errors so app bootstrap will not crash.
  }
}

let migrated = false

const migrateLegacyKeys = (storage: Storage): void => {
  const storedVersion = safeGetItem(storage, STORAGE_VERSION_KEY)
  if (storedVersion === String(STORAGE_VERSION)) {
    return
  }

  const keys = Object.keys(KEY_MAP) as AppStorageKey[]
  keys.forEach((key) => {
    const scopedKey = toScopedKey(key)
    if (safeGetItem(storage, scopedKey) !== null) {
      return
    }

    const legacyKeys = LEGACY_KEY_MAP[key]
    for (const legacyKey of legacyKeys) {
      const legacyValue = safeGetItem(storage, legacyKey)
      if (legacyValue !== null) {
        safeSetItem(storage, scopedKey, legacyValue)
        break
      }
    }
  })

  safeSetItem(storage, STORAGE_VERSION_KEY, String(STORAGE_VERSION))
}

const ensureMigration = (storage: Storage): void => {
  if (migrated) {
    return
  }
  migrateLegacyKeys(storage)
  migrated = true
}

export const readAppStorage = (key: AppStorageKey): string | null => {
  const storage = getStorage()
  if (!storage) {
    return null
  }
  ensureMigration(storage)
  return safeGetItem(storage, toScopedKey(key))
}

export const writeAppStorage = (key: AppStorageKey, value: string): void => {
  const storage = getStorage()
  if (!storage) {
    return
  }
  ensureMigration(storage)
  safeSetItem(storage, toScopedKey(key), value)
}

export const removeAppStorage = (key: AppStorageKey): void => {
  const storage = getStorage()
  if (!storage) {
    return
  }
  ensureMigration(storage)
  safeRemoveItem(storage, toScopedKey(key))
}
