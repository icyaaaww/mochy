import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useOfficialChannelStore } from './officialChannelStore'
import { officialChannelExhausted, type OfficialChannel } from '../types'

const mockFetchOfficialChannels = vi.fn()

vi.mock('@/features/provider/api/providerApi', () => ({
  fetchOfficialChannels: () => mockFetchOfficialChannels(),
}))

const channel = (overrides: Partial<OfficialChannel> = {}): OfficialChannel => ({
  id: 'managed:official',
  name: '官方渠道',
  label: '官方',
  models: ['deepseek-v4.1-flash', 'deepseek-v4-pro'],
  balance: 8.42,
  position: null,
  ...overrides,
})

describe('useOfficialChannelStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('starts with no channel', () => {
    expect(useOfficialChannelStore().channels).toEqual([])
  })

  describe('loadFromApi', () => {
    it('loads the channels with their balance and position', async () => {
      const loaded = [channel(), channel({ id: 'managed:b', balance: 0, position: 1 })]
      mockFetchOfficialChannels.mockResolvedValue(loaded)
      const store = useOfficialChannelStore()

      await store.loadFromApi()

      expect(store.channels).toEqual(loaded)
    })

    it('holds an empty list when the deployment configures none', async () => {
      mockFetchOfficialChannels.mockResolvedValue([])
      const store = useOfficialChannelStore()
      store.channels = [channel()]

      await store.loadFromApi()

      expect(store.channels).toEqual([])
    })

    it('keeps a null balance as null', async () => {
      mockFetchOfficialChannels.mockResolvedValue([channel({ balance: null })])
      const store = useOfficialChannelStore()

      await store.loadFromApi()

      expect(store.channels[0]?.balance).toBeNull()
    })

    it('keeps the last channels and does not throw when the request fails', async () => {
      mockFetchOfficialChannels.mockRejectedValue(new Error('network'))
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      const store = useOfficialChannelStore()
      store.channels = [channel()]

      await expect(store.loadFromApi()).resolves.toBeUndefined()

      expect(store.channels).toEqual([channel()])
      warn.mockRestore()
    })
  })

  describe('applyOrder', () => {
    it('sets each channel to its index in the order, null when left out', () => {
      const store = useOfficialChannelStore()
      store.channels = [channel({ id: 'managed:a' }), channel({ id: 'managed:b', position: 0 })]

      store.applyOrder(['p1', 'managed:a', 'p2'])

      expect(store.channels.map((c) => c.position)).toEqual([1, null])
    })
  })
})

describe('officialChannelExhausted', () => {
  it('is true at or below zero', () => {
    expect(officialChannelExhausted(channel({ balance: 0 }))).toBe(true)
    expect(officialChannelExhausted(channel({ balance: -0.01 }))).toBe(true)
  })

  it('is false with balance left', () => {
    expect(officialChannelExhausted(channel({ balance: 0.01 }))).toBe(false)
  })

  it('is false without credits (null balance)', () => {
    expect(officialChannelExhausted(channel({ balance: null }))).toBe(false)
  })
})
