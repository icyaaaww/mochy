import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'

// fetchUserInfo is imported by useAuth from authApi; mock at that boundary.
const fetchUserInfo = vi.fn()
const logoutApi = vi.fn()
vi.mock('@/features/auth/api/authApi', () => ({
  getUserInfo: () => fetchUserInfo(),
  logout: () => logoutApi(),
}))

// Auth is enabled so initAuth actually performs the fetch + classification.
vi.stubEnv('VITE_ENABLE_AUTH', 'true')

// useAuth keeps a module-level `isInitialized` latch; reset modules per test so
// each initAuth() runs fresh. ApiClientError must come from the SAME (reset)
// module graph as useAuth — otherwise instanceof checks across two copies fail.
const replaceSpy = vi.fn()
const loadUseAuth = async () => {
  vi.resetModules()
  const errors = await import('@/shared/api/errors')
  const nav = await import('@/shared/composables/useNavigation')
  nav.setNavigationService({ getOrigin: () => '', assign: vi.fn(), replace: replaceSpy })
  const storage = await import('@/shared/lib/storage/jsonCache')
  const mod = await import('@/features/auth/composables/useAuth')
  return {
    useAuth: mod.useAuth,
    ApiClientError: errors.ApiClientError,
    readJsonCache: storage.readJsonCache,
    writeJsonCache: storage.writeJsonCache,
  }
}

describe('useAuth.initAuth 错误分类', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fetchUserInfo.mockReset()
    logoutApi.mockReset()
    replaceSpy.mockReset()
    localStorage.clear()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('成功时标记已认证，非待确定', async () => {
    fetchUserInfo.mockResolvedValueOnce({ sub: 'u1', name: 'Alice' })
    const { useAuth } = await loadUseAuth()
    const { initAuth, isAuthenticated, isUndetermined } = useAuth()

    await initAuth()

    expect(isAuthenticated.value).toBe(true)
    expect(isUndetermined.value).toBe(false)
  })

  it('401 时标记未认证且非待确定（守卫据此跳登录）', async () => {
    const { useAuth, ApiClientError } = await loadUseAuth()
    fetchUserInfo.mockRejectedValueOnce(
      new ApiClientError({ kind: 'unauthorized', message: 'Unauthorized', status: 401 })
    )
    const { initAuth, isAuthenticated, isUndetermined } = useAuth()

    await initAuth()

    expect(isAuthenticated.value).toBe(false)
    expect(isUndetermined.value).toBe(false)
  })

  it('网络错误时标记为待确定（不应跳登录）', async () => {
    const { useAuth, ApiClientError } = await loadUseAuth()
    fetchUserInfo.mockRejectedValueOnce(
      new ApiClientError({ kind: 'network', message: 'network down', retryable: true })
    )
    const { initAuth, isAuthenticated, isUndetermined } = useAuth()

    await initAuth()

    expect(isAuthenticated.value).toBe(false)
    expect(isUndetermined.value).toBe(true)
  })

  it('超时错误时同样标记为待确定', async () => {
    const { useAuth, ApiClientError } = await loadUseAuth()
    fetchUserInfo.mockRejectedValueOnce(
      new ApiClientError({ kind: 'timeout', message: 'Request timeout', retryable: true })
    )
    const { initAuth, isUndetermined } = useAuth()

    await initAuth()

    expect(isUndetermined.value).toBe(true)
  })
})

