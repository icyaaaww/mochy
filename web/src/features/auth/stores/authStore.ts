import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { UserInfo } from '@/shared/types'

export const useAuthStore = defineStore('auth', () => {
  const isAuthenticated = ref(false)
  const isLoading = ref(true)
  const user = ref<UserInfo | null>(null)
  const error = ref<string | null>(null)
  // True when the auth check could not reach a conclusion (network/timeout error),
  // as opposed to a confirmed 401. The router guard must NOT force a login redirect
  // while undetermined — that turns a transient mobile cold-start network blip into
  // a full re-login. A real 401 sets this back to false.
  const isUndetermined = ref(false)

  const setLoading = (loading: boolean): void => {
    isLoading.value = loading
  }

  const setUndetermined = (undetermined: boolean): void => {
    isUndetermined.value = undetermined
  }

  const setAuthResult = (payload: {
    isAuthenticated: boolean
    user: UserInfo | null
    error?: string | null
  }): void => {
    isAuthenticated.value = payload.isAuthenticated
    user.value = payload.user
    error.value = payload.error ?? null
  }

  const clearError = (): void => {
    error.value = null
  }

  const reset = (): void => {
    isAuthenticated.value = false
    isLoading.value = true
    user.value = null
    error.value = null
    isUndetermined.value = false
  }

  return {
    isAuthenticated,
    isLoading,
    isUndetermined,
    user,
    error,
    setLoading,
    setUndetermined,
    setAuthResult,
    clearError,
    reset,
  }
})
