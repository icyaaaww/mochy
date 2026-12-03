import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/features/auth/stores/authStore'
import { useUserProfile } from '@/features/auth/composables/useUserProfile'
import { getUserAvatarUrl } from '@/shared/api/auth'

describe('useUserProfile', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('returns fallback display name, initials, and null avatar when signed out', () => {
    const profile = useUserProfile()

    expect(profile.userDisplayName.value).toBe('User')
    expect(profile.userInitials.value).toBe('?')
    expect(profile.avatarUrl.value).toBeNull()
  })

  it('derives display name and initials across name, preferred_username, email, and empty fallbacks', () => {
    const authStore = useAuthStore()
    const profile = useUserProfile()

    authStore.setAuthResult({
      isAuthenticated: true,
      user: { sub: 'u1', name: 'Ada Lovelace', email: 'ada@example.com' },
    })
    expect(profile.userDisplayName.value).toBe('Ada Lovelace')
    expect(profile.userInitials.value).toBe('AL')

    authStore.setAuthResult({
      isAuthenticated: true,
      user: { sub: 'u2', preferred_username: 'grace', email: 'grace@example.com' },
    })
    expect(profile.userDisplayName.value).toBe('grace')
    expect(profile.userInitials.value).toBe('GR')

    authStore.setAuthResult({
      isAuthenticated: true,
      user: { sub: 'u3', email: 'alan.turing@example.com' },
    })
    expect(profile.userDisplayName.value).toBe('alan.turing@example.com')
    expect(profile.userInitials.value).toBe('AT')

    authStore.setAuthResult({
      isAuthenticated: true,
      user: { sub: 'u4' },
    })
    expect(profile.userDisplayName.value).toBe('User')
    expect(profile.userInitials.value).toBe('?')

    authStore.setAuthResult({
      isAuthenticated: true,
      user: { sub: 'u5', name: '   ...   ' },
    })
    expect(profile.userInitials.value).toBe('?')
  })

  it('builds avatar URL from sub and appends cache-busting query after bumpAvatarVersion', () => {
    const authStore = useAuthStore()
    const profile = useUserProfile()

    authStore.setAuthResult({
      isAuthenticated: true,
      user: { sub: '', name: 'No Sub' },
    })
    expect(profile.avatarUrl.value).toBeNull()

    authStore.setAuthResult({
      isAuthenticated: true,
      user: { sub: 'user/42', name: 'Ada' },
    })
    const expectedBase = getUserAvatarUrl('user/42')
    expect(expectedBase.endsWith('/api/user/user%2F42/avatar')).toBe(true)
    expect(profile.avatarUrl.value).toBe(expectedBase)

    vi.spyOn(Date, 'now').mockReturnValue(1700000000000)
    profile.bumpAvatarVersion()
    expect(profile.avatarVersion.value).toBe(1700000000000)
    expect(profile.avatarUrl.value).toBe(`${expectedBase}?v=1700000000000`)
  })
})
