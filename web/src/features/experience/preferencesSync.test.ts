import { nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { StreamSseOptions } from '@/shared/api/sse/sseClient'
import type { UserPreferences } from '@/shared/api/preferencesApi'

const mocks = vi.hoisted(() => ({
  streamSse: vi.fn(),
  getPreferences: vi.fn(),
  updatePreferences: vi.fn(),
  setRecordingConsent: vi.fn(),
  user: undefined as unknown as import('vue').Ref<{ sub: string } | null>,
}))
vi.mock('@/shared/api/sse/sseClient', () => ({ streamSse: mocks.streamSse }))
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
import { ApiClientError } from '@/shared/api/errors'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'

const status = (code: number) =>
  new ApiClientError({ kind: 'http', status: code, message: `HTTP ${code}` })
const on: UserPreferences = {
  memory_enabled: true,
  experience_improvement_enabled: true,
  manual_channel_switch: true,
}
const off: UserPreferences = {
  memory_enabled: false,
  experience_improvement_enabled: false,
  manual_channel_switch: false,
}
type Stream = { send: (prefs: UserPreferences) => void; fail: (error?: unknown) => void }
let streams: Stream[]
let stop: (() => void) | undefined
const flushAsync = async () => {
  for (let i = 0; i < 5; i++) await Promise.resolve()
  await nextTick()
}

beforeEach(() => {
  streams = []
  mocks.user = ref({ sub: 'alice' })
  // A stream that stays open until the test fails it or the sync aborts it.
  mocks.streamSse.mockImplementation(
    (_url: string, _init: RequestInit, options: StreamSseOptions) =>
      new Promise<void>((resolve, reject) => {
        const stream: Stream = {
          send: (prefs) =>
            options.onMessage?.({ event: 'preferences', data: JSON.stringify(prefs), id: '' }),
          fail: (error = new Error('down')) => reject(error),
        }
        options.signal?.addEventListener('abort', () => resolve())
        streams.push(stream)
      })
  )
  mocks.getPreferences.mockRejectedValue(new Error('offline'))
})
afterEach(() => {
  stop?.()
  stop = undefined
  vi.useRealTimers()
})

describe('preferences sync', () => {
  it('applies the server snapshot, including memory, and confirms consent', async () => {
    stop = startPreferencesSync()
    await flushAsync()
    streams[0]!.send(on)
    const prefs = usePreferenceStore()
    expect(prefs.memoryEnabled).toBe(true)
    expect(prefs.experienceImprovementEnabled).toBe(true)
    expect(mocks.setRecordingConsent.mock.calls).toEqual([[true]])
  })

  it('reconnecting keeps the confirmed values and writes no consent change', async () => {
    stop = startPreferencesSync()
    await flushAsync()
    streams[0]!.send(on)
    window.dispatchEvent(new Event('online'))
    await flushAsync()
    expect(streams).toHaveLength(2)
    const prefs = usePreferenceStore()
    expect(prefs.experienceImprovementEnabled).toBe(true)
    expect(prefs.memoryEnabled).toBe(true)
    // Nothing turned consent off between the two connections.
    expect(mocks.setRecordingConsent.mock.calls).toEqual([[true]])
    streams[1]!.send(on)
    expect(mocks.setRecordingConsent.mock.calls).toEqual([[true], [true]])
  })

  it('ignores a snapshot from a superseded connection', async () => {
    stop = startPreferencesSync()
    await flushAsync()
    window.dispatchEvent(new Event('online'))
    await flushAsync()
    streams[0]!.send(on)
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
    stop = startPreferencesSync()
    await flushAsync()
    streams[0]!.send(on)
    const prefs = usePreferenceStore()
    mocks.user.value = { sub: 'alice' }
    await flushAsync()
    expect(prefs.experienceImprovementEnabled).toBe(true)
    mocks.user.value = { sub: 'bob' }
    await flushAsync()
    expect(prefs.experienceImprovementEnabled).toBe(false)
    expect(prefs.memoryEnabled).toBe(false)
    // The reset is a UI reset; it never records a consent change.
    expect(mocks.setRecordingConsent.mock.calls).toEqual([[true]])
    streams.at(-1)!.send(off)
    expect(mocks.setRecordingConsent.mock.calls).toEqual([[true], [false]])
  })

  it('falls back to a plain GET when the stream ends without a snapshot', async () => {
    mocks.getPreferences.mockResolvedValue(on)
    stop = startPreferencesSync()
    await flushAsync()
    streams[0]!.fail()
    await flushAsync()
    const prefs = usePreferenceStore()
    expect(mocks.getPreferences).toHaveBeenCalledTimes(1)
    expect(prefs.memoryEnabled).toBe(true)
    expect(mocks.setRecordingConsent.mock.calls).toEqual([[true]])
  })

  it('a failed fallback confirms nothing and retries the stream', async () => {
    vi.useFakeTimers()
    stop = startPreferencesSync()
    await flushAsync()
    streams[0]!.fail()
    await flushAsync()
    expect(mocks.setRecordingConsent).not.toHaveBeenCalled()
    expect(usePreferenceStore().memoryEnabled).toBe(false)
    await vi.advanceTimersByTimeAsync(PREFERENCES_RETRY_MS)
    expect(streams).toHaveLength(2)
  })

  it('after a confirmed snapshot a dropped stream retries without a GET', async () => {
    vi.useFakeTimers()
    stop = startPreferencesSync()
    await flushAsync()
    streams[0]!.send(off)
    streams[0]!.fail()
    await flushAsync()
    expect(mocks.getPreferences).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(PREFERENCES_RETRY_MS)
    expect(streams).toHaveLength(2)
  })
})

describe('preferences stream reconnects', () => {
  // Waits `ms`, then reports how many streams have been opened so far.
  const after = async (ms: number) => {
    await vi.advanceTimersByTimeAsync(ms)
    return streams.length
  }

  it.each([404, 405, 501])(
    'stops reconnecting when the server has no stream (%i), keeping the GET values',
    async (code) => {
      vi.useFakeTimers()
      mocks.getPreferences.mockResolvedValue(on)
      stop = startPreferencesSync()
      await flushAsync()
      streams[0]!.fail(status(code))
      await flushAsync()
      expect(usePreferenceStore().memoryEnabled).toBe(true)
      expect(await after(10 * PREFERENCES_RETRY_MAX_MS)).toBe(1)
      expect(mocks.getPreferences).toHaveBeenCalledTimes(1)
    }
  )

  it('a stopped stream still reconnects on a login-state change', async () => {
    vi.useFakeTimers()
    mocks.getPreferences.mockResolvedValue(on)
    stop = startPreferencesSync()
    await flushAsync()
    streams[0]!.fail(status(404))
    await flushAsync()
    mocks.user.value = { sub: 'bob' }
    await flushAsync()
    // Immediately, without waiting out any delay.
    expect(streams).toHaveLength(2)
  })

  it.each([
    ['a server error', () => status(503)],
    ['a network failure', () => new ApiClientError({ kind: 'network', message: 'down' })],
  ])('backs off %s by doubling up to the cap', async (_name, error) => {
    vi.useFakeTimers()
    stop = startPreferencesSync()
    await flushAsync()
    const waits: number[] = []
    let delay = PREFERENCES_RETRY_MS
    for (let attempt = 0; attempt < 7; attempt++) {
      streams.at(-1)!.fail(error())
      await flushAsync()
      const opened = streams.length
      // Not one millisecond early, and exactly on time.
      expect(await after(delay - 1)).toBe(opened)
      expect(await after(1)).toBe(opened + 1)
      waits.push(delay)
      delay = Math.min(delay * 2, PREFERENCES_RETRY_MAX_MS)
    }
    expect(waits).toEqual([2000, 4000, 8000, 16000, 30000, 30000, 30000])
  })

  it('a delivered message resets the delay', async () => {
    vi.useFakeTimers()
    stop = startPreferencesSync()
    await flushAsync()
    for (const wait of [2000, 4000, 8000]) {
      streams.at(-1)!.fail()
      await flushAsync()
      await after(wait)
    }
    expect(streams).toHaveLength(4)
    streams.at(-1)!.send(on)
    streams.at(-1)!.fail()
    await flushAsync()
    expect(await after(PREFERENCES_RETRY_MS)).toBe(5)
  })

  it('reconnects immediately on online, from the shortest delay again', async () => {
    vi.useFakeTimers()
    stop = startPreferencesSync()
    await flushAsync()
    for (const wait of [2000, 4000]) {
      streams.at(-1)!.fail()
      await flushAsync()
      await after(wait)
    }
    expect(streams).toHaveLength(3)
    window.dispatchEvent(new Event('online'))
    await flushAsync()
    expect(streams).toHaveLength(4)
    streams.at(-1)!.fail()
    await flushAsync()
    expect(await after(PREFERENCES_RETRY_MS)).toBe(5)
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
      expect(mocks.setRecordingConsent).toHaveBeenLastCalledWith(true)
    }
  )

  it('a save the server refused reads back the unchanged value', async () => {
    const prefs = usePreferenceStore()
    prefs.applyServerPreferences(on)
    mocks.updatePreferences.mockRejectedValue(new Error('500'))
    mocks.getPreferences.mockResolvedValue(on)
    await expect(prefs.setMemoryEnabled(false)).rejects.toThrow('500')
    expect(prefs.memoryEnabled).toBe(true)
  })
})
