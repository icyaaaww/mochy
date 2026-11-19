import { ref } from 'vue'
import { defineStore } from 'pinia'
import { normalizeDevopsApiOrigin, setBaseUrl } from '@/shared/api'
import { readAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'

/**
 * 架构约定（为什么这么写）：
 * - API BaseUrl 会影响所有接口请求，所以放在 store 里做“单一事实来源”，避免不同模块各配各的。
 * - 持久化统一走 appStorage：不要在业务代码里直接读写 localStorage，后续改 key、做迁移会更省事。
 * - setBaseUrl 属于全局副作用（改 axios / api 层的默认配置），这里集中处理，组件只调用 action。
 */
const getWindowOrigin = (): string => {
  if (typeof window === 'undefined') {
    return 'http://localhost:52538'
  }
  return window.location.origin
}

const ENV_API_BASE = import.meta.env.VITE_API_BASE_URL
const DEFAULT_API_BASE =
  typeof ENV_API_BASE === 'string' && ENV_API_BASE.trim() !== ''
    ? ENV_API_BASE.trim()
    : getWindowOrigin()

const looksLikeLegacyValue = (value: string): boolean =>
  value.includes('/eino/devops') || value.includes('localhost')

const resolveInitialApiBase = (): string => {
  const storedUrl = readAppStorage('apiBaseUrl')
  const normalizedStoredUrl = storedUrl ? normalizeDevopsApiOrigin(storedUrl) : null

  if (storedUrl && normalizedStoredUrl && storedUrl !== normalizedStoredUrl) {
    writeAppStorage('apiBaseUrl', normalizedStoredUrl)
  }

  let initialUrl = normalizedStoredUrl ?? DEFAULT_API_BASE
  const shouldDefaultToSameOrigin = !(
    typeof ENV_API_BASE === 'string' && ENV_API_BASE.trim() !== ''
  )
  if (
    shouldDefaultToSameOrigin &&
    storedUrl &&
    looksLikeLegacyValue(storedUrl) &&
    initialUrl !== getWindowOrigin()
  ) {
    initialUrl = getWindowOrigin()
    writeAppStorage('apiBaseUrl', initialUrl)
  }

  return initialUrl
}

export const useApiConfigStore = defineStore('apiConfig', () => {
  const apiBaseUrl = ref(resolveInitialApiBase())
  setBaseUrl(apiBaseUrl.value)

  const updateApiBaseUrl = (newUrl: string): void => {
    const normalized = normalizeDevopsApiOrigin(newUrl)
    apiBaseUrl.value = normalized
    writeAppStorage('apiBaseUrl', normalized)
    setBaseUrl(normalized)
  }

  const resetApiBaseUrl = (): void => {
    updateApiBaseUrl(DEFAULT_API_BASE)
  }

  return {
    apiBaseUrl,
    updateApiBaseUrl,
    resetApiBaseUrl,
    DEFAULT_API_BASE,
  }
})
