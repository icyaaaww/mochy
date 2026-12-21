import { describe, expect, it } from 'vitest'
import { isDirectSignedTarget, parseSafeHttpUrl } from './signedUrl'

describe('signedUrl helpers', () => {
  it('accepts credential-free http(s) URLs and rejects unsafe schemes or credentials', () => {
    expect(parseSafeHttpUrl('https://storage.example.test/obj?sig=1')).not.toBeNull()
    expect(parseSafeHttpUrl('/api/blob/obj?sig=1')).not.toBeNull()
    expect(parseSafeHttpUrl('javascript:void(0)')).toBeNull()
    expect(parseSafeHttpUrl('https://user:pass@storage.example.test/obj')).toBeNull()
    expect(parseSafeHttpUrl('')).toBeNull()
  })

  it('distinguishes direct storage targets from proxy, expired, and unsafe targets', () => {
    expect(
      isDirectSignedTarget({
        url: 'https://storage.example.test/obj?sig=1',
        mode: 'direct',
        expiresIn: 60,
      })
    ).toBe(true)
    expect(
      isDirectSignedTarget({
        url: 'https://storage.example.test/obj?sig=1',
        expiresIn: 60,
      })
    ).toBe(true)
    expect(
      isDirectSignedTarget({
        url: '/api/blob/obj?sig=1',
        expiresIn: 60,
      })
    ).toBe(false)
    expect(
      isDirectSignedTarget({
        url: 'https://storage.example.test/obj?sig=1',
        mode: 'proxy',
        expiresIn: 60,
      })
    ).toBe(false)
    expect(
      isDirectSignedTarget({
        url: 'https://storage.example.test/obj?sig=1',
        mode: 'direct',
        expiresIn: 0,
      })
    ).toBe(false)
    expect(
      isDirectSignedTarget({
        url: 'javascript:alert(1)',
        mode: 'direct',
        expiresIn: 60,
      })
    ).toBe(false)
  })
})
