import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { orderChannels, useChannelOrder } from './useChannelOrder'
import { useProviderStore } from '../stores/providerStore'
import { useOfficialChannelStore } from '../stores/officialChannelStore'
import type { OfficialChannel, Provider } from '../types'

const mockReorderProviders = vi.fn()

vi.mock('@/features/provider/api/providerApi', () => ({
  reorderProviders: (ids: unknown) => mockReorderProviders(ids),
}))

const provider = (id: string, position: number, enabled = true): Provider => ({
  id,
  name: id,
  enabled,
  executionMode: 'server',
  machineId: '',
  inlineImages: false,
  baseUrl: '',
  hasApiKey: true,
  supportedFormats: ['OpenAI'],
  endpoints: {},
  bindings: [],
  position,
  createdAt: '2025-01-01T00:00:00Z',
  updatedAt: '2025-01-01T00:00:00Z',
})

const official = (id: string, position: number | null): OfficialChannel => ({
  id,
  name: id,
  label: '官方',
  models: [],
  balance: 5,
  position,
})

const ids = (entries: { id: string }[]) => entries.map((e) => e.id)

// Saved positions are indices in one list, so an official channel's index is a gap
// among the own providers' positions.
describe('orderChannels', () => {
  const own = (...positions: number[]) =>
    positions.map((pos, i) => provider(String.fromCharCode(97 + i), pos))

  it('puts an official channel without a saved position after all own providers', () => {
    expect(ids(orderChannels(own(0, 1, 2), [official('o', null)]))).toEqual(['a', 'b', 'c', 'o'])
  })

  it('puts a saved position in the middle', () => {
    expect(ids(orderChannels(own(0, 2, 3), [official('o', 1)]))).toEqual(['a', 'o', 'b', 'c'])
  })

  it('puts a saved position 0 at the front', () => {
    expect(ids(orderChannels(own(1, 2, 3), [official('o', 0)]))).toEqual(['o', 'a', 'b', 'c'])
  })

  it('keeps an own provider ahead on the same position', () => {
    // a(0) o(1) b(2), then b is deleted and c is created at max+1 = 1.
    const after = [provider('a', 0), provider('c', 1)]
    expect(ids(orderChannels(after, [official('o', 1)]))).toEqual(['a', 'c', 'o'])
  })

  it('places a saved position past the last own provider at the end', () => {
    expect(ids(orderChannels(own(0, 1, 2), [official('o', 7)]))).toEqual(['a', 'b', 'c', 'o'])
  })

  it('orders several official channels, unsaved ones last in their given order', () => {
    const officials = [official('x', null), official('y', 0), official('z', null)]
    expect(ids(orderChannels(own(1, 2, 3), officials))).toEqual(['y', 'a', 'b', 'c', 'x', 'z'])
  })

  it('counts disabled providers in the position space', () => {
    const mixed = [provider('a', 0), provider('d', 1, false), provider('b', 3)]
    expect(ids(orderChannels(mixed, [official('o', 2)]))).toEqual(['a', 'd', 'o', 'b'])
  })

  it('lists only official channels when there is no own provider', () => {
    expect(ids(orderChannels([], [official('o', 3)]))).toEqual(['o'])
  })

  it('lists only own providers when no official channel is configured', () => {
    expect(ids(orderChannels(own(0, 1, 2), []))).toEqual(['a', 'b', 'c'])
  })

  it('tags each entry with its source', () => {
    const [first, second] = orderChannels([provider('a', 0)], [official('o', null)])
    expect(first?.provider?.id).toBe('a')
    expect(second?.official?.id).toBe('o')
  })
})

describe('useChannelOrder', () => {
  beforeEach(() => {
    // mockReset clears implementations before each test; the store chains .catch.
    mockReorderProviders.mockResolvedValue(undefined)
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  // Own a(0) d(1, disabled) b(2), and the official channel o, unsaved.
  const setup = () => {
    const providerStore = useProviderStore()
    const officialStore = useOfficialChannelStore()
    providerStore.providers = [provider('a', 0), provider('d', 1, false), provider('b', 2)]
    officialStore.channels = [official('managed:o', null)]
    return { providerStore, officialStore, ...useChannelOrder() }
  }
  const saved = () => {
    vi.advanceTimersByTime(300)
    return mockReorderProviders.mock.calls.at(-1)?.[0]
  }

  it('saves the official id at its dropped index with every own id', () => {
    const { moveChannel } = setup()

    moveChannel('managed:o', 'a')

    expect(saved()).toEqual(['managed:o', 'a', 'd', 'b'])
  })

  it('keeps disabled providers in the saved list in their place', () => {
    const { moveChannel } = setup()

    moveChannel('managed:o', 'b')

    expect(saved()).toEqual(['a', 'd', 'managed:o', 'b'])
  })

  it('includes the official id when an own provider is dragged after an earlier drag', () => {
    const { moveChannel } = setup()
    moveChannel('managed:o', 'a')
    saved()

    moveChannel('b', 'a')

    expect(saved()).toEqual(['managed:o', 'b', 'a', 'd'])
  })

  it('includes the official id when an own provider moves below it', () => {
    const { moveChannel } = setup()

    moveChannel('a', 'managed:o')

    expect(saved()).toEqual(['d', 'b', 'managed:o', 'a'])
  })

  it('updates local positions so the merged list keeps the new order', () => {
    const { moveChannel, entries, providerStore, officialStore } = setup()

    moveChannel('managed:o', 'd')

    expect(ids(entries.value)).toEqual(['a', 'managed:o', 'd', 'b'])
    expect(officialStore.channels[0]?.position).toBe(1)
    expect(providerStore.providers.map((p) => [p.id, p.position])).toEqual([
      ['a', 0],
      ['d', 2],
      ['b', 3],
    ])
  })

  it('saves own ids only when no official channel is configured', () => {
    const { moveChannel, officialStore } = setup()
    officialStore.channels = []

    moveChannel('b', 'a')

    expect(saved()).toEqual(['b', 'a', 'd'])
  })

  it('does nothing for a drop on itself or an unknown id', () => {
    const { moveChannel, entries } = setup()

    moveChannel('a', 'a')
    moveChannel('a', 'gone')

    expect(saved()).toBeUndefined()
    expect(ids(entries.value)).toEqual(['a', 'd', 'b', 'managed:o'])
  })
})
