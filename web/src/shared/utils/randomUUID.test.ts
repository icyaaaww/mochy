import { afterEach, describe, expect, it, vi } from 'vitest'

import { randomUUID } from './randomUUID'

const UUID_V4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/

describe('randomUUID', () => {
  const browserCrypto = globalThis.crypto
  afterEach(() => {
    vi.stubGlobal('crypto', browserCrypto)
  })

  it('uses the browser UUID in a secure context', () => {
    vi.stubGlobal('crypto', {
      randomUUID: () => '00000000-0000-4000-8000-000000000000',
      getRandomValues: browserCrypto.getRandomValues.bind(browserCrypto),
    })
    expect(randomUUID()).toBe('00000000-0000-4000-8000-000000000000')
  })

  it('still gives a version 4 UUID over plain HTTP, where randomUUID is missing', () => {
    vi.stubGlobal('crypto', { getRandomValues: browserCrypto.getRandomValues.bind(browserCrypto) })
    const ids = Array.from({ length: 64 }, randomUUID)
    for (const id of ids) expect(id).toMatch(UUID_V4)
    expect(new Set(ids).size).toBe(ids.length)
  })

  it('sets the version and variant bits even when every random byte is 0xff', () => {
    vi.stubGlobal('crypto', { getRandomValues: (a: Uint8Array) => a.fill(0xff) })
    expect(randomUUID()).toBe('ffffffff-ffff-4fff-bfff-ffffffffffff')
  })
})
