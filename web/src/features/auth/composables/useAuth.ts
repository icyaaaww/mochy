import { computed, readonly } from 'vue'
import { storeToRefs } from 'pinia'
import { getUserInfo as fetchUserInfo, logout as logoutApi } from '@/features/auth/api/authApi'
import { useAuthStore } from '@/features/auth/stores/authStore'
import { getRuntimeApiUrl, isApiClientError, setUnauthorizedHandler } from '@/shared/api'
import type { AuthState, UserInfo } from '@/shared/types'
import { getNavigation } from '@/shared/composables/useNavigation'
import { notifyAccountReset } from '@/shared/lib/accountReset'
import {
  accountStorageKey,
  bindAccountStorage,
  readAccountOwner,
} from '@/shared/lib/storage/accountOwner'
import {
  clearAccountCaches,
  removeAppStorage,
  writeAppStorage,
} from '@/shared/lib/storage/appStorage'
import { readJsonCache, writeJsonCache } from '@/shared/lib/storage/jsonCache'
import { revokeClientExecutor } from '@/shared/services/clientExecutor'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useDraftStore } from '@/features/chat/stores/draftStore'

// 检查是否启用认证（从环境变量读取）
const isAuthEnabled = computed(() => import.meta.env.VITE_ENABLE_AUTH === 'true')

// 上次确认登录的身份。有它就乐观放行首帧，/userinfo 校验转后台：
// 首帧不再卡在网络上（后台久置回来时连接常是死的，最坏要等满超时+重试）。
// 安全性不变——数据全部来自受保护的 API，401 仍会跳登录。
const AUTH_USER_CACHE_VERSION = 1

// One account's conversations and drafts never carry into another's.
const resetChat = () => {
  useDraftStore().reset()
  useChatStore().reset()
  notifyAccountReset()
}

// 首次检查只跑一次；并发调用共享同一个 Promise
let initPromise: Promise<void> | null = null
let signedOut = false

// The identity expires with the session. Preserve ownership of the drafts and caches
// so that signing back in with the same account does not discard them.
const endSession = () => {
  const owner = readAccountOwner()
  if (owner) writeAppStorage('accountOwner', owner)
  removeAppStorage('authUser')
}

// 防止重复登录重定向的标志
let isRedirecting = false
const redirectToLogin = (): void => {
  if (!isAuthEnabled.value) return

  // 防止重复重定向
  if (isRedirecting) {
    return
  }

  isRedirecting = true

  // 使用绝对 URL 确保可靠的重定向；return_to 让登录后回到当前页（如设备配对链接），
  // 后端只接受前端同源地址。
  const navigation = getNavigation()
  const returnTo = typeof window === 'undefined' ? '' : window.location.href
  const loginUrl = getRuntimeApiUrl(
    returnTo ? `/api/auth/login?return_to=${encodeURIComponent(returnTo)}` : '/api/auth/login'
  )

  // 使用 replace 避免在历史记录中留下记录
  navigation.replace(loginUrl)
}

setUnauthorizedHandler(() => {
  if (signedOut || !isAuthEnabled.value) return
  const current = readJsonCache<UserInfo>('authUser', AUTH_USER_CACHE_VERSION)
  if (current && current.sub !== accountStorageKey()) return
  endSession()
  redirectToLogin()
})

