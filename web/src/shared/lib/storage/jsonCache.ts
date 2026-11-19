import { readAppStorage, writeAppStorage, removeAppStorage } from '@/shared/lib/storage/appStorage'
import type { AppStorageKey } from '@/shared/lib/storage/appStorage'

// Stale-while-revalidate helper over appStorage: synchronously read a previously
// cached JSON value so the UI can render last-known data instantly, then the caller
// fetches fresh data and writes it back.
//
// Each entry is wrapped as { v, data }. `v` is a per-call schema version: when the
// cached data's shape evolves, bump the version at the call site and any entry
// written by older code is treated as a miss (and evicted), so the UI never seeds
// a partial object from a stale schema. Missing / malformed / version-mismatched
// entries all return null so a corrupt or outdated entry can never crash bootstrap.

interface CacheEnvelope<T> {
  v: number
  data: T
}

export const readJsonCache = <T>(key: AppStorageKey, version = 1): T | null => {
  const raw = readAppStorage(key)
  if (raw === null) return null
  try {
    const parsed = JSON.parse(raw) as CacheEnvelope<T>
    if (parsed === null || typeof parsed !== 'object' || parsed.v !== version) {
      removeAppStorage(key)
      return null
    }
    return parsed.data
  } catch {
    removeAppStorage(key)
    return null
  }
}

/**
 * Writes `value` under `key`. With `maxChars`, a value whose serialized form is
 * longer is not written; the return says whether it was (one serialization serves
 * both the check and the write).
 */
export const writeJsonCache = <T>(
  key: AppStorageKey,
  value: T,
  version = 1,
  maxChars = Infinity
): boolean => {
  try {
    const envelope: CacheEnvelope<T> = { v: version, data: value }
    const raw = JSON.stringify(envelope)
    if (raw.length > maxChars) return false
    writeAppStorage(key, raw)
    return true
  } catch {
    // Serialization / quota errors must never break the app; the cache is optional.
    return false
  }
}
