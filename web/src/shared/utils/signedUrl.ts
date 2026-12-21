export interface SignedTransferTarget {
  url: string
  mode?: 'direct' | 'proxy' | (string & {})
  expiresIn?: number
}

/** Parses raw URL against window.location and allows only credential-free http(s) URLs. */
export function parseSafeHttpUrl(raw: string): URL | null {
  if (!raw) return null
  try {
    const parsed = new URL(raw, window.location.href)
    if (!/^https?:$/.test(parsed.protocol) || parsed.username || parsed.password) return null
    return parsed
  } catch {
    return null
  }
}

/**
 * Returns true when a signed URL target should be fetched directly from storage
 * (unexpired, safe http(s), and either explicitly `mode === 'direct'` or an
 * external / non-`/api/` URL when `mode` is omitted).
 */
export function isDirectSignedTarget(target: SignedTransferTarget, parsed?: URL | null): boolean {
  if (target.expiresIn !== undefined && target.expiresIn <= 0) return false
  if (target.mode === 'proxy') return false
  const resolved = parsed ?? parseSafeHttpUrl(target.url)
  if (!resolved) return false
  if (target.mode === 'direct') return true
  return resolved.origin !== window.location.origin || !resolved.pathname.startsWith('/api/')
}