export function useAuth() {
  const authStore = useAuthStore()
  const { isAuthenticated, isLoading, isUndetermined, user, error } = storeToRefs(authStore)

  /**
   * 初始化认证状态
   * 在应用挂载时调用一次
   */
  const initAuth = (): Promise<void> => {
    if (!initPromise) initPromise = runInitAuth()
    return initPromise
  }

  // 注意：第一个 await 之前的部分同步执行——调用方在 initAuth() 返回后立刻就能
  // 看到乐观态（isLoading=false, isAuthenticated=true），据此决定是否等待。
  const runInitAuth = async (): Promise<void> => {
    // 如果认证被禁用，立即设置为已认证状态
    if (!isAuthEnabled.value) {
      authStore.setAuthResult({
        isAuthenticated: true,
        user: null,
        error: null,
      })
      authStore.setLoading(false)
      return
    }

    authStore.clearError()
    authStore.setUndetermined(false)

    const cachedUser = readJsonCache<UserInfo>('authUser', AUTH_USER_CACHE_VERSION)
    const ownerAtStart = readAccountOwner()
    bindAccountStorage(cachedUser?.sub ?? null)
    const optimistic = cachedUser !== null
    if (optimistic) {
      authStore.setAuthResult({ isAuthenticated: true, user: cachedUser, error: null })
      authStore.setLoading(false)
    } else {
      authStore.setLoading(true)
    }

    try {
      const userInfo = await fetchUserInfo()
      if (signedOut || isRedirecting) return
      // A late response for this tab must not replace another tab's newer session.
      const owner = readAccountOwner()
      if (owner !== ownerAtStart && owner !== userInfo.sub) return
      const switching = owner !== userInfo.sub
      if (switching || (cachedUser && cachedUser.sub !== userInfo.sub)) resetChat()
      bindAccountStorage(userInfo.sub)
      writeAppStorage('accountOwner', userInfo.sub)
      if (switching) clearAccountCaches()
      authStore.setAuthResult({
        isAuthenticated: true,
        user: userInfo,
        error: null,
      })
      writeJsonCache('authUser', userInfo, AUTH_USER_CACHE_VERSION)
    } catch (err) {
      if (signedOut || isRedirecting) return
      const isUnauthorized = isApiClientError(err) && err.kind === 'unauthorized'

      if (isUnauthorized) {
        const owner = readAccountOwner()
        if (owner && owner !== ownerAtStart) return
        // 确认未登录（401）：明确的状态。阻塞模式下守卫据此跳登录；乐观模式下
        // 守卫早已放行，只能由这里跳。
        endSession()
        authStore.setAuthResult({
          isAuthenticated: false,
          user: null,
          error: null,
        })
        authStore.setUndetermined(false)
        if (optimistic) redirectToLogin()
      } else if (optimistic) {
        // 乐观态下校验失败（网络/超时）：保留缓存身份继续用；若会话真的失效，
        // 后续受保护 API 的 401 由 onUnauthorized 兜底跳登录。
        console.error('认证校验失败，沿用缓存身份:', err)
      } else {
        // 无法确认（网络/超时，已重试仍失败）：不要当成未登录而跳登录，
        // 否则移动端冷启动的瞬时网络抖动会被误判为掉登录。标记为待确定，
        // 由后续真正的 API 401 来兜底触发登录。
        authStore.setUndetermined(true)
        authStore.setAuthResult({
          isAuthenticated: false,
          user: null,
          error: '无法检查认证状态',
        })
        console.error('认证初始化错误:', err)
      }
    } finally {
      authStore.setLoading(false)
    }
  }

  /**
   * 登出用户并重定向到首页
   */
  const logout = async (): Promise<void> => {
    if (!isAuthEnabled.value) return
    signedOut = true
    resetChat()
    clearAccountCaches()
    bindAccountStorage(null)
    removeAppStorage('accountOwner')
    removeAppStorage('authUser')

    try {
      // Revoke while the auth cookie is still valid, and notify the user's other tabs.
      await revokeClientExecutor()
      await logoutApi()
      authStore.setAuthResult({
        isAuthenticated: false,
        user: null,
        error: null,
      })
    } catch (err) {
      console.error('登出错误:', err)
      // 即使登出失败，也清除本地状态
      authStore.setAuthResult({
        isAuthenticated: false,
        user: null,
        error: null,
      })
    }
  }

  /**
   * 手动触发登录重定向
   */
  const login = (): void => {
    redirectToLogin()
  }

  /**
   * 清除错误状态
   */
  const clearError = (): void => {
    authStore.clearError()
  }

  // 计算的状态对象（便于使用）
  const authState = computed<AuthState>(() => ({
    isAuthenticated: isAuthenticated.value,
    isLoading: isLoading.value,
    user: user.value,
    error: error.value,
  }))

  // 管理员标志：来自后端 /userinfo 注入的 is_admin。认证关闭时为单租户本地部署，
  // 当前用户即所有者（管理员），与后端 requireAdmin 的判断保持一致。
  const isAdmin = computed<boolean>(() => {
    if (!isAuthEnabled.value) return true
    return user.value?.is_admin === true
  })

  return {
    // 状态（只读 refs 防止外部修改）
    isAuthenticated: readonly(isAuthenticated),
    isLoading: readonly(isLoading),
    isUndetermined: readonly(isUndetermined),
    user: readonly(user),
    error: readonly(error),
    isAuthEnabled: readonly(isAuthEnabled),
    isAdmin: readonly(isAdmin),
    authState: readonly(authState),

    // 操作方法
    initAuth,
    login,
    logout,
    clearError,
  }
}