describe('useAuth.initAuth 乐观认证（缓存身份）', () => {
  const cached = { sub: 'u1', name: 'Alice', is_admin: true }

  beforeEach(() => {
    setActivePinia(createPinia())
    fetchUserInfo.mockReset()
    logoutApi.mockReset()
    replaceSpy.mockReset()
    localStorage.clear()
  })

  it('无缓存：阻塞等待校验，成功后写入缓存', async () => {
    fetchUserInfo.mockResolvedValueOnce({ sub: 'u2', name: 'Bob' })
    const { useAuth, readJsonCache } = await loadUseAuth()
    const { initAuth, isLoading, isAuthenticated } = useAuth()

    const pending = initAuth()
    expect(isLoading.value).toBe(true)
    await pending

    expect(isAuthenticated.value).toBe(true)
    expect(readJsonCache('authUser')).toEqual({ sub: 'u2', name: 'Bob' })
  })

  it('有缓存：initAuth 返回时已同步进入已认证态，不等网络', async () => {
    fetchUserInfo.mockReturnValueOnce(new Promise(() => {})) // 永不返回的死连接
    const { useAuth, writeJsonCache } = await loadUseAuth()
    writeJsonCache('authUser', cached)
    const { initAuth, isLoading, isAuthenticated, isAdmin, user } = useAuth()

    void initAuth()

    expect(isLoading.value).toBe(false)
    expect(isAuthenticated.value).toBe(true)
    expect(user.value?.sub).toBe('u1')
    expect(isAdmin.value).toBe(true)
  })

  it('有缓存：后台校验成功后以服务端身份为准并刷新缓存', async () => {
    fetchUserInfo.mockResolvedValueOnce({ sub: 'u1', name: 'Alice2', is_admin: false })
    const { useAuth, writeJsonCache, readJsonCache } = await loadUseAuth()
    writeJsonCache('authUser', cached)
    const { initAuth, isAdmin, user } = useAuth()

    await initAuth()

    expect(user.value?.name).toBe('Alice2')
    expect(isAdmin.value).toBe(false)
    expect(readJsonCache<{ name: string }>('authUser')?.name).toBe('Alice2')
  })

  it('有缓存但后台校验 401：清缓存、置未认证并跳登录', async () => {
    const { useAuth, ApiClientError, writeJsonCache, readJsonCache } = await loadUseAuth()
    writeJsonCache('authUser', cached)
    fetchUserInfo.mockRejectedValueOnce(
      new ApiClientError({ kind: 'unauthorized', message: 'Unauthorized', status: 401 })
    )
    const { initAuth, isAuthenticated } = useAuth()

    await initAuth()

    expect(isAuthenticated.value).toBe(false)
    expect(readJsonCache('authUser')).toBeNull()
    expect(replaceSpy).toHaveBeenCalledTimes(1)
    expect(replaceSpy.mock.calls[0]?.[0]).toContain('/api/auth/login')
  })

  it('跳登录时带上当前页作为 return_to，登录后回到原页面（如设备配对链接）', async () => {
    const { useAuth, ApiClientError, writeJsonCache } = await loadUseAuth()
    writeJsonCache('authUser', cached)
    window.history.replaceState(null, '', '/chat/settings/devices?pair=abc&x=1')
    fetchUserInfo.mockRejectedValueOnce(
      new ApiClientError({ kind: 'unauthorized', message: 'Unauthorized', status: 401 })
    )
    await useAuth().initAuth()

    const url = new URL(String(replaceSpy.mock.calls[0]?.[0]), 'http://x')
    expect(url.pathname).toBe('/api/auth/login')
    expect(url.searchParams.get('return_to')).toBe(
      `${window.location.origin}/chat/settings/devices?pair=abc&x=1`
    )
    window.history.replaceState(null, '', '/')
  })

  it('有缓存但后台校验网络失败：沿用缓存身份，不跳登录', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { useAuth, ApiClientError, writeJsonCache, readJsonCache } = await loadUseAuth()
    writeJsonCache('authUser', cached)
    fetchUserInfo.mockRejectedValueOnce(
      new ApiClientError({ kind: 'network', message: 'network down', retryable: true })
    )
    const { initAuth, isAuthenticated, isUndetermined } = useAuth()

    await initAuth()

    expect(isAuthenticated.value).toBe(true)
    expect(isUndetermined.value).toBe(false)
    expect(readJsonCache('authUser')).toEqual(cached)
    expect(replaceSpy).not.toHaveBeenCalled()
  })

  it('无缓存且 401：不在 initAuth 里跳登录（交给守卫），也不写缓存', async () => {
    const { useAuth, ApiClientError, readJsonCache } = await loadUseAuth()
    fetchUserInfo.mockRejectedValueOnce(
      new ApiClientError({ kind: 'unauthorized', message: 'Unauthorized', status: 401 })
    )
    const { initAuth, isAuthenticated } = useAuth()

    await initAuth()

    expect(isAuthenticated.value).toBe(false)
    expect(replaceSpy).not.toHaveBeenCalled()
    expect(readJsonCache('authUser')).toBeNull()
  })

  it('缓存版本不符视为无缓存，回退阻塞校验', async () => {
    fetchUserInfo.mockResolvedValueOnce(cached)
    const { useAuth, writeJsonCache } = await loadUseAuth()
    writeJsonCache('authUser', cached, 999)
    const { initAuth, isLoading } = useAuth()

    const pending = initAuth()
    expect(isLoading.value).toBe(true)
    await pending
  })

  it('并发/重复调用只发一次校验请求，且共享同一结果', async () => {
    fetchUserInfo.mockResolvedValueOnce(cached)
    const { useAuth } = await loadUseAuth()
    const { initAuth } = useAuth()

    const a = initAuth()
    const b = initAuth()
    await Promise.all([a, b])
    await initAuth()

    expect(a).toBe(b)
    expect(fetchUserInfo).toHaveBeenCalledTimes(1)
  })

  it('logout 清除缓存身份，避免下一位用户被乐观放行', async () => {
    logoutApi.mockResolvedValueOnce(undefined)
    const { useAuth, writeJsonCache, readJsonCache } = await loadUseAuth()
    writeJsonCache('authUser', cached)
    const { logout } = useAuth()
    const { useChatStore } = await import('@/features/chat/stores/chatStore')
    const chat = useChatStore()
    chat.restoreToComposer('tree', 'private input')
    chat.flushInboxRecovery()
    const { useDraftStore } = await import('@/features/chat/stores/draftStore')
    const drafts = useDraftStore()
    chat.setDraft(drafts.ensureEmptyDraft().key, 'private draft')
    const { questionRecovery } = await import('@/features/chat/questionRecoveryStorage')
    const question = questionRecovery('conversation', 'call')
    question.write({ drafts: [{ selected: ['private answer'], other: '', otherChosen: false }] })
    const generation = chat.inboxGeneration

    await logout()

    expect(readJsonCache('authUser')).toBeNull()
    expect(chat.composerRestores).toEqual({})
    expect(drafts.drafts).toEqual({})
    expect(drafts.rows).toEqual([])
    expect(chat.inboxGeneration).toBe(generation + 1)
    expect(question.read()).toBeUndefined()
    expect(Object.keys(sessionStorage).some((key) => key.includes(cached.sub))).toBe(false)
  })
})
