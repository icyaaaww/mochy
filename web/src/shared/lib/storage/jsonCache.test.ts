import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { readJsonCache, writeJsonCache } from '@/shared/lib/storage/jsonCache'
import { readAppStorage } from '@/shared/lib/storage/appStorage'

describe('jsonCache', () => {
  beforeEach(() => localStorage.clear())
  afterEach(() => localStorage.clear())

  it('round-trips an object through write then read', () => {
    writeJsonCache('modelCatalog', [{ id: 'a', name: 'A' }])
    expect(readJsonCache('modelCatalog')).toEqual([{ id: 'a', name: 'A' }])
  })

  it('returns null when nothing is cached', () => {
    expect(readJsonCache('modelCatalog')).toBeNull()
  })

  it('returns null and evicts the entry when the cached JSON is malformed', () => {
    writeJsonCache('modelCatalog', { ok: true })
    // Corrupt it directly by stuffing invalid JSON via the app namespace.
    const scoped = Object.keys(localStorage).find((k) => k.includes('model_catalog'))!
    localStorage.setItem(scoped, '{not valid json')

    expect(readJsonCache('modelCatalog')).toBeNull()
    // Corrupt entry is removed so it can't keep failing on every read.
    expect(readAppStorage('modelCatalog')).toBeNull()
  })

  it('treats a version mismatch as a miss and evicts the stale-schema entry', () => {
    writeJsonCache('modelCatalog', [{ id: 'old' }], 1)
    // Reader expects v2 — the v1 entry must be discarded, not seeded.
    expect(readJsonCache('modelCatalog', 2)).toBeNull()
    expect(readAppStorage('modelCatalog')).toBeNull()
  })

  it('round-trips when the version matches on both sides', () => {
    writeJsonCache('modelCatalog', [{ id: 'x' }], 3)
    expect(readJsonCache('modelCatalog', 3)).toEqual([{ id: 'x' }])
  })

  it('does not read a legacy unversioned (bare) value as a hit', () => {
    // Simulate an entry written by pre-envelope code: a bare array, no { v, data }.
    const scoped = Object.keys(localStorage)
    void scoped
    writeJsonCache('modelCatalog', { tmp: 1 })
    const key = Object.keys(localStorage).find((k) => k.includes('model_catalog'))!
    localStorage.setItem(key, JSON.stringify([{ id: 'legacy' }]))

    // A bare array has no `.v`, so it's a version mismatch → null + evicted.
    expect(readJsonCache('modelCatalog', 1)).toBeNull()
    expect(readAppStorage('modelCatalog')).toBeNull()
  })

  it('writes within a size budget and reports it; over budget writes nothing', () => {
    expect(writeJsonCache('modelCatalog', ['small'], 1, 1_000)).toBe(true)
    expect(readJsonCache('modelCatalog', 1)).toEqual(['small'])

    expect(writeJsonCache('modelCatalog', ['x'.repeat(2_000)], 1, 1_000)).toBe(false)
    // The previous entry stays: the caller decides what an over-budget value means.
    expect(readJsonCache('modelCatalog', 1)).toEqual(['small'])
  })

  it('counts the whole stored entry against the budget', () => {
    const raw = JSON.stringify({ v: 1, data: 'abc' })
    expect(writeJsonCache('modelCatalog', 'abc', 1, raw.length)).toBe(true)
    expect(writeJsonCache('modelCatalog', 'abc', 1, raw.length - 1)).toBe(false)
  })
})
