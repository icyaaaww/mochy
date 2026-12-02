import { nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { UserPreferences } from '@/shared/api/preferencesApi'

const mocks = vi.hoisted(() => ({
  getPreferences: vi.fn(),
  updatePreferences: vi.fn(),
  setRecordingConsent: vi.fn(),
  user: undefined as unknown as import('vue').Ref<{ sub: string } | null>,
}))
vi.mock('@/shared/api/preferencesApi', () => ({
  getPreferences: mocks.getPreferences,
  updatePreferences: mocks.updatePreferences,
}))
vi.mock('@/shared/experience/recorder', () => ({ setRecordingConsent: mocks.setRecordingConsent }))
vi.mock('@/features/auth/composables/useAuth', () => ({ useAuth: () => ({ user: mocks.user }) }))

import {
  PREFERENCES_RETRY_MAX_MS,
  PREFERENCES_RETRY_MS,
  startPreferencesSync,
} from '@/features/experience/preferencesSync'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'

const on: UserPreferences = {
  memory_enabled: true,
  memory_model: '',
  memory_default_model: '',
  memory_retry_at: '',
  experience_improvement_enabled: true,
  manual_channel_switch: true,
}
const off: UserPreferences = {
  memory_enabled: false,
  memory_model: '',
  memory_default_model: '',
  memory_retry_at: '',
  experience_improvement_enabled: false,
  manual_channel_switch: false,
}
let stop: (() => void) | undefined
const flushAsync = async () => {
  for (let i = 0; i < 5; i++) await Promise.resolve()
  await nextTick()
}

beforeEach(() => {
  mocks.user = ref({ sub: 'alice' })
  mocks.getPreferences.mockReset().mockRejectedValue(new Error('offline'))
  mocks.updatePreferences.mockReset()
  mocks.setRecordingConsent.mockReset()
})
afterEach(() => {
  stop?.()
  stop = undefined
  vi.useRealTimers()
})

describe('preferences sync', () => {
  it('loads server preferences on boot and confirms consent', async () => {
    mocks.getPreferences.mockResolvedValueOnce(on)
    stop = startPreferencesSync()
    await flushAsync()
    const prefs = usePreferenceStore()
    expect(prefs.memoryEnabled).toBe(true)
    expect(prefs.experienceImprovementEnabled).toBe(true)
    expect(prefs.manualChannelSwitch).toBe(true)
    expect(mocks.setRecordingConsent.mock.calls).toEqual([[true]])
  })

  it('reconnecting keeps the confirmed values until replaced and writes no consent drop', async () => {
    mocks.getPreferences.mockResolvedValueOnce(on).mockRejectedValueOnce(new Error('offline'))
    stop = startPreferencesSync()
    await flushAsync()
    window.dispatchEvent(new Event('online'))
    await flushAsync()
    const prefs = usePreferenceStore()
    expect(prefs.experienceImprovementEnabled).toBe(true)
    expect(prefs.memoryEnabled).toBe(true)
    expect(mocks.setRecordingConsent.mock.calls).toEqual([[true]])
  })

  it('ignores a response from a superseded load generation', async () => {
    let resolveFirst!: (value: UserPreferences) => void
    mocks.getPreferences
      .mockReturnValueOnce(new Promise((resolve) => (resolveFirst = resolve)))
      .mockReturnValueOnce(new Promise(() => {}))
    stop = startPreferencesSync()
    await flushAsync()
    window.dispatchEvent(new Event('online'))
    await flushAsync()
    resolveFirst(on)
    await flushAsync()
    expect(mocks.setRecordingConsent).not.toHaveBeenCalled()
  })

  it('a first login is not an account switch', async () => {
    mocks.user = ref(null)
    stop = startPreferencesSync()
    await flushAsync()
    const prefs = usePreferenceStore()
    const reset = vi.spyOn(prefs, 'resetServerPreferences')
    mocks.user.value = { sub: 'alice' }
    await flushAsync()
    expect(reset).not.toHaveBeenCalled()
  })

  it('only a real account switch resets the previous values', async () => {
    mocks.getPreferences.mockResolvedValueOnce(on).mockResolvedValueOnce(off)
    stop = startPreferencesSync()
    await flushAsync()
    const prefs = usePreferenceStore()
    mocks.user.value = { sub: 'alice' }
    await flushAsync()
    expect(prefs.experienceImprovementEnabled).toBe(true)
    mocks.user.value = { sub: 'bob' }
    await flushAsync()
    expect(prefs.experienceImprovementEnabled).toBe(false)
    expect(prefs.memoryEnabled).toBe(false)
    expect(mocks.setRecordingConsent.mock.calls).toEqual([[true], [false]])
  })

  it('retries failed initial loads with doubling backoff up to the cap', async () => {
    vi.useFakeTimers()
    stop = startPreferencesSync()
    await flushAsync()
    expect(mocks.getPreferences).toHaveBeenCalledTimes(1)
    const waits: number[] = []
    let delay = PREFERENCES_RETRY_MS
    for (let attempt = 0; attempt < 6; attempt++) {
      const before = mocks.getPreferences.mock.calls.length
      await vi.advanceTimersByTimeAsync(delay - 1)
      expect(mocks.getPreferences).toHaveBeenCalledTimes(before)
      await vi.advanceTimersByTimeAsync(1)
      expect(mocks.getPreferences).toHaveBeenCalledTimes(before + 1)
      waits.push(delay)
      delay = Math.min(delay * 2, PREFERENCES_RETRY_MAX_MS)
    }
    expect(waits).toEqual([2000, 4000, 8000, 16000, 30000, 30000])
  })

  it('retries immediately on online and restarts from the shortest delay', async () => {
    vi.useFakeTimers()
    stop = startPreferencesSync()
    await flushAsync()
    for (const wait of [2000, 4000]) {
      await vi.advanceTimersByTimeAsync(wait)
    }
    expect(mocks.getPreferences).toHaveBeenCalledTimes(3)
    window.dispatchEvent(new Event('online'))
    await flushAsync()
    expect(mocks.getPreferences).toHaveBeenCalledTimes(4)
    await vi.advanceTimersByTimeAsync(PREFERENCES_RETRY_MS)
    expect(mocks.getPreferences).toHaveBeenCalledTimes(5)
  })

  it('reloads on window focus and visible visibilitychange, ignoring hidden and duplicate bursts', async () => {
    mocks.getPreferences
      .mockResolvedValueOnce(off)
      .mockResolvedValueOnce(on)
      .mockResolvedValueOnce(off)
    stop = startPreferencesSync()
    await flushAsync()
    const prefs = usePreferenceStore()
    expect(prefs.experienceImprovementEnabled).toBe(false)
    expect(mocks.getPreferences).toHaveBeenCalledTimes(1)

    // Hidden tab does not trigger a reload.
    Object.defineProperty(document, 'hidden', { configurable: true, value: true })
    document.dispatchEvent(new Event('visibilitychange'))
    await flushAsync()
    expect(mocks.getPreferences).toHaveBeenCalledTimes(1)

    // Returning to visible + immediate focus fires a single HTTP reload.
    Object.defineProperty(document, 'hidden', { configurable: true, value: false })
    document.dispatchEvent(new Event('visibilitychange'))
    window.dispatchEvent(new Event('focus'))
    await flushAsync()
    expect(mocks.getPreferences).toHaveBeenCalledTimes(2)
    expect(prefs.experienceImprovementEnabled).toBe(true)

    // Subsequent focus once settled reloads again.
    window.dispatchEvent(new Event('focus'))
    await flushAsync()
    expect(mocks.getPreferences).toHaveBeenCalledTimes(3)
    expect(prefs.experienceImprovementEnabled).toBe(false)

    // Disposer removes both listeners.
    stop()
    stop = undefined
    window.dispatchEvent(new Event('focus'))
    document.dispatchEvent(new Event('visibilitychange'))
    await flushAsync()
    expect(mocks.getPreferences).toHaveBeenCalledTimes(3)
  })
})

describe('server-backed preference toggles', () => {
  it.each([
    [
      'setExperienceImprovementEnabled',
      'experienceImprovementEnabled',
      'experience_improvement_enabled',
    ],
    ['setMemoryEnabled', 'memoryEnabled', 'memory_enabled'],
    ['setManualChannelSwitch', 'manualChannelSwitch', 'manual_channel_switch'],
  ] as const)('%s takes effect only after the server confirms', async (setter, field, key) => {
    const prefs = usePreferenceStore()
    let confirm!: (value: UserPreferences) => void
    mocks.updatePreferences.mockReturnValue(new Promise((resolve) => (confirm = resolve)))
    const saving = prefs[setter](true)
    expect(mocks.updatePreferences).toHaveBeenCalledWith({ [key]: true })
    expect(prefs[field]).toBe(false)
    confirm({ ...off, [key]: true })
    await saving
    expect(prefs[field]).toBe(true)
  })

  it.each([
    ['setExperienceImprovementEnabled'],
    ['setMemoryEnabled'],
    ['setManualChannelSwitch'],
  ] as const)('%s rejects and keeps the value when the server fails', async (setter) => {
    const prefs = usePreferenceStore()
    mocks.updatePreferences.mockRejectedValue(new Error('500'))
    await expect(prefs[setter](true)).rejects.toThrow('500')
    expect(prefs.experienceImprovementEnabled).toBe(false)
    expect(prefs.memoryEnabled).toBe(false)
    expect(prefs.manualChannelSwitch).toBe(false)
    expect(mocks.setRecordingConsent).not.toHaveBeenCalled()
  })

  it.each([
    ['setExperienceImprovementEnabled', 'experienceImprovementEnabled'],
    ['setMemoryEnabled', 'memoryEnabled'],
    ['setManualChannelSwitch', 'manualChannelSwitch'],
  ] as const)(
    '%s: a save whose answer was lost after the commit shows the committed value',
    async (setter, field) => {
      const prefs = usePreferenceStore()
      mocks.updatePreferences.mockRejectedValue(new Error('network'))
      mocks.getPreferences.mockResolvedValue(on)
      await expect(prefs[setter](true)).rejects.toThrow('network')
      expect(mocks.getPreferences).toHaveBeenCalledTimes(1)
      expect(prefs[field]).toBe(true)
      if (setter === 'setExperienceImprovementEnabled') {
        expect(mocks.setRecordingConsent).toHaveBeenLastCalledWith(true)
      } else {
        expect(mocks.setRecordingConsent).not.toHaveBeenCalled()
      }
    }
  )

  it('a save the server refused reads back the unchanged value', async () => {
    const prefs = usePreferenceStore()
    mocks.getPreferences.mockResolvedValueOnce(on)
    await prefs.loadServerPreferences()
    mocks.updatePreferences.mockRejectedValue(new Error('500'))
    mocks.getPreferences.mockResolvedValue(on)
    await expect(prefs.setMemoryEnabled(false)).rejects.toThrow('500')
    expect(prefs.memoryEnabled).toBe(true)
  })
})
